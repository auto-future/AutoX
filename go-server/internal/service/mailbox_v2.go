// Package service —— 任务级信箱 v2。
//
// ============================ 为什么要有 v2 ============================
//
// v1（mailbox.go）的信箱键是 sessionID，导致同一会话内并行运行的多个任务
// 共用同一个信箱，出现以下真实故障：
//
//  1. 用户发给任务 B 的补充输入，先被任务 A 的 wait_for 抢走 —— 这就是
//     「发送多个任务后 messageId 匹配错误」的直接原因。
//  2. 一个任务结束时的 defer DestroyMailbox(sessionID) 会把整个会话的信箱
//     销毁，其它仍在运行的任务的 wait_for 立刻失效。
//  3. SendToMailbox 在唤醒等待者时，把整批 Pending 同时塞给“所有”等待通道，
//     同一条消息被多个任务消费（重复），而后到的等待者什么也拿不到（丢失）。
//
// v2 的设计原则只有一条：**信箱按任务隔离，消息投递是一次性的**。
//
//   - 键（taskKey）由任务唯一标识生成，绝不复用 sessionID。
//   - 每条消息只投递给一个等待者（take-once 队列语义）。
//   - 没有等待者时消息留在该任务自己的 pending 中，不丢、不串。
//   - 注销只影响该任务，引用计数保证同 key 多持有者安全。
package service

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// ======================== 常量 ========================

const (
	// TaskWaitSliceV2 单片等待时长。
	TaskWaitSliceV2 = 3 * time.Second
	// TaskWaitDefaultV2 单次等待默认上限。
	TaskWaitDefaultV2 = 15 * time.Second
	// TaskWaitMaxV2 单次等待最大上限。
	TaskWaitMaxV2 = 30 * time.Second
	// TaskWaitMinV2 单次等待最小上限。
	TaskWaitMinV2 = 1 * time.Second

	// taskMailboxDeliveredCap 已投递历史保留上限（仅用于展示/排查）。
	taskMailboxDeliveredCap = 100
)

// ======================== 数据结构 ========================

// TaskMailboxMessage 任务信箱消息。
// TaskKey 显式记录归属，避免任何调用方把消息投错任务。
type TaskMailboxMessage struct {
	ID        string `json:"id"`
	TaskKey   string `json:"taskKey"`
	SessionID string `json:"sessionId"`
	Source    string `json:"source"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp"`
	Consumed  bool   `json:"consumed"`
}

// TaskMailbox 单个任务的信箱。
type TaskMailbox struct {
	TaskKey   string `json:"taskKey"`
	SessionID string `json:"sessionId"`
	CreatedAt string `json:"createdAt"`

	// 内部状态（受 taskMailboxMu 保护）
	pending   []TaskMailboxMessage
	delivered []TaskMailboxMessage
	waiters   []chan TaskMailboxMessage
	released  bool
	refs      int
}

// TaskMailboxInfo 信箱概要（对外只读视图）。
type TaskMailboxInfo struct {
	TaskKey        string `json:"taskKey"`
	SessionID      string `json:"sessionId"`
	CreatedAt      string `json:"createdAt"`
	PendingCount   int    `json:"pendingCount"`
	DeliveredCount int    `json:"deliveredCount"`
}

// TaskWaitCheckpoint 单个检查点的等待结果。
type TaskWaitCheckpoint struct {
	Index      int                  `json:"index"`      // 第几个检查点（从 1 开始）
	ElapsedSec float64              `json:"elapsedSec"` // 累计等待秒数
	SliceSec   float64              `json:"sliceSec"`   // 本片等待秒数
	Messages   []TaskMailboxMessage `json:"messages"`   // 本片收到的消息（通常为空）
	Cancelled  bool                 `json:"cancelled"`  // ctx 已取消
	TimedOut   bool                 `json:"timedOut"`   // 已达累计上限
}

// ======================== 全局状态 ========================

var (
	taskMailboxMu sync.Mutex
	taskMailboxes = map[string]*TaskMailbox{}

	taskMsgSeq atomic.Uint64
	taskKeySeq atomic.Uint64
)

