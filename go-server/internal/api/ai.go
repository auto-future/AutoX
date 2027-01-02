package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== AI 对话 ========================

// chatRequestBody 对话请求体
type chatRequestBody struct {
	Messages     []service.ChatMessage `json:"messages"`
	APIKey       string                `json:"apiKey"`
	APIURL       string                `json:"apiUrl"`
	Model        string                `json:"model"`
	UseKnowledge *bool                 `json:"useKnowledge"`
	ProjectID    string                `json:"projectId"`
	UseMCP       *bool                 `json:"useMCP"`
	GeneralMode  *bool                 `json:"generalMode"`
	UserID    string                `json:"userId"`
}

// parseChatRequest 解析对话请求（支持 JSON 与 multipart/form-data）
func parseChatRequest(r *http.Request) (*chatRequestBody, []service.ChatAttachment, error) {
	contentType := r.Header.Get("Content-Type")

	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			return nil, nil, err
		}
		var body chatRequestBody
		if data := r.FormValue("data"); data != "" {
			if err := json.Unmarshal([]byte(data), &body); err != nil {
				return nil, nil, fmt.Errorf("解析 data 字段失败: %w", err)
			}
		}

		attachments := []service.ChatAttachment{}
		if r.MultipartForm != nil {
			for _, headers := range r.MultipartForm.File {
				for _, fh := range headers {
					file, err := fh.Open()
					if err != nil {
						continue
					}
					tmp, err := os.CreateTemp("", "acm-upload-*")
					if err != nil {
						file.Close()
						continue
					}
					_, _ = io.Copy(tmp, file)
					tmp.Close()
					file.Close()

					att, err := service.ReadAttachment(tmp.Name(), fh.Filename, fh.Header.Get("Content-Type"))
					_ = os.Remove(tmp.Name())
					if err != nil {
						continue
					}
					attachments = append(attachments, *att)
				}
			}
		}
		return &body, attachments, nil
	}

	var body chatRequestBody
	if err := readJSON(r, &body); err != nil {
		return nil, nil, err
	}
	return &body, nil, nil
}

// buildChatParams 构建服务层参数
func buildChatParams(body *chatRequestBody, attachments []service.ChatAttachment) service.ChatParams {
	useMCP := false
	if body.UseMCP != nil {
		useMCP = *body.UseMCP
	}
	generalMode := false
	if body.GeneralMode != nil {
		generalMode = *body.GeneralMode
	}

	return service.ChatParams{
		Messages: body.Messages, Attachments: attachments,
		APIKey: body.APIKey, APIURL: body.APIURL, Model: body.Model,
		UseMCP: useMCP, GeneralMode: generalMode, UserID: body.UserID,
	}
}

