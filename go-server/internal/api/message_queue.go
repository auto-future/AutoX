package api

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== 消息队列 ========================

// handleMessageQueueList 处理 GET /api/message-queue?sessionId=xxx
func handleMessageQueueList(w http.ResponseWriter, r *http.Request) {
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
	// 补齐项目归属与备注：这两个字段不落库，运行时从任务管理器读取
	for i := range items {
		items[i].Project, items[i].Remark = service.TaskProjectRemark(items[i].MessageID)
	}
	writeOK(w, items)
}

// handleMessageQueueCreate 处理 POST /api/message-queue
func handleMessageQueueCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID   string                `json:"sessionId"`
		Text        string                `json:"text"`
		Attachments []dao.QueueAttachment `json:"attachments"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	log.Printf("[QueueAPI] >>>>>> 收到POST请求: sessionId=%s, text=%s", body.SessionID, body.Text)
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
	// 先创建用户消息，再创建队列项并关联 message_id
	messageID, err := dao.CreateMessage(body.SessionID, "user", &body.Text)
	if err != nil {
		log.Printf("[QueueAPI] 创建消息失败: sessionId=%s, err=%v", body.SessionID, err)
		writeError(w, http.StatusInternalServerError, "创建消息失败: "+err.Error())
		return
	}
	log.Printf("[QueueAPI] 创建消息成功: messageID=%d", messageID)
	id, err := dao.CreateQueueItem(body.SessionID, messageID, atts, maxOrder+1)
	if err != nil {
		log.Printf("[QueueAPI] 创建队列项失败: sessionId=%s, messageID=%d, err=%v", body.SessionID, messageID, err)
		writeError(w, http.StatusInternalServerError, "创建队列项失败: "+err.Error())
		return
	}
	log.Printf("[QueueAPI] >>>>>> 成功创建队列项: id=%d, messageId=%d", id, messageID)
	writeOK(w, map[string]any{"ok": true, "id": id, "messageId": messageID})
}

// handleMessageQueueClear 处理 DELETE /api/message-queue?sessionId=xxx
func handleMessageQueueClear(w http.ResponseWriter, r *http.Request) {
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
}

// handleMessageQueueDelete 处理 DELETE /api/message-queue/{id}
func handleMessageQueueDelete(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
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

// handleQueueEvents 处理 GET /api/message-queue/events/{sessionID}
// SSE 订阅队列状态变更事件
func handleQueueEvents(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "缺少 sessionId")
		return
	}

	// 设置 SSE 头
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	// 订阅队列事件
	eventCh := service.SubscribeQueueEvents(sessionID)
	defer service.UnsubscribeQueueEvents(sessionID, eventCh)

	// 心跳定时器
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-eventCh:
			if !ok {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := w.Write([]byte("data: " + string(data) + "\n\n")); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		case <-heartbeat.C:
			if _, err := w.Write([]byte(": heartbeat\n\n")); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}
}
