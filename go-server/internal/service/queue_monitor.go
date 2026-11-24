package service

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 队列监控线程 ========================
//
// 职责：
//  1. 定期扫描 waiting 状态的队列项
//  2. 提交给 TaskManager 评估
//  3. 评估通过则调用 ChatStream 执行
//  4. 评估为排队则更新 depends_on，等待依赖完成后自动执行
//  5. 执行完成后更新队列状态

var (
	queueMonitorRunning bool
	queueMonitorCtx     context.Context
	queueMonitorCancel  context.CancelFunc
)

// StartQueueMonitor 启动队列监控线程
func StartQueueMonitor() {
	if queueMonitorRunning {
		return
	}
	queueMonitorRunning = true
	queueMonitorCtx, queueMonitorCancel = context.WithCancel(context.Background())

	// 启动时恢复：将 evaluating/running 状态的队列项重置为 waiting
	// 处理应用崩溃/重启时任务卡住的情况
	recoverStuckQueueItems()

	go func() {
		log.Printf("[QueueMonitor] 启动队列监控线程")
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-queueMonitorCtx.Done():
				log.Printf("[QueueMonitor] 队列监控线程已停止")
				return
			case <-ticker.C:
				processQueueItems()
			}
		}
	}()
}

// recoverStuckQueueItems 恢复卡住的队列项（evaluating/running -> waiting）
func recoverStuckQueueItems() {
	// 恢复 evaluating 状态（评估中断，需要重新评估）
	if items, err := dao.ListQueueItemsByState(dao.QueueStateEvaluating); err == nil {
		for _, item := range items {
			log.Printf("[QueueMonitor] 恢复卡住的 evaluating 队列项 %d", item.ID)
			// evaluating 状态的 task_id 可能还没写入，重置为空
			dao.UpdateQueueItemTask(item.ID, "", dao.QueueStateWaiting, "")
		}
	}
	// 恢复 running 状态（应用重启后任务已不在运行，需要重新执行）
	if items, err := dao.ListQueueItemsByState(dao.QueueStateRunning); err == nil {
		for _, item := range items {
			log.Printf("[QueueMonitor] 恢复卡住的 running 队列项 %d, taskID=%s", item.ID, item.TaskID)
			// 保留 task_id，processQueueItem 会直接用它执行而不重新评估
			dao.UpdateQueueItemState(item.ID, dao.QueueStateWaiting)
		}
	}
}

// StopQueueMonitor 停止队列监控线程
func StopQueueMonitor() {
	if queueMonitorCancel != nil {
		queueMonitorCancel()
	}
	queueMonitorRunning = false
}

// processQueueItems 处理 waiting 状态的队列项
func processQueueItems() {
	// 获取所有 waiting 状态的队列项
	items, err := dao.ListQueueItemsByState(dao.QueueStateWaiting)
	if err != nil {
		log.Printf("[QueueMonitor] 查询等待队列失败: %v", err)
		return
	}

	for _, item := range items {
		// 对于有依赖的任务，检查依赖是否已完成
		if item.DependsOn != "" {
			// 检查依赖的任务是否已完成
			depItem, err := dao.GetQueueItemByTaskID(item.DependsOn)
			if err != nil || depItem == nil {
				// 依赖任务不存在，可以直接执行
				log.Printf("[QueueMonitor] 队列项 %d 的依赖 %s 不存在，直接执行", item.ID, item.DependsOn)
				dao.UpdateQueueItemTask(item.ID, item.TaskID, dao.QueueStateWaiting, "")
				item.DependsOn = "" // 清除依赖，下面会重新评估
			} else if depItem.State != dao.QueueStateDone {
				// 依赖任务还没完成，跳过这个
				log.Printf("[QueueMonitor] 队列项 %d 等待依赖 %s (状态: %s)", item.ID, item.DependsOn, depItem.State)
				continue
			}
			// 依赖已完成，清除依赖关系，继续评估
			log.Printf("[QueueMonitor] 队列项 %d 的依赖 %s 已完成，开始评估", item.ID, item.DependsOn)
			dao.UpdateQueueItemTask(item.ID, item.TaskID, dao.QueueStateWaiting, "")
			item.DependsOn = ""
		}

		// 直接评估并执行，所有任务都可以并行
		processQueueItem(item)
	}
}

