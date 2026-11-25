package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== SSE 辅助函数 ========================

func writeSSEEvent(w http.ResponseWriter, ev service.StreamEvent) {
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	fmt.Fprintf(w, "data: %s\n\n", data)
}

func writeSSEDone(w http.ResponseWriter) {
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// ======================== 任务管理 API ========================

// handleTasks 处理 GET /api/tasks
// 获取所有任务列表（含 token 统计）
func handleTasks(w http.ResponseWriter, r *http.Request) {
	tm := service.GetTaskManager()
	limit := queryInt(r, "limit", 50)
	tasks := tm.GetAllTasks(limit)
	if tasks == nil {
		tasks = []service.TaskInfo{}
	}
	writeOK(w, tasks)
}

// handleTaskGet 处理 GET /api/tasks/{messageID}
// 获取任务详情（含 token 统计）
func handleTaskGet(w http.ResponseWriter, r *http.Request) {
	messageID, err := strconv.ParseInt(r.PathValue("messageID"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "messageId 必须是数字")
		return
	}

	tm := service.GetTaskManager()
	task := tm.GetTask(messageID)
	if task == nil {
		writeError(w, http.StatusNotFound, "任务不存在")
		return
	}
	info := tm.GetAllTasks(0)
	for _, t := range info {
		if t.MessageID == messageID {
			stats := tm.GetTokenStats(messageID)
			writeOK(w, map[string]any{
				"task":  t,
				"stats": stats,
			})
			return
		}
	}
	writeError(w, http.StatusNotFound, "任务不存在")
}

// handleTaskDelete 处理 DELETE /api/tasks/{messageID}
// 停止运行中的任务
func handleTaskDelete(w http.ResponseWriter, r *http.Request) {
	messageID, err := strconv.ParseInt(r.PathValue("messageID"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "messageId 必须是数字")
		return
	}

	tm := service.GetTaskManager()
	ok := tm.StopTask(messageID)
	msgIDStr := fmt.Sprintf("%d", messageID)
	if !ok {
		ok = service.StopLiveTaskByID(msgIDStr)
	}
	if ok {
		if task := tm.GetTask(messageID); task != nil && task.SessionID != "" && task.MessageID > 0 {
			if err := dao.AppendStoppedLog(task.SessionID, task.MessageID, 0); err != nil {
				fmt.Printf("[Stop] 写入已停止标记失败: %v\n", err)
			}
		}
	}
	writeOK(w, map[string]any{"ok": ok})
}

// handleTaskLive 处理 GET /api/tasks/{messageID}/live
// 订阅任务的实时事件流（SSE）
func handleTaskLive(w http.ResponseWriter, r *http.Request) {
	taskIDStr := r.PathValue("messageID")
	if taskIDStr == "" {
		writeError(w, http.StatusBadRequest, "缺少 messageId")
		return
	}

	// 先探测任务是否存在
	if _, ok := service.GetLiveTaskSnapshotByID(taskIDStr); !ok {
		writeError(w, http.StatusNotFound, "没有正在运行的任务")
		return
	}

	rc := http.NewResponseController(w)
	flush := func() { _ = rc.Flush() }

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flush()

	replay, ch, unsubscribe, ok := service.SubscribeLiveTaskByID(taskIDStr)
	if !ok {
		return
	}
	defer unsubscribe()

	// 回放已产生的事件
	for _, ev := range replay {
		writeSSEEvent(w, ev)
	}
	flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				writeSSEDone(w)
				flush()
				return
			}
			writeSSEEvent(w, ev)
			flush()
		}
	}
}
