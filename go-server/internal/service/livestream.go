package service

import (
	"context"
	"sync"
)

// ======================== 实时任务缓冲层 ========================
//
// 作用：把「智能体任务的生命周期」与「HTTP 连接」解耦。
//
// 背景：早期实现中，SSE 响应一旦断开（页面刷新、切走标签页），
// handler 会直接 cancel 掉任务，导致刷新后任务已死、无法重连。
//
// 现在：任务启动时注册到本层，所有事件同时写入缓冲；
// 前端可通过 GET /api/ai/chat/live/{sessionId} 回放已有事件并订阅后续事件，
// 通过 POST /api/ai/chat/stop/{sessionId} 显式终止任务。

// LiveTask 一个正在运行（或刚结束）的对话任务
type LiveTask struct {
	SessionID string
	MessageID int64

	mu          sync.Mutex
	events      []StreamEvent
	done        bool
	subscribers map[chan StreamEvent]struct{}
	abort       context.CancelFunc
}

var (
	liveTasksMu sync.RWMutex
	liveTasks   = map[string]*LiveTask{}

	// 按 taskID 索引的并行任务表（支持多任务并行场景）
	liveTasksByIDMu sync.RWMutex
	liveTasksByID   = map[string]*LiveTask{}
)

// RegisterLiveTask 注册一个运行中的任务。
// abort 用于「停止」按钮真正终止任务；可为 nil。
func RegisterLiveTask(sessionID string, messageID int64, abort context.CancelFunc) *LiveTask {
	if sessionID == "" {
		return nil
	}
	t := &LiveTask{
		SessionID:   sessionID,
		MessageID:   messageID,
		subscribers: map[chan StreamEvent]struct{}{},
		abort:       abort,
	}
	liveTasksMu.Lock()
	liveTasks[sessionID] = t
	liveTasksMu.Unlock()
	return t
}

// getLiveTask 取任务（内部使用）
func getLiveTask(sessionID string) *LiveTask {
	liveTasksMu.RLock()
	defer liveTasksMu.RUnlock()
	return liveTasks[sessionID]
}

// PushLiveEvent 向任务缓冲追加事件，并广播给所有订阅者。
func PushLiveEvent(sessionID string, ev StreamEvent) {
	t := getLiveTask(sessionID)
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.events = appendLiveEventCapped(t.events, ev)
	subs := make([]chan StreamEvent, 0, len(t.subscribers))
	for ch := range t.subscribers {
		subs = append(subs, ch)
	}
	t.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- ev:
		default: // 订阅者消费过慢，丢弃该条，避免阻塞任务
		}
	}
}

// FinishLiveTask 标记任务结束，关闭所有订阅通道。
func FinishLiveTask(sessionID string) {
	t := getLiveTask(sessionID)
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.done = true
	subs := make([]chan StreamEvent, 0, len(t.subscribers))
	for ch := range t.subscribers {
		subs = append(subs, ch)
	}
	t.subscribers = map[chan StreamEvent]struct{}{}
	t.mu.Unlock()

	for _, ch := range subs {
		close(ch)
	}
}

// LiveTaskSnapshot 任务快照
type LiveTaskSnapshot struct {
	Events []StreamEvent
	Done   bool
}

