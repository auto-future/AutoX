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

// handleMessageQueueList 处理 GET /api/message-queue?userId=xxx
func handleMessageQueueList(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("userId")
	if userID == "" {
		writeError(w, http.StatusBadRequest, "缺少 userId")
		return
	}
	items, err := dao.ListQueueItems(userID)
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
		UserID   string                `json:"userId"`
		Text        string                `json:"text"`
		Attachments []dao.QueueAttachment `json:"attachments"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	log.Printf("[QueueAPI] >>>>>> 收到POST请求: userId=%s, text=%s", body.UserID, body.Text)
	if body.UserID == "" {
		writeError(w, http.StatusBadRequest, "缺少 userId")
		return
	}
	// 去 session：不再需要创建会话，直接以 user_id 归属写入
	// 计算 sort_order
	maxOrder, err := dao.GetQueueMaxSortOrder(body.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	atts := body.Attachments
	if atts == nil {
		atts = []dao.QueueAttachment{}
	}
	// ── 附件落盘 ──
	// 关键修复：调度器执行任务时看不到图片，根因是入队时附件只有 name/type/size，
	// 图片二进制从未离开浏览器。这里把前端传来的 base64 content 落盘成文件，
	// 并回填相对 DataDir 的 URL；之后调度器执行时按 URL 读回文件即可还原图片。
	if err := service.PersistQueueAttachments(body.UserID, atts); err != nil {
		log.Printf("[QueueAPI] 附件落盘失败: userId=%s, err=%v", body.UserID, err)
		writeError(w, http.StatusInternalServerError, "附件落盘失败: "+err.Error())
		return
	}
	// 先创建用户消息，再创建队列项并关联 message_id
	messageID, err := dao.CreateMessage(body.UserID, "user", &body.Text)
	if err != nil {
		log.Printf("[QueueAPI] 创建消息失败: userId=%s, err=%v", body.UserID, err)
		writeError(w, http.StatusInternalServerError, "创建消息失败: "+err.Error())
		return
	}
	log.Printf("[QueueAPI] 创建消息成功: messageID=%d", messageID)
	// 同步写 message_attachments，供历史回看与 GetMessageAttachments 使用
	for i := range atts {
		a := &atts[i]
		var suPtr *string
		if a.URL != "" {
			su := a.URL
			suPtr = &su
		}
		_, _ = dao.CreateAttachment(messageID, a.Name, a.Type, a.MimeType, a.Size, suPtr)
	}
	// 把图片附件转成多模态 content_parts 持久化，支持图片消息存储与查询（GetMessageParts / ListImageMessages）
	if partsJSON := service.BuildImagePartsFromQueueAttachments(body.UserID, body.Text, atts); partsJSON != "" {
		if err := dao.UpdateMessageParts(messageID, partsJSON); err != nil {
			log.Printf("[QueueAPI] 写入 content_parts 失败: messageID=%d, err=%v", messageID, err)
		}
	}
	id, err := dao.CreateQueueItem(body.UserID, messageID, atts, maxOrder+1)
	if err != nil {
		log.Printf("[QueueAPI] 创建队列项失败: userId=%s, messageID=%d, err=%v", body.UserID, messageID, err)
		writeError(w, http.StatusInternalServerError, "创建队列项失败: "+err.Error())
		return
	}
	log.Printf("[QueueAPI] >>>>>> 成功创建队列项: id=%d, messageId=%d, 附件数=%d", id, messageID, len(atts))
	writeOK(w, map[string]any{"ok": true, "id": id, "messageId": messageID})
}

// handleMessageQueueClear 处理 DELETE /api/message-queue?userId=xxx
func handleMessageQueueClear(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("userId")
	if userID == "" {
		writeError(w, http.StatusBadRequest, "缺少 userId")
		return
	}
	if err := dao.ClearQueue(userID); err != nil {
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

// handleQueueEvents 处理 GET /api/message-queue/events/{userID}
// SSE 订阅队列状态变更事件
func handleQueueEvents(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("userID")
	if userID == "" {
		writeError(w, http.StatusBadRequest, "缺少 userId")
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
	eventCh := service.SubscribeQueueEvents(userID)
	defer service.UnsubscribeQueueEvents(userID, eventCh)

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

// handleMessageParts 处理 GET /api/message-parts/{id}
// 返回指定消息的多模态内容（content_parts JSON），用于图片消息查询。
func handleMessageParts(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "无效的消息 ID")
		return
	}
	parts, err := dao.GetMessageParts(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var result any
	if parts == "" {
		result = []any{}
	} else {
		var arr []map[string]any
		if json.Unmarshal([]byte(parts), &arr) == nil {
			result = arr
		} else {
			result = parts
		}
	}
	writeOK(w, map[string]any{"messageId": id, "contentParts": result})
}

// handleImageMessages 处理 GET /api/image-messages?userId=xxx&limit=50
// 查询指定用户包含图片的消息（content_parts 中含 image_url），用于图片消息查询。
func handleImageMessages(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("userId")
	if userID == "" {
		userID = "default"
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	msgs, err := dao.ListImageMessages(userID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, msgs)
}