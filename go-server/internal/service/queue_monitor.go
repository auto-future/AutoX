// Package service —— 消息队列事件总线 + 调度器启停入口。
//
// 本文件在 v2 中已被大幅精简：调度逻辑全部迁到 scheduler_v2.go，
// 这里只保留两件与前端契约相关的东西：
//
//  1. QueueEvent 事件总线（SSE 推送队列状态给前端队列面板）；
//  2. StartQueueMonitor / StopQueueMonitor —— 委托给 v2 调度器，
//     保证所有调用方（main.go、desktop 入口）无需改动。
package service

import "sync"

// ======================== 事件总线 ========================

// QueueEvent 队列状态变更事件（SSE 推给前端）。
//
// 注意：这里是前端契约，字段 JSON 名不可随意修改。
type QueueEvent struct {
	Type       string `json:"type"`                 // queue_item_queued / queue_item_running / queue_item_done / queue_item_failed
	QueueID    int64  `json:"queueId"`              // 队列项 ID
	MessageID  int64  `json:"messageId"`            // 消息 ID（同时作为任务标识）
	DependsOn  int64  `json:"dependsOn,omitempty"`  // 依赖的 message_id
	Evaluation string `json:"evaluation,omitempty"` // 评估结果
	Project    string `json:"project,omitempty"`    // 该输入所属项目/归属
	Remark     string `json:"remark,omitempty"`     // 用户输入备注
	Error      string `json:"error,omitempty"`      // 错误信息
}

var (
	queueEventsMu sync.RWMutex
	queueEvents   = map[string][]chan QueueEvent{} // sessionID -> subscribers
)

// PushQueueEvent 推送队列事件给订阅者（非阻塞，慢消费者丢事件）。
func PushQueueEvent(sessionID string, event QueueEvent) {
	queueEventsMu.RLock()
	subs := queueEvents[sessionID]
	queueEventsMu.RUnlock()

	for _, ch := range subs {
		select {
		case ch <- event:
		default:
			// 订阅者消费过慢，跳过该事件
		}
	}
}

// SubscribeQueueEvents 订阅某会话的队列事件。
func SubscribeQueueEvents(sessionID string) <-chan QueueEvent {
	ch := make(chan QueueEvent, 32)
	queueEventsMu.Lock()
	queueEvents[sessionID] = append(queueEvents[sessionID], ch)
	queueEventsMu.Unlock()
	return ch
}

// UnsubscribeQueueEvents 取消订阅并关闭通道。
func UnsubscribeQueueEvents(sessionID string, ch <-chan QueueEvent) {
	queueEventsMu.Lock()
	defer queueEventsMu.Unlock()

	subs := queueEvents[sessionID]
	for i, sub := range subs {
		if sub == ch {
			queueEvents[sessionID] = append(subs[:i], subs[i+1:]...)
			close(sub)
			break
		}
	}
	if len(queueEvents[sessionID]) == 0 {
		delete(queueEvents, sessionID)
	}
}

// ======================== 调度器启停（委托 v2） ========================

// StartQueueMonitor 启动队列调度。v2 起委托给 scheduler_v2。
func StartQueueMonitor() {
	StartTaskSchedulerV2()
}

// StopQueueMonitor 停止队列调度。
func StopQueueMonitor() {
	StopTaskSchedulerV2()
}
