package service

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// ======================== 上下文信箱 ========================

// MailboxMessage 信箱消息
type MailboxMessage struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp"`
	Read      bool   `json:"read"`
}

// Mailbox 单个信箱
type Mailbox struct {
	SessionID string           `json:"sessionId"`
	CreatedAt string           `json:"createdAt"`
	Pending   []MailboxMessage `json:"pending"`
	Delivered []MailboxMessage `json:"delivered"`
}

// MailboxInfo 信箱概要
type MailboxInfo struct {
	SessionID      string `json:"sessionId"`
	CreatedAt      string `json:"createdAt"`
	PendingCount   int    `json:"pendingCount"`
	DeliveredCount int    `json:"deliveredCount"`
}

// ======================== 等待策略常量 ========================
//
// wait_for 的等待被切成若干短片段，每片段结束生成一个「检查点」，
// 让智能体与前端都能及时感知进度，而不是一次性阻塞很长时间。
const (
	// DefaultWaitSlice 默认单片等待时长（秒级粒度，保证检查点足够密集）。
	DefaultWaitSlice = 3 * time.Second

	// DefaultWaitTotal 默认累计等待上限。刻意取小值：宁可让模型多轮调用，
	// 也不要单次长时间霸占执行循环。
	DefaultWaitTotal = 15 * time.Second

	// MaxWaitTotal 单次 wait_for 允许的最大累计等待时长。
	MaxWaitTotal = 30 * time.Second

	// MinWaitTotal 单次 wait_for 的最小累计等待时长，防止传 0 或负数。
	MinWaitTotal = 1 * time.Second
)

var (
	mailboxMu  sync.Mutex
	mailboxes  = map[string]*Mailbox{}
	waiters    = map[string][]chan []MailboxMessage{}
	msgCounter int
)

func generateMsgID() string {
	msgCounter++
	return fmt.Sprintf("msg_%d_%d", time.Now().UnixMilli(), msgCounter)
}

// CreateMailbox 创建信箱（已存在则复用）
func CreateMailbox(sessionID string) *Mailbox {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	if mb, ok := mailboxes[sessionID]; ok {
		return mb
	}
	mb := &Mailbox{
		SessionID: sessionID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Pending:   []MailboxMessage{},
		Delivered: []MailboxMessage{},
	}
	mailboxes[sessionID] = mb
	fmt.Printf("[Mailbox] 创建信箱: %s (当前活跃: %d)\n", sessionID, len(mailboxes))
	return mb
}

// DestroyMailbox 销毁信箱
func DestroyMailbox(sessionID string) {
	mailboxMu.Lock()
	mb, ok := mailboxes[sessionID]
	if ok {
		fmt.Printf("[Mailbox] 销毁信箱: %s (遗留 %d 条未读)\n", sessionID, len(mb.Pending))
		delete(mailboxes, sessionID)
	}
	// 唤醒所有等待者（空数组表示信箱已关闭）
	for _, ch := range waiters[sessionID] {
		select {
		case ch <- []MailboxMessage{}:
		default:
		}
	}
	delete(waiters, sessionID)
	mailboxMu.Unlock()
}

// GetMailbox 获取信箱详情
func GetMailbox(sessionID string) *Mailbox {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	if mb, ok := mailboxes[sessionID]; ok {
		cp := *mb
		return &cp
	}
	return nil
}

// ListMailboxes 列出所有活跃信箱
func ListMailboxes() []MailboxInfo {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	out := make([]MailboxInfo, 0, len(mailboxes))
	for _, mb := range mailboxes {
		out = append(out, MailboxInfo{
			SessionID:      mb.SessionID,
			CreatedAt:      mb.CreatedAt,
			PendingCount:   len(mb.Pending),
			DeliveredCount: len(mb.Delivered),
		})
	}
	return out
}

