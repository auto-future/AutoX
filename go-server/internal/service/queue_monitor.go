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
			log.Printf("[QueueMonitor] 恢复卡住的 evaluating 队列项 %d (messageID=%d)", item.ID, item.MessageID)
			dao.UpdateMessageState(item.MessageID, dao.QueueStateWaiting)
		}
	}
	// 恢复 running 状态（应用重启后任务已不在运行，需要重新执行）
	if items, err := dao.ListQueueItemsByState(dao.QueueStateRunning); err == nil {
		for _, item := range items {
			log.Printf("[QueueMonitor] 恢复卡住的 running 队列项 %d (messageID=%d)", item.ID, item.MessageID)
			dao.UpdateMessageState(item.MessageID, dao.QueueStateWaiting)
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
	// 兜底修复：先按数据库真实消息状态解除依赖。
	// 之前依赖 ID 可能来自错误任务 ID，单靠 TaskManager 内存状态/LLM 返回 ID 会漏唤醒，
	// 导致前置消息已经 done，但 waiting 后续任务永远不执行。
	if cleared, err := dao.ResolveResolvedDependencies(); err != nil {
		log.Printf("[QueueMonitor] 清理已结束依赖失败: %v", err)
	} else if cleared > 0 {
		log.Printf("[QueueMonitor] 已按消息状态解除 %d 个等待依赖", cleared)
	}

	// 获取所有 waiting 状态的队列项
	items, err := dao.ListQueueItemsByState(dao.QueueStateWaiting)
	if err != nil {
		log.Printf("[QueueMonitor] 查询等待队列失败: %v", err)
		return
	}

	for _, item := range items {
		// 对于有依赖的任务，检查依赖是否已结束
		if item.DependsOn > 0 {
			depItem, err := dao.GetQueueItemByMessageID(item.DependsOn)
			if err != nil || depItem == nil {
				// 依赖任务不存在，可以直接执行
				log.Printf("[QueueMonitor] 队列项 %d 的依赖 %d 不存在，直接执行", item.ID, item.DependsOn)
				dao.UpdateQueueItemDepends(item.MessageID, dao.QueueStateWaiting, 0)
				item.DependsOn = 0 // 清除依赖
			} else if !isDependencyResolved(depItem.State) {
				// 依赖任务还没结束，跳过这个
				log.Printf("[QueueMonitor] 队列项 %d 等待依赖 %d (状态: %s)", item.ID, item.DependsOn, depItem.State)
				continue
			}
			// 依赖已结束，清除依赖关系，继续评估
			log.Printf("[QueueMonitor] 队列项 %d 的依赖 %d 已结束，开始评估", item.ID, item.DependsOn)
			dao.UpdateQueueItemDepends(item.MessageID, dao.QueueStateWaiting, 0)
			item.DependsOn = 0
		}

		// 直接评估并执行，所有任务都可以并行
		processQueueItem(item)
	}
}

// isDependencyResolved 判断依赖任务是否已结束。
// 失败和停止也必须解除后续等待，否则前置任务失败会让同项目后续任务永久卡住。
func isDependencyResolved(state dao.QueueState) bool {
	switch state {
	case dao.QueueStateDone, dao.QueueStateFailed, dao.QueueStateStopped:
		return true
	default:
		return false
	}
}

// processQueueItem 处理单个队列项
func processQueueItem(item dao.MessageQueueItem) {
	// 从 chat_messages 获取用户输入文本
	userInput, err := dao.GetMessageContent(item.MessageID)
	if err != nil {
		log.Printf("[QueueMonitor] 获取消息内容失败: %v", err)
		return
	}
	log.Printf("[QueueMonitor] 开始处理队列项 %d (messageID=%d): %s", item.ID, item.MessageID, userInput)

	tm := GetTaskManager()

	// 快速路径：没有运行中的任务，直接跳过评估进入 running
	if len(tm.GetRunningTasks()) == 0 {
		log.Printf("[QueueMonitor] 无运行中任务，直接进入 running: messageID=%d", item.MessageID)
		if err := dao.UpdateMessageState(item.MessageID, dao.QueueStateRunning); err != nil {
			log.Printf("[QueueMonitor] 更新状态为 running 失败: %v", err)
			return
		}
		// 计算项目归属与备注（无 LLM 时也要有真实归属，而不是“未指定”）
		quickProject := inferProjectFromText(userInput)
		quickRemark := summarizeRemark(userInput)
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:      "queue_item_running",
			QueueID:   item.ID,
			MessageID: item.MessageID,
			Project:   quickProject,
			Remark:    quickRemark,
		})
		// 创建任务并直接执行（跳过 LLM 评估）
		tm.SubmitWithoutEval(item.MessageID, item.SessionID, userInput, quickProject, quickRemark)
		executeQueueItem(item, nil)
		return
	}

	// 有运行中的任务，需要 LLM 评估是否相关
	if err := dao.UpdateMessageState(item.MessageID, dao.QueueStateEvaluating); err != nil {
		log.Printf("[QueueMonitor] 更新状态为 evaluating 失败: %v", err)
		return
	}

	submitResult := tm.Submit(item.MessageID, item.SessionID, userInput)
	log.Printf("[QueueMonitor] 评估完成: messageID=%d, state=%s, dependsOn=%d",
		submitResult.MessageID, submitResult.State, submitResult.DependsOnMessage)

	switch submitResult.State {
	case TaskStateReady:
		if err := dao.UpdateMessageState(item.MessageID, dao.QueueStateRunning); err != nil {
			log.Printf("[QueueMonitor] 更新状态为 running 失败: %v", err)
			return
		}
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:      "queue_item_running",
			QueueID:   item.ID,
			MessageID: item.MessageID,
		})
		executeQueueItem(item, submitResult)

	case TaskStateQueued:
		if err := dao.UpdateQueueItemDependsEval(item.MessageID, dao.QueueStateWaiting, submitResult.DependsOnMessage, submitResult.Evaluation); err != nil {
			log.Printf("[QueueMonitor] 更新状态为 waiting(依赖) 失败: %v", err)
			return
		}
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:       "queue_item_queued",
			QueueID:    item.ID,
			MessageID:  item.MessageID,
			DependsOn:  submitResult.DependsOnMessage,
			Evaluation: submitResult.Evaluation,
			Project:    submitResult.Project,
			Remark:     submitResult.Remark,
		})

	default:
		log.Printf("[QueueMonitor] 未知的任务状态: %s", submitResult.State)
		dao.UpdateMessageState(item.MessageID, dao.QueueStateFailed)
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:      "queue_item_failed",
			QueueID:   item.ID,
			MessageID: item.MessageID,
			Error:     "未知的任务状态: " + string(submitResult.State),
		})
	}
}