// processQueueItem 处理单个队列项
func processQueueItem(item dao.MessageQueueItem) {
	log.Printf("[QueueMonitor] 开始处理队列项 %d: %s", item.ID, truncateStr(item.Text, 50))

	// 1. 更新状态为 evaluating
	if err := dao.UpdateQueueItemState(item.ID, dao.QueueStateEvaluating); err != nil {
		log.Printf("[QueueMonitor] 更新状态为 evaluating 失败: %v", err)
		return
	}

	var submitResult *TaskSubmitResult

	// 检查是否已经评估过（有 task_id）
	if item.TaskID != "" {
		// 已经评估过，直接使用现有 task_id，无需重新评估
		log.Printf("[QueueMonitor] 队列项 %d 已评估过 (taskID=%s)，直接执行", item.ID, item.TaskID)
		submitResult = &TaskSubmitResult{
			TaskID: item.TaskID,
			State:  TaskStateReady,
		}
	} else {
		// 首次评估
		tm := GetTaskManager()
		submitResult = tm.Submit(item.SessionID, item.Text)
		log.Printf("[QueueMonitor] 评估完成: taskID=%s, state=%s, dependsOn=%s",
			submitResult.TaskID, submitResult.State, submitResult.DependsOnTask)
	}

	// 2. 根据评估结果更新队列状态
	switch submitResult.State {
	case TaskStateReady:
		// 可以直接执行
		if err := dao.UpdateQueueItemTask(item.ID, submitResult.TaskID, dao.QueueStateRunning, ""); err != nil {
			log.Printf("[QueueMonitor] 更新状态为 running 失败: %v", err)
			return
		}
		// 推送队列状态变更事件
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:    "queue_item_running",
			QueueID: item.ID,
			TaskID:  submitResult.TaskID,
		})
		// 启动执行
		executeQueueItem(item, submitResult)

	case TaskStateQueued:
		// 需要等待依赖任务完成
		if err := dao.UpdateQueueItemTask(item.ID, submitResult.TaskID, dao.QueueStateWaiting, submitResult.DependsOnTask); err != nil {
			log.Printf("[QueueMonitor] 更新状态为 waiting(依赖) 失败: %v", err)
			return
		}
		// 推送排队事件
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:       "queue_item_queued",
			QueueID:    item.ID,
			TaskID:     submitResult.TaskID,
			DependsOn:  submitResult.DependsOnTask,
			Evaluation: submitResult.Evaluation,
		})

	default:
		log.Printf("[QueueMonitor] 未知的任务状态: %s", submitResult.State)
		// 评估失败，标记为 failed（保留在数据库）
		dao.UpdateQueueItemState(item.ID, dao.QueueStateFailed)
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:    "queue_item_failed",
			QueueID: item.ID,
			Error:   "未知的任务状态: " + string(submitResult.State),
		})
	}
}

// executeQueueItem 执行队列项（调用 ChatStream）
func executeQueueItem(item dao.MessageQueueItem, submitResult *TaskSubmitResult) {
	// 解析附件
	var attachments []ChatAttachment
	if item.Attachment != "" && item.Attachment != "[]" {
		// TODO: 解析附件 JSON 并读取文件内容
		// 目前先跳过，后续可以扩展
	}

	// 构建 ChatParams
	params := ChatParams{
		Messages:    []ChatMessage{{Role: "user", Content: item.Text}},
		Attachments: attachments,
		SessionID:   item.SessionID,
		TaskID:      submitResult.TaskID, // 传入已评估的 taskID
		UseMCP:      true,
	}

	// 调用 ChatStream 执行
	ctx := context.Background()
	result, err := ChatStream(ctx, params)
	if err != nil {
		log.Printf("[QueueMonitor] ChatStream 执行失败: %v", err)
		// 执行失败，标记为 failed（保留在数据库）
		dao.UpdateQueueItemState(item.ID, dao.QueueStateFailed)
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:    "queue_item_failed",
			QueueID: item.ID,
			TaskID:  submitResult.TaskID,
			Error:   err.Error(),
		})
		return
	}

	// 消费事件流（确保任务执行完成）
	go func() {
		for range result.Events {
			// 事件已由 ChatStream 内部推送到 SSE
		}
		// 执行完成，标记为 done（保留在数据库，不删除）
		dao.UpdateQueueItemState(item.ID, dao.QueueStateDone)
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:    "queue_item_done",
			QueueID: item.ID,
			TaskID:  submitResult.TaskID,
		})
		log.Printf("[QueueMonitor] 队列项 %d 执行完成", item.ID)
	}()
}

// QueueEvent 队列事件（推送给前端）
type QueueEvent struct {
	Type       string `json:"type"`                 // queue_item_queued / queue_item_running / queue_item_done / queue_item_failed
	QueueID    int64  `json:"queueId"`              // 队列项 ID
	TaskID     string `json:"taskId,omitempty"`     // 任务 ID
	DependsOn  string `json:"dependsOn,omitempty"`  // 依赖的任务 ID
	Evaluation string `json:"evaluation,omitempty"` // 评估结果
	Error      string `json:"error,omitempty"`      // 错误信息
}

var (
	queueEventsMu sync.RWMutex
	queueEvents   = map[string][]chan QueueEvent{} // sessionID -> subscribers
)

// PushQueueEvent 推送队列事件给订阅者
func PushQueueEvent(sessionID string, event QueueEvent) {
	queueEventsMu.RLock()
	subs := queueEvents[sessionID]
	queueEventsMu.RUnlock()

	for _, ch := range subs {
		select {
		case ch <- event:
		default:
			// 订阅者消费过慢，跳过
		}
	}
}

// SubscribeQueueEvents 订阅队列事件
func SubscribeQueueEvents(sessionID string) <-chan QueueEvent {
	ch := make(chan QueueEvent, 32)
	queueEventsMu.Lock()
	queueEvents[sessionID] = append(queueEvents[sessionID], ch)
	queueEventsMu.Unlock()
	return ch
}

// UnsubscribeQueueEvents 取消订阅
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
}

// truncateStr 截断字符串
func truncateStr(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}
