package api

import (
	"net/http"
	"strconv"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 消息队列 ========================

// handleMessageQueue 处理 /api/message-queue
//   GET  ?sessionId=xxx  获取会话的消息队列
//   POST                 添加消息到队列
//   DELETE ?sessionId=xxx 清空会话的队列
func handleMessageQueue(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		sessionID := r.URL.Query().Get("sessionId")
		if sessionID == "" {
			writeError(w, http.StatusBadRequest, "缺少 sessionId")
			return
		}
		items, err := dao.ListQueueItems(sessionID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if items == nil {
			items = []dao.MessageQueueItem{}
		}
		writeOK(w, items)

	case http.MethodPost:
		var body struct {
			SessionID   string                 `json:"sessionId"`
			Text        string                 `json:"text"`
			Attachments []dao.QueueAttachment `json:"attachments"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.SessionID == "" {
			writeError(w, http.StatusBadRequest, "缺少 sessionId")
			return
		}
		// 确保会话存在
		dao.EnsureSession(body.SessionID)
		// 计算 sort_order
		maxOrder, err := dao.GetQueueMaxSortOrder(body.SessionID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		atts := body.Attachments
		if atts == nil {
			atts = []dao.QueueAttachment{}
		}
		id, err := dao.CreateQueueItem(body.SessionID, body.Text, atts, maxOrder+1)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, map[string]any{"ok": true, "id": id})

	case http.MethodDelete:
		sessionID := r.URL.Query().Get("sessionId")
		if sessionID == "" {
			writeError(w, http.StatusBadRequest, "缺少 sessionId")
			return
		}
		if err := dao.ClearQueue(sessionID); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleMessageQueueItem 处理 /api/message-queue/{id}
//   DELETE  删除单条队列消息
func handleMessageQueueItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	idStr := pathTail(r, "/api/message-queue/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "非法的 id")
		return
	}
	if err := dao.DeleteQueueItem(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true})
}
