package api

import (
	"net/http"
	"strconv"

	"github.com/AutoX/go-server/internal/service"
)

// ======================== 信箱 API（v2：任务粒度） ========================
//
// v1 的信箱 API 全部以 sessionID 为键，导致同一会话内多个任务共享信箱，
// 出现「发给任务 B 的补充被任务 A 抢走」。v2 的信箱以任务（用户消息 ID）为键，
// 因此投递接口支持 messageId 精准投递，未指定时才退化为会话内广播。

// handleMailboxList 处理 GET /api/mailbox/list[?sessionId=xxx]
// 列出所有活跃任务信箱；带 sessionId 时只列该会话下的。
func handleMailboxList(w http.ResponseWriter, r *http.Request) {
	all := service.ListTaskMailboxes()
	sessionID := r.URL.Query().Get("sessionId")
	if sessionID == "" {
		writeOK(w, map[string]any{"count": len(all), "mailboxes": all})
		return
	}
	filtered := make([]service.TaskMailboxInfo, 0, len(all))
	for _, mb := range all {
		if mb.SessionID == sessionID {
			filtered = append(filtered, mb)
		}
	}
	writeOK(w, map[string]any{"count": len(filtered), "mailboxes": filtered})
}

// handleMailboxBroadcast 处理 POST /api/mailbox/broadcast
// 向所有活跃任务各投一份独立副本。
func handleMailboxBroadcast(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source  string `json:"source"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Content == "" {
		writeError(w, http.StatusBadRequest, "缺少 content")
		return
	}
	source := body.Source
	if source == "" {
		source = "manual"
	}
	count := service.DeliverToAll(source, body.Content)
	writeOK(w, map[string]any{"message": "已广播", "count": count})
}

// handleMailboxGet 处理 GET /api/mailbox/{sessionID}
// 返回该会话下所有活跃任务信箱的概要列表。
func handleMailboxGet(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "缺少 sessionId")
		return
	}
	keys := service.ActiveTaskKeysBySession(sessionID)
	boxes := make([]service.TaskMailboxInfo, 0, len(keys))
	for _, k := range keys {
		if mb := service.GetTaskMailbox(k); mb != nil {
			boxes = append(boxes, service.TaskMailboxInfo{
				TaskKey:      mb.TaskKey,
				SessionID:    mb.SessionID,
				CreatedAt:    mb.CreatedAt,
				PendingCount: service.TaskMailboxPendingCount(k),
			})
		}
	}
	writeOK(w, map[string]any{"count": len(boxes), "mailboxes": boxes})
}

// handleMailboxSend 处理 POST /api/mailbox/{sessionID}/send
// body: {"source":"manual", "content":"...", "messageId":123}
// 指定 messageId 时精准投递给该任务（推荐，前端就是这么用的）；
// 未指定 messageId 时退化为向该会话下所有活跃任务各投一份。
func handleMailboxSend(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "缺少 sessionId")
		return
	}
	var body struct {
		Source    string `json:"source"`
		Content   string `json:"content"`
		MessageID int64  `json:"messageId"`
		TaskKey   string `json:"taskKey"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Content == "" {
		writeError(w, http.StatusBadRequest, "缺少 content")
		return
	}
	source := body.Source
	if source == "" {
		source = "manual"
	}

	// 1) 显式 taskKey 优先
	if body.TaskKey != "" {
		if !service.DeliverToTask(body.TaskKey, source, body.Content) {
			writeError(w, http.StatusNotFound, "任务信箱不存在或已结束")
			return
		}
		writeOK(w, map[string]any{"message": "已投递", "taskKey": body.TaskKey})
		return
	}

	// 2) 按 messageId 精准投递（前端主用）
	if body.MessageID > 0 {
		taskKey := service.MessageTaskKey(body.MessageID)
		if !service.DeliverToTask(taskKey, source, body.Content) {
			writeError(w, http.StatusNotFound, "任务信箱不存在或已结束: "+taskKey)
			return
		}
		writeOK(w, map[string]any{"message": "已投递", "taskKey": taskKey, "messageId": body.MessageID})
		return
	}

	// 3) 兼容 query 参数 messageId
	if q := r.URL.Query().Get("messageId"); q != "" {
		if id, err := strconv.ParseInt(q, 10, 64); err == nil && id > 0 {
			taskKey := service.MessageTaskKey(id)
			if !service.DeliverToTask(taskKey, source, body.Content) {
				writeError(w, http.StatusNotFound, "任务信箱不存在或已结束: "+taskKey)
				return
			}
			writeOK(w, map[string]any{"message": "已投递", "taskKey": taskKey, "messageId": id})
			return
		}
	}

	// 4) 兜底：会话内广播
	count := service.DeliverToSession(sessionID, source, body.Content)
	if count == 0 {
		writeError(w, http.StatusNotFound, "该会话当前没有活跃任务信箱")
		return
	}
	writeOK(w, map[string]any{"message": "已投递", "count": count})
}