// GetLiveTaskSnapshot 获取任务当前已产生的事件与完成状态。
// 第二个返回值表示任务是否存在。
func GetLiveTaskSnapshot(sessionID string) (LiveTaskSnapshot, bool) {
	t := getLiveTask(sessionID)
	if t == nil {
		return LiveTaskSnapshot{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	events := make([]StreamEvent, len(t.events))
	copy(events, t.events)
	return LiveTaskSnapshot{Events: events, Done: t.done}, true
}

// SubscribeLiveTask 订阅任务后续事件。
// 返回：已产生事件快照、事件通道（任务结束时关闭）、取消订阅函数。
// 第四个返回值表示任务是否存在。
func SubscribeLiveTask(sessionID string) ([]StreamEvent, <-chan StreamEvent, func(), bool) {
	t := getLiveTask(sessionID)
	if t == nil {
		return nil, nil, func() {}, false
	}

	t.mu.Lock()
	events := make([]StreamEvent, len(t.events))
	copy(events, t.events)
	done := t.done
	ch := make(chan StreamEvent, 64)
	if !done {
		t.subscribers[ch] = struct{}{}
	}
	t.mu.Unlock()

	if done {
		close(ch)
	}

	unsubscribe := func() {
		t.mu.Lock()
		if _, ok := t.subscribers[ch]; ok {
			delete(t.subscribers, ch)
			close(ch)
		}
		t.mu.Unlock()
	}

	return events, ch, unsubscribe, true
}

// StopLiveTask 显式终止任务（停止按钮）。
// 返回 false 表示任务不存在或已结束。
func StopLiveTask(sessionID string) bool {
	t := getLiveTask(sessionID)
	if t == nil {
		return false
	}
	t.mu.Lock()
	done := t.done
	abort := t.abort
	t.mu.Unlock()
	if done || abort == nil {
		return false
	}
	abort()
	return true
}

// GetLiveTaskMessageID 获取运行中任务对应的助手消息 id。
// 停止按钮需要用它把「已停止」状态写到正确的消息上。
// 返回 (0, false) 表示任务不存在或已结束。
func GetLiveTaskMessageID(sessionID string) (int64, bool) {
	t := getLiveTask(sessionID)
	if t == nil {
		return 0, false
	}
	t.mu.Lock()
	done := t.done
	msgID := t.MessageID
	t.mu.Unlock()
	if done || msgID == 0 {
		return 0, false
	}
	return msgID, true
}

// RemoveLiveTask 从注册表移除任务（任务收尾后调用，避免内存泄漏）。
func RemoveLiveTask(sessionID string) {
	liveTasksMu.Lock()
	delete(liveTasks, sessionID)
	liveTasksMu.Unlock()
}

// ======================== 按 TaskID 索引的并行任务接口 ========================
//
// 支持多任务并行场景：每个任务有独立的 taskID，通过 taskID 注册 / 查找 / 订阅。
// 与上述 sessionID 维度的接口并行工作，互不干扰。

// RegisterLiveTaskByID 按 taskID 注册运行中的任务
func RegisterLiveTaskByID(taskID string, messageID int64, abort context.CancelFunc) *LiveTask {
	if taskID == "" {
		return nil
	}
	t := &LiveTask{
		SessionID:   taskID, // 复用 SessionID 字段存储标识
		MessageID:   messageID,
		subscribers: map[chan StreamEvent]struct{}{},
		abort:       abort,
	}
	liveTasksByIDMu.Lock()
	liveTasksByID[taskID] = t
	liveTasksByIDMu.Unlock()
	return t
}

// getLiveTaskByID 按 taskID 获取任务
func getLiveTaskByID(taskID string) *LiveTask {
	liveTasksByIDMu.RLock()
	defer liveTasksByIDMu.RUnlock()
	return liveTasksByID[taskID]
}

// PushLiveEventByID 向任务缓冲追加事件（按 taskID）
func PushLiveEventByID(taskID string, ev StreamEvent) {
	t := getLiveTaskByID(taskID)
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.events = appendLiveEventCapped(t.events, ev)
	subs := make([]chan StreamEvent, 0, len(t.subscribers))
	for ch := range t.subscribers {
		subs = append(subs, ch)
	}
	t.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// FinishLiveTaskByID 标记任务结束（按 taskID）
func FinishLiveTaskByID(taskID string) {
	t := getLiveTaskByID(taskID)
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.done = true
	subs := make([]chan StreamEvent, 0, len(t.subscribers))
	for ch := range t.subscribers {
		subs = append(subs, ch)
	}
	t.subscribers = map[chan StreamEvent]struct{}{}
	t.mu.Unlock()

	for _, ch := range subs {
		close(ch)
	}
}

// GetLiveTaskSnapshotByID 获取任务快照（按 taskID）
func GetLiveTaskSnapshotByID(taskID string) (LiveTaskSnapshot, bool) {
	t := getLiveTaskByID(taskID)
	if t == nil {
		return LiveTaskSnapshot{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	events := make([]StreamEvent, len(t.events))
	copy(events, t.events)
	return LiveTaskSnapshot{Events: events, Done: t.done}, true
}

// SubscribeLiveTaskByID 订阅任务后续事件（按 taskID）
func SubscribeLiveTaskByID(taskID string) ([]StreamEvent, <-chan StreamEvent, func(), bool) {
	t := getLiveTaskByID(taskID)
	if t == nil {
		return nil, nil, func() {}, false
	}

	t.mu.Lock()
	events := make([]StreamEvent, len(t.events))
	copy(events, t.events)
	done := t.done
	ch := make(chan StreamEvent, 64)
	if !done {
		t.subscribers[ch] = struct{}{}
	}
	t.mu.Unlock()

	if done {
		close(ch)
	}

	unsubscribe := func() {
		t.mu.Lock()
		if _, ok := t.subscribers[ch]; ok {
			delete(t.subscribers, ch)
			close(ch)
		}
		t.mu.Unlock()
	}

	return events, ch, unsubscribe, true
}

// StopLiveTaskByID 显式终止任务（按 taskID）
func StopLiveTaskByID(taskID string) bool {
	t := getLiveTaskByID(taskID)
	if t == nil {
		return false
	}
	t.mu.Lock()
	done := t.done
	abort := t.abort
	t.mu.Unlock()
	if done || abort == nil {
		return false
	}
	abort()
	return true
}

// RemoveLiveTaskByID 从注册表移除任务（按 taskID）
func RemoveLiveTaskByID(taskID string) {
	liveTasksByIDMu.Lock()
	delete(liveTasksByID, taskID)
	liveTasksByIDMu.Unlock()
}
// maxLiveEventsPerTask 单个任务缓冲的事件上限。
// 长回答（尤其模型输出快、事件密集）会把事件数组无限拉大，刷新重连回放时
// JSON 序列化整段数组会短暂卡住 HTTP handler，也拖高内存。超限时丢弃最旧的 text 事件，
// 关键事件（done/final_text/action/observation/tool_result）不受影响。
const maxLiveEventsPerTask = 4000

// appendLiveEventCapped 追加事件并对数组长度做上限保护。
func appendLiveEventCapped(events []StreamEvent, ev StreamEvent) []StreamEvent {
	events = append(events, ev)
	if len(events) <= maxLiveEventsPerTask {
		return events
	}
	// 超出上限：丢弃最旧的一条「text」事件（内容重复度最高，回放缺失影响最小）
	for i := 0; i < len(events); i++ {
		if events[i].Type == "text" {
			events = append(events[:i], events[i+1:]...)
			return events
		}
	}
	// 没有可丢的 text 事件时，直接丢掉最旧的一条
	return events[1:]
}