// newTaskMessageID 生成任务信箱内全局唯一消息 ID。
func newTaskMessageID() string {
	n := taskMsgSeq.Add(1)
	return fmt.Sprintf("tm_%d_%d", time.Now().UnixNano(), n)
}

// NewEphemeralTaskKey 为没有消息 ID 的临时任务（普通对话）生成隔离键。
func NewEphemeralTaskKey(sessionID string) string {
	n := taskKeySeq.Add(1)
	if sessionID == "" {
		sessionID = "anonymous"
	}
	return fmt.Sprintf("ephemeral:%s:%d:%d", sessionID, time.Now().UnixNano(), n)
}

// MessageTaskKey 由用户消息 ID 生成任务标识键。
// 这是 v2 的唯一定位方式：**任务 = 用户消息 ID**。
func MessageTaskKey(messageID int64) string {
	if messageID <= 0 {
		return ""
	}
	return fmt.Sprintf("msg:%d", messageID)
}

// ======================== 注册 / 注销 ========================

// RegisterTaskMailbox 注册（或复用）一个任务信箱，返回其键。
// 引用计数 +1：同一任务可能有多处持有（如恢复执行），必须成对 Release。
func RegisterTaskMailbox(taskKey, sessionID string) string {
	if taskKey == "" {
		taskKey = NewEphemeralTaskKey(sessionID)
	}
	taskMailboxMu.Lock()
	defer taskMailboxMu.Unlock()

	if mb, ok := taskMailboxes[taskKey]; ok {
		mb.refs++
		mb.released = false
		return taskKey
	}
	taskMailboxes[taskKey] = &TaskMailbox{
		TaskKey:   taskKey,
		SessionID: sessionID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		pending:   []TaskMailboxMessage{},
		delivered: []TaskMailboxMessage{},
		refs:      1,
	}
	return taskKey
}

// ReleaseTaskMailbox 引用计数 -1，归零时销毁该任务信箱。
// 只唤醒本任务的等待者，且唤醒值为“信箱关闭”信号（nil），
// 不影响同一会话中其它任务的信箱。
func ReleaseTaskMailbox(taskKey string) {
	if taskKey == "" {
		return
	}
	taskMailboxMu.Lock()
	mb, ok := taskMailboxes[taskKey]
	if !ok {
		taskMailboxMu.Unlock()
		return
	}
	mb.refs--
	if mb.refs > 0 {
		taskMailboxMu.Unlock()
		return
	}
	delete(taskMailboxes, taskKey)
	waiters := mb.waiters
	mb.waiters = nil
	mb.released = true
	pending := len(mb.pending)
	taskMailboxMu.Unlock()

	// 通知等待者：信箱已关闭（发送 nil 作为哨兵，接收方据此立即返回）。
	for _, ch := range waiters {
		select {
		case ch <- TaskMailboxMessage{Source: "__closed__", TaskKey: taskKey}:
		default:
		}
		close(ch)
	}
	if pending > 0 {
		fmt.Printf("[MailboxV2] 销毁信箱 %s（遗留 %d 条未读）\n", taskKey, pending)
	} else {
		fmt.Printf("[MailboxV2] 销毁信箱 %s\n", taskKey)
	}
}

// ======================== 查询 ========================

// GetTaskMailbox 返回信箱快照（nil 表示不存在）。
func GetTaskMailbox(taskKey string) *TaskMailbox {
	taskMailboxMu.Lock()
	defer taskMailboxMu.Unlock()
	mb, ok := taskMailboxes[taskKey]
	if !ok {
		return nil
	}
	cp := *mb
	cp.pending = append([]TaskMailboxMessage{}, mb.pending...)
	cp.delivered = append([]TaskMailboxMessage{}, mb.delivered...)
	cp.waiters = nil
	return &cp
}

// ListTaskMailboxes 列出全部活跃任务信箱概要。
func ListTaskMailboxes() []TaskMailboxInfo {
	taskMailboxMu.Lock()
	defer taskMailboxMu.Unlock()
	out := make([]TaskMailboxInfo, 0, len(taskMailboxes))
	for _, mb := range taskMailboxes {
		out = append(out, TaskMailboxInfo{
			TaskKey:        mb.TaskKey,
			SessionID:      mb.SessionID,
			CreatedAt:      mb.CreatedAt,
			PendingCount:   len(mb.pending),
			DeliveredCount: len(mb.delivered),
		})
	}
	return out
}

// TaskMailboxPendingCount 任务信箱待消费消息数。
func TaskMailboxPendingCount(taskKey string) int {
	taskMailboxMu.Lock()
	defer taskMailboxMu.Unlock()
	if mb, ok := taskMailboxes[taskKey]; ok {
		return len(mb.pending)
	}
	return 0
}

// ActiveTaskKeysBySession 返回某会话下所有仍活跃的任务键（用于按会话投递）。
func ActiveTaskKeysBySession(sessionID string) []string {
	taskMailboxMu.Lock()
	defer taskMailboxMu.Unlock()
	keys := make([]string, 0, 4)
	for key, mb := range taskMailboxes {
		if mb.SessionID == sessionID {
			keys = append(keys, key)
		}
	}
	return keys
}

// ======================== 投递 ========================

// DeliverToTask 向指定任务信箱投递一条消息。
//
// 语义：**一次性投递**。若该任务正好有等待者，消息直接交给“第一个”等待者
// 并出队；否则留在 pending 中，等下一次 wait / 轮次注入时消费。
// 返回 false 表示任务信箱不存在（任务已结束）。
func DeliverToTask(taskKey, source, content string) bool {
	if taskKey == "" {
		return false
	}
	taskMailboxMu.Lock()
	mb, ok := taskMailboxes[taskKey]
	if !ok || mb.released {
		taskMailboxMu.Unlock()
		return false
	}
	msg := TaskMailboxMessage{
		ID:        newTaskMessageID(),
		TaskKey:   taskKey,
		SessionID: mb.SessionID,
		Source:    source,
		Content:   content,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	mb.delivered = append(mb.delivered, msg)
	if len(mb.delivered) > taskMailboxDeliveredCap {
		mb.delivered = mb.delivered[len(mb.delivered)-taskMailboxDeliveredCap:]
	}

	// 有等待者：跳过 pending，直接投给第一个等待者（take-once）。
	if len(mb.waiters) > 0 {
		ch := mb.waiters[0]
		mb.waiters = mb.waiters[1:]
		taskMailboxMu.Unlock()
		select {
		case ch <- msg:
		default: // 等待者已放弃（缓冲满/已关闭），回退到 pending
			taskMailboxMu.Lock()
			if cur, ok := taskMailboxes[taskKey]; ok && !cur.released {
				cur.pending = append(cur.pending, msg)
			}
			taskMailboxMu.Unlock()
		}
		return true
	}

	mb.pending = append(mb.pending, msg)
	taskMailboxMu.Unlock()
	return true
}

// DeliverToSession 向某会话下所有活跃任务各投递一份**独立副本**。
// 每个任务拿到自己的消息 ID，互不抢占、互不干扰。
// 返回成功投递的任务数。
func DeliverToSession(sessionID, source, content string) int {
	keys := ActiveTaskKeysBySession(sessionID)
	count := 0
	for _, k := range keys {
		if DeliverToTask(k, source, content) {
			count++
		}
	}
	return count
}

// DeliverToAll 向所有活跃任务各投一份，返回任务数。
func DeliverToAll(source, content string) int {
	taskMailboxMu.Lock()
	keys := make([]string, 0, len(taskMailboxes))
	for k := range taskMailboxes {
		keys = append(keys, k)
	}
	taskMailboxMu.Unlock()

	count := 0
	for _, k := range keys {
		if DeliverToTask(k, source, content) {
			count++
		}
	}
	return count
}

// ======================== 消费 ========================

// DrainTaskMailbox 取走并清空该任务的全部待消费消息。
func DrainTaskMailbox(taskKey string) []TaskMailboxMessage {
	taskMailboxMu.Lock()
	defer taskMailboxMu.Unlock()
	mb, ok := taskMailboxes[taskKey]
	if !ok || len(mb.pending) == 0 {
		return nil
	}
	msgs := append([]TaskMailboxMessage{}, mb.pending...)
	mb.pending = mb.pending[:0]
	return msgs
}

// ======================== 等待（检查点切片） ========================

// WaitTaskSlice 在任务信箱上做一次分片等待，最多等 slice。
// 返回 (消息, 是否被取消)。收到消息即返回（单条）。
func WaitTaskSlice(ctx context.Context, taskKey string, slice time.Duration) ([]TaskMailboxMessage, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	// 先看 pending
	taskMailboxMu.Lock()
	mb, ok := taskMailboxes[taskKey]
	if !ok || mb.released {
		taskMailboxMu.Unlock()
		return nil, false
	}
	if len(mb.pending) > 0 {
		msgs := append([]TaskMailboxMessage{}, mb.pending...)
		mb.pending = mb.pending[:0]
		taskMailboxMu.Unlock()
		return msgs, false
	}
	ch := make(chan TaskMailboxMessage, 1)
	mb.waiters = append(mb.waiters, ch)
	taskMailboxMu.Unlock()

	removeWaiter := func() {
		taskMailboxMu.Lock()
		if cur, ok := taskMailboxes[taskKey]; ok {
			for i, c := range cur.waiters {
				if c == ch {
					cur.waiters = append(cur.waiters[:i], cur.waiters[i+1:]...)
					break
				}
			}
		}
		taskMailboxMu.Unlock()
	}

	timer := time.NewTimer(slice)
	defer timer.Stop()

	select {
	case msg := <-ch:
		if msg.Source == "__closed__" {
			return nil, true
		}
		return []TaskMailboxMessage{msg}, false
	case <-ctx.Done():
		removeWaiter()
		return nil, true
	case <-timer.C:
		// 竞态兜底：定时器与投递同时发生，再查一次 pending
		removeWaiter()
		taskMailboxMu.Lock()
		defer taskMailboxMu.Unlock()
		if cur, ok := taskMailboxes[taskKey]; ok && len(cur.pending) > 0 {
			msgs := append([]TaskMailboxMessage{}, cur.pending...)
			cur.pending = cur.pending[:0]
			return msgs, false
		}
		return nil, false
	}
}

// WaitTaskSlices 在任务信箱上分片等待，每片结束回调一次 onCheckpoint。
// 收到消息 / ctx 取消 / 累计超时立即返回。
func WaitTaskSlices(
	ctx context.Context,
	taskKey string,
	totalTimeout time.Duration,
	sliceTimeout time.Duration,
	onCheckpoint func(TaskWaitCheckpoint),
) []TaskMailboxMessage {
	if ctx == nil {
		ctx = context.Background()
	}
	if sliceTimeout <= 0 {
		sliceTimeout = TaskWaitSliceV2
	}
	if totalTimeout <= 0 {
		totalTimeout = sliceTimeout
	}

	start := time.Now()
	index := 0
	var all []TaskMailboxMessage

	for {
		remaining := totalTimeout - time.Since(start)
		if remaining <= 0 {
			break
		}
		slice := sliceTimeout
		if slice > remaining {
			slice = remaining
		}

		index++
		msgs, cancelled := WaitTaskSlice(ctx, taskKey, slice)
		elapsed := time.Since(start)

		if len(msgs) > 0 {
			all = append(all, msgs...)
			if onCheckpoint != nil {
				onCheckpoint(TaskWaitCheckpoint{
					Index: index, ElapsedSec: elapsed.Seconds(), SliceSec: slice.Seconds(),
					Messages: msgs,
				})
			}
			return all
		}
		if cancelled {
			if onCheckpoint != nil {
				onCheckpoint(TaskWaitCheckpoint{
					Index: index, ElapsedSec: elapsed.Seconds(), SliceSec: slice.Seconds(),
					Cancelled: true,
				})
			}
			return all
		}
		if onCheckpoint != nil {
			onCheckpoint(TaskWaitCheckpoint{
				Index: index, ElapsedSec: elapsed.Seconds(), SliceSec: slice.Seconds(),
			})
		}
	}

	if onCheckpoint != nil {
		onCheckpoint(TaskWaitCheckpoint{
			Index: index + 1, ElapsedSec: time.Since(start).Seconds(), TimedOut: true,
		})
	}
	return all
}