// executeQueueItem 执行队列项（调用 ChatStream）
func executeQueueItem(item dao.MessageQueueItem, submitResult *TaskSubmitResult) {
	// 从 chat_messages 获取用户输入文本
	userInput, err := dao.GetMessageContent(item.MessageID)
	if err != nil {
		log.Printf("[QueueMonitor] 获取消息内容失败: %v", err)
		dao.UpdateMessageState(item.MessageID, dao.QueueStateFailed)
		return
	}

	// 解析附件
	var attachments []ChatAttachment
	if item.Attachment != "" && item.Attachment != "[]" {
		// TODO: 解析附件 JSON 并读取文件内容
		// 目前先跳过，后续可以扩展
	}

	// 构建 ChatParams
	params := ChatParams{
		Messages:    []ChatMessage{{Role: "user", Content: userInput}},
		Attachments: attachments,
		SessionID:   item.SessionID,
		MessageID:   item.MessageID, // 使用 message_id 作为任务标识
		UseMCP:      true,
	}

	// 调用 ChatStream 执行
	ctx := context.Background()
	result, err := ChatStream(ctx, params)
	if err != nil {
		log.Printf("[QueueMonitor] ChatStream 执行失败: %v", err)
		// 执行失败，标记为 failed（保留在数据库）
		dao.UpdateMessageState(item.MessageID, dao.QueueStateFailed)
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:      "queue_item_failed",
			QueueID:   item.ID,
			MessageID: item.MessageID,
			Error:     err.Error(),
		})
		return
	}

	// 消费事件流（确保任务执行完成）
	go func() {
		for range result.Events {
			// 事件已由 ChatStream 内部推送到 SSE
		}
		// 执行完成，标记为 done（保留在数据库，不删除）
		dao.UpdateMessageState(item.MessageID, dao.QueueStateDone)
		PushQueueEvent(item.SessionID, QueueEvent{
			Type:      "queue_item_done",
			QueueID:   item.ID,
			MessageID: item.MessageID,
		})
		log.Printf("[QueueMonitor] 队列项 %d (messageID=%d) 执行完成", item.ID, item.MessageID)
	}()
}

// QueueEvent 队列事件（推送给前端）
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