// handleTestConnection 测试 AI 连接
func handleTestConnection(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIURL string `json:"apiUrl"`
		APIKey string `json:"apiKey"`
		Model  string `json:"model"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.APIURL == "" || body.APIKey == "" {
		writeError(w, http.StatusBadRequest, "缺少 apiUrl 或 apiKey")
		return
	}

	url := service.NormalizeBaseURL(body.APIURL) + "/chat/completions"
	model := body.Model
	if model == "" {
		model = "test"
	}

	payload, _ := json.Marshal(map[string]any{
		"model":            model,
		"messages":         []map[string]string{{"role": "user", "content": "hi"}},
		"max_tokens":       1,
		"reasoning_effort": "none",
	})

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(payload)))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+body.APIKey)

	fmt.Printf("[Test Connection] → %s\n", url)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			writeError(w, http.StatusGatewayTimeout, "连接超时（10秒）")
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300 ||
		resp.StatusCode == 401 || resp.StatusCode == 403

	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		parsed = string(raw)
	}
	fmt.Printf("[Test Connection] %s HTTP %d\n", map[bool]string{true: "✓", false: "✗"}[ok], resp.StatusCode)

	writeOK(w, map[string]any{"ok": ok, "status": resp.StatusCode, "body": parsed})
}

// handleChatStream 流式对话（SSE）
func handleChatStream(w http.ResponseWriter, r *http.Request) {
	body, attachments, err := parseChatRequest(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(body.Messages) == 0 {
		writeError(w, http.StatusBadRequest, "缺少 messages 参数")
		return
	}

	params := buildChatParams(body, attachments)

	// SSE 需要能主动 flush。优先用 http.ResponseController（Go 1.20+，可穿透中间件包装），
	// 回退到 http.Flusher 断言。
	rc := http.NewResponseController(w)
	flush := func() {
		if err := rc.Flush(); err != nil {
			// 底层不支持 flush 时忽略，不影响数据写出
			_ = err
		}
	}
	if _, ok := w.(http.Flusher); !ok {
		// 中间件包装后可能丢失 Flusher，此时用 ResponseController 探测
		if err := rc.Flush(); err != nil {
			writeError(w, http.StatusInternalServerError, "服务器不支持流式响应")
			return
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flush()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	events, err := service.ChatStream(ctx, params)
	if err != nil {
		data, _ := json.Marshal(map[string]any{"type": "error", "message": err.Error()})
		fmt.Fprintf(w, "data: %s\n\n", data)
		flush()
		return
	}

	// 发送任务元信息作为第一个事件（前端据此识别 messageID、排队状态等）
	taskMeta, _ := json.Marshal(map[string]any{
		"type":             "task_info",
		"messageId":        events.MessageID,
		"state":            events.State,
		"dependsOnMessage": events.DependsOnMessage,
		"evaluation":       events.Evaluation,
		"evalNote":         events.EvalNote,
		"remark":           events.Remark,
		"project":          events.Project,
	})
	fmt.Fprintf(w, "data: %s\n\n", taskMeta)
	flush()

	// 消费事件流
	eventCh := events.Events
	// 任务已与连接解耦（见 service.ChatStream 中的 taskCtx），
	// 这里继续消费事件直到结束，避免 out channel 写满阻塞任务；
	// 前端可通过 GET /api/ai/chat/live/{userId} 重连并回放。
	clientGone := false
	for {
		select {
		case <-r.Context().Done():
			if !clientGone {
				clientGone = true
				fmt.Printf("[Stream] 客户端断开连接，任务继续在后台执行\n")
			}
			if _, ok := <-eventCh; !ok {
				return
			}
		case ev, ok := <-eventCh:
			if !ok {
				if !clientGone {
					fmt.Fprint(w, "data: [DONE]\n\n")
					flush()
				}
				return
			}
			if clientGone {
				continue
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			flush()
		}
	}
}

// ======================== 实时任务重连 / 停止 ========================

// handleChatLive 回放并订阅某个会话正在运行的任务事件（SSE）。
// 页面刷新后前端调用此接口重建连接，先回放已产生事件，再接收后续事件。
func handleChatLive(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("userId")
	if userID == "" {
		writeError(w, http.StatusBadRequest, "缺少 userId")
		return
	}

	// 先探测任务是否存在，不存在直接 404，前端据此退回轮询
	if _, ok := service.GetLiveTaskSnapshot(userID); !ok {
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

	replay, ch, unsubscribe, ok := service.SubscribeLiveTask(userID)
	if !ok {
		return
	}
	defer unsubscribe()

	// 回放已产生的事件
	for _, ev := range replay {
		data, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
	flush()

	// 心跳，防止中间层断开空闲连接
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			// 客户端断开只取消订阅，不影响任务
			return
		case <-ticker.C:
			fmt.Fprint(w, ": ping\n\n")
			flush()
		case ev, open := <-ch:
			if !open {
				fmt.Fprint(w, "data: [DONE]\n\n")
				flush()
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			flush()
		}
	}
}

// handleChatStop 显式停止某个会话正在运行的任务。
// 停止后把该轮对话持久化标记为「已停止」，前端据此展示状态而不是一直停留在「运行中」。
func handleChatStop(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("userId")
	if userID == "" {
		writeError(w, http.StatusBadRequest, "缺少 userId")
		return
	}
	// 必须在 StopLiveTask 之前取 messageID：中断后任务可能很快被清理
	msgID, hasMsg := service.GetLiveTaskMessageID(userID)
	ok := service.StopLiveTask(userID)

	if ok && hasMsg {
		if err := dao.AppendStoppedLog(msgID, 0); err != nil {
			fmt.Printf("[Stop] 写入已停止标记失败: %v\n", err)
		}
	}

	writeOK(w, map[string]any{"ok": ok})
}