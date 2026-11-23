package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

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

// handleTaskRoutes 分发 /api/tasks/ 下的子路由
func handleTaskRoutes(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/tasks/")
	path = strings.TrimSuffix(path, "/")

	// /api/tasks/{taskID}/live
	if strings.HasSuffix(path, "/live") {
		handleTaskLive(w, r)
		return
	}

	// /api/tasks/{taskID}
	handleTaskByID(w, r)
}

// handleTasks 处理 /api/tasks
//   GET  获取所有任务列表（含 token 统计）
func handleTasks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	tm := service.GetTaskManager()
	limit := queryInt(r, "limit", 50)
	tasks := tm.GetAllTasks(limit)
	if tasks == nil {
		tasks = []service.TaskInfo{}
	}
	writeOK(w, tasks)
}

// handleTaskByID 处理 /api/tasks/{taskID}
//   GET     获取任务详情（含 token 统计）
//   DELETE  停止运行中的任务
func handleTaskByID(w http.ResponseWriter, r *http.Request) {
	taskID := pathTail(r, "/api/tasks/")
	if taskID == "" {
		writeError(w, http.StatusBadRequest, "缺少 taskId")
		return
	}

	tm := service.GetTaskManager()

	switch r.Method {
	case http.MethodGet:
		task := tm.GetTask(taskID)
		if task == nil {
			writeError(w, http.StatusNotFound, "任务不存在")
			return
		}
		info := tm.GetAllTasks(0) // 获取所有，然后筛选
		for _, t := range info {
			if t.ID == taskID {
				stats := tm.GetTokenStats(taskID)
				writeOK(w, map[string]any{
					"task":  t,
					"stats": stats,
				})
				return
			}
		}
		writeError(w, http.StatusNotFound, "任务不存在")

	case http.MethodDelete:
		// 停止任务
		ok := tm.StopTask(taskID)
		if !ok {
			// 同时尝试停止 live task（兼容 sessionID 维度）
			ok = service.StopLiveTaskByID(taskID)
		}
		// 写入「已停止」标记到执行日志，前端据此展示「已停止」状态
		// 停止后任务仍在 TaskManager 中（不会被删除），可以取到 sessionID/messageID
		if ok {
			if task := tm.GetTask(taskID); task != nil && task.SessionID != "" && task.MessageID > 0 {
				if err := dao.AppendStoppedLog(task.SessionID, task.MessageID, 0); err != nil {
					fmt.Printf("[Stop] 写入已停止标记失败: %v\n", err)
				}
			}
		}
		writeOK(w, map[string]any{"ok": ok})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleTaskLive 处理 /api/tasks/{taskID}/live
//   GET  订阅任务的实时事件流（SSE）
func handleTaskLive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// 从路径提取 taskID: /api/tasks/{taskID}/live
	path := r.URL.Path
	taskID := ""
	// 移除前缀 /api/tasks/
	if len(path) > len("/api/tasks/") {
		rest := path[len("/api/tasks/"):]
		// 移除后缀 /live
		if idx := len(rest) - len("/live"); idx > 0 && rest[idx:] == "/live" {
			taskID = rest[:idx]
		}
	}
	if taskID == "" {
		writeError(w, http.StatusBadRequest, "缺少 taskId")
		return
	}

	// 先探测任务是否存在
	if _, ok := service.GetLiveTaskSnapshotByID(taskID); !ok {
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

	replay, ch, unsubscribe, ok := service.SubscribeLiveTaskByID(taskID)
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