// SendToMailbox 向指定信箱投递消息
func SendToMailbox(sessionID, source, content string) bool {
	mailboxMu.Lock()
	mb, ok := mailboxes[sessionID]
	if !ok {
		mailboxMu.Unlock()
		return false
	}
	msg := MailboxMessage{
		ID: generateMsgID(), Source: source, Content: content,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	mb.Pending = append(mb.Pending, msg)
	mb.Delivered = append(mb.Delivered, msg)
	if len(mb.Delivered) > 50 {
		mb.Delivered = mb.Delivered[len(mb.Delivered)-50:]
	}
	// 唤醒等待者。注意：只有确实存在等待者时才把 Pending 消费掉；
	// 否则消息必须留在 Pending 中供后续 wait_for 读取，
	// 否则「异步任务在调用 wait_for 之前就完成」时消息会被永久丢弃。
	chans := waiters[sessionID]
	var msgs []MailboxMessage
	if len(chans) > 0 {
		delete(waiters, sessionID)
		msgs = append([]MailboxMessage{}, mb.Pending...)
		mb.Pending = []MailboxMessage{}
	}
	mailboxMu.Unlock()

	fmt.Printf("[Mailbox] 投递到 %s: source=%s, 长度=%d\n", sessionID, source, len(content))
	for _, ch := range chans {
		select {
		case ch <- msgs:
		default:
		}
	}
	return true
}

// BroadcastToAll 广播消息到所有活跃信箱，返回投递数量
func BroadcastToAll(source, content string) int {
	mailboxMu.Lock()
	ids := make([]string, 0, len(mailboxes))
	for id := range mailboxes {
		ids = append(ids, id)
	}
	mailboxMu.Unlock()

	count := 0
	for _, id := range ids {
		if SendToMailbox(id, source, content) {
			count++
		}
	}
	fmt.Printf("[Mailbox] 广播: source=%s, 投递到 %d 个信箱\n", source, count)
	return count
}

// ReadMailbox 读取并清空待处理消息
func ReadMailbox(sessionID string) []MailboxMessage {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	mb, ok := mailboxes[sessionID]
	if !ok || len(mb.Pending) == 0 {
		return []MailboxMessage{}
	}
	msgs := append([]MailboxMessage{}, mb.Pending...)
	for i := range msgs {
		msgs[i].Read = true
	}
	mb.Pending = []MailboxMessage{}
	return msgs
}

// PendingCount 待处理消息数量
func PendingCount(sessionID string) int {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	if mb, ok := mailboxes[sessionID]; ok {
		return len(mb.Pending)
	}
	return 0
}

// WaitForMailboxContext 阻塞等待信箱消息，支持通过 context 取消。
// 停止任务时需要立即从 wait_for 返回，否则会一直阻塞到 timeout。
func WaitForMailboxContext(ctx context.Context, sessionID string, timeout time.Duration) []MailboxMessage {
	if ctx == nil {
		ctx = context.Background()
	}
	// 已有待处理消息立即返回
	if PendingCount(sessionID) > 0 {
		return ReadMailbox(sessionID)
	}

	ch := make(chan []MailboxMessage, 1)
	mailboxMu.Lock()
	waiters[sessionID] = append(waiters[sessionID], ch)
	mailboxMu.Unlock()

	removeWaiter := func() {
		mailboxMu.Lock()
		list := waiters[sessionID]
		for i, c := range list {
			if c == ch {
				waiters[sessionID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		mailboxMu.Unlock()
	}

	select {
	case msgs := <-ch:
		return msgs
	case <-ctx.Done():
		removeWaiter()
		return []MailboxMessage{}
	case <-time.After(timeout):
		removeWaiter()
		fmt.Printf("[Mailbox] 等待超时: %s (%v)\n", sessionID, timeout)
		return []MailboxMessage{}
	}
}

// ======================== 切片等待（检查点） ========================

// WaitForCheckpoint 单个检查点的等待结果。
type WaitForCheckpoint struct {
	Index      int              `json:"index"`      // 第几个检查点（从 1 开始）
	ElapsedSec float64          `json:"elapsedSec"` // 累计已等待秒数
	SliceSec   float64          `json:"sliceSec"`   // 本片实际等待秒数
	Messages   []MailboxMessage `json:"messages"`   // 本片收到的消息（通常为空）
	Cancelled  bool             `json:"cancelled"`  // ctx 已取消（任务被停止）
	TimedOut   bool             `json:"timedOut"`   // 已到累计上限
}

// WaitForMailboxSlices 分段等待信箱消息，每片结束回调一次 onCheckpoint，
// 收到消息 / ctx 取消 / 累计超过 totalTimeout 时立刻返回。
//
// 设计目的：避免一次阻塞数百秒导致前端毫无反馈、上下文无法刷新，
// 同时让调用方能在每个检查点感知进度并及时止损。
func WaitForMailboxSlices(
	ctx context.Context,
	sessionID string,
	totalTimeout time.Duration,
	sliceTimeout time.Duration,
	onCheckpoint func(WaitForCheckpoint),
) []MailboxMessage {
	if ctx == nil {
		ctx = context.Background()
	}
	if sliceTimeout <= 0 {
		sliceTimeout = DefaultWaitSlice
	}
	if totalTimeout <= 0 {
		totalTimeout = sliceTimeout
	}

	// 已有待处理消息立即返回，不必等待；
	// 仍回调一次检查点，保持「每次返回前必定有检查点」的一致约定。
	if PendingCount(sessionID) > 0 {
		msgs := ReadMailbox(sessionID)
		if onCheckpoint != nil && len(msgs) > 0 {
			onCheckpoint(WaitForCheckpoint{Index: 1, ElapsedSec: 0, SliceSec: 0, Messages: msgs})
		}
		return msgs
	}

	start := time.Now()
	index := 0
	var all []MailboxMessage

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
		msgs, cancelled := waitMailboxOnce(ctx, sessionID, slice)
		elapsed := time.Since(start)

		if len(msgs) > 0 {
			all = append(all, msgs...)
			if onCheckpoint != nil {
				onCheckpoint(WaitForCheckpoint{
					Index: index, ElapsedSec: elapsed.Seconds(), SliceSec: slice.Seconds(),
					Messages: msgs,
				})
			}
			return all
		}

		if cancelled {
			if onCheckpoint != nil {
				onCheckpoint(WaitForCheckpoint{
					Index: index, ElapsedSec: elapsed.Seconds(), SliceSec: slice.Seconds(),
					Cancelled: true,
				})
			}
			return all
		}

		if onCheckpoint != nil {
			onCheckpoint(WaitForCheckpoint{
				Index: index, ElapsedSec: elapsed.Seconds(), SliceSec: slice.Seconds(),
			})
		}
	}

	// 超时是最终状态，用一个新序号的检查点汇报，避免与上一片的序号重复。
	if onCheckpoint != nil {
		onCheckpoint(WaitForCheckpoint{
			Index: index + 1, ElapsedSec: time.Since(start).Seconds(), TimedOut: true,
		})
	}
	return all
}

// waitMailboxOnce 注册一个等待者并最多等 d；返回消息与被取消标记。
func waitMailboxOnce(ctx context.Context, sessionID string, d time.Duration) ([]MailboxMessage, bool) {
	if PendingCount(sessionID) > 0 {
		return ReadMailbox(sessionID), false
	}

	ch := make(chan []MailboxMessage, 1)
	mailboxMu.Lock()
	waiters[sessionID] = append(waiters[sessionID], ch)
	mailboxMu.Unlock()

	remove := func() {
		mailboxMu.Lock()
		list := waiters[sessionID]
		for i, c := range list {
			if c == ch {
				waiters[sessionID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		mailboxMu.Unlock()
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case msgs := <-ch:
		return msgs, false
	case <-ctx.Done():
		remove()
		return nil, true
	case <-timer.C:
		// 定时器可能比消息晚到，兜底再读一次信箱，避免丢消息。
		remove()
		if PendingCount(sessionID) > 0 {
			return ReadMailbox(sessionID), false
		}
		return nil, false
	}
}

// WaitForMailbox 阻塞等待信箱消息，超时返回空数组
func WaitForMailbox(sessionID string, timeout time.Duration) []MailboxMessage {
	// 已有待处理消息立即返回
	if PendingCount(sessionID) > 0 {
		return ReadMailbox(sessionID)
	}

	ch := make(chan []MailboxMessage, 1)
	mailboxMu.Lock()
	waiters[sessionID] = append(waiters[sessionID], ch)
	mailboxMu.Unlock()

	select {
	case msgs := <-ch:
		return msgs
	case <-time.After(timeout):
		// 移除等待者
		mailboxMu.Lock()
		list := waiters[sessionID]
		for i, c := range list {
			if c == ch {
				waiters[sessionID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		mailboxMu.Unlock()
		fmt.Printf("[Mailbox] 等待超时: %s (%v)\n", sessionID, timeout)
		return []MailboxMessage{}
	}
}
