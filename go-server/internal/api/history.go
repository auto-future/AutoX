package api

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== 会话历史 ========================

func handleHistoryList(w http.ResponseWriter, r *http.Request) {
	sessions, err := dao.ListSessions()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, sessions)
}

func handleHistorySave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID       string `json:"id"`
		Messages []struct {
			Role        string `json:"role"`
			Content     string `json:"content"`
			Attachments []struct {
				FileName string `json:"fileName"`
				Name     string `json:"name"`
				FileType string `json:"type"`
				MimeType string `json:"mimeType"`
				FileSize int64  `json:"size"`
			} `json:"attachments"`
		} `json:"messages"`
		DisplayMessages []struct {
			ID          int64 `json:"id"`
			AgentEvents []struct {
				Type        string         `json:"type"`
				Round       int            `json:"round"`
				Content     string         `json:"content"`
				Tool        string         `json:"tool"`
				Args        map[string]any `json:"args"`
				Result      string         `json:"result"`
				Error       string         `json:"error"`
				TotalRounds int            `json:"totalRounds"`
			} `json:"agentEvents"`
		} `json:"displayMessages"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.ID == "" {
		writeError(w, http.StatusBadRequest, "缺少 id")
		return
	}

	existing, err := dao.GetSession(body.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		if err := dao.CreateSession(body.ID); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	existingCount := 0
	if existing != nil {
		existingCount = len(existing.Messages)
	}

	// 智能去重：逐条按 role+content 与数据库已有消息做前缀比对。
	// 前端 saveHistory 发送的是全量 messages（不含数据库 id），而后端在流式对话中
	// 已通过 dao.CreateMessage 创建了 assistant 消息（含 execution_logs）。
	// 若只比较首尾（旧逻辑），几乎永远不匹配 → 重复创建 assistant 消息，
	// 导致前端渲染出重复/空白的助手消息、步骤区错乱。
	// 这里改为：从第 0 条开始逐条比对，匹配则跳过，遇到第一个不匹配处停止，
	// 从该位置开始创建新消息。
	startIdx := 0
	if existing != nil && existingCount > 0 {
		matchLimit := len(body.Messages)
		if existingCount < matchLimit {
			matchLimit = existingCount
		}
		for startIdx < matchLimit {
			incoming := body.Messages[startIdx]
			existingMsg := existing.Messages[startIdx]
			existingContent, _ := existingMsg.Content.(string)
			if existingMsg.Role == incoming.Role && existingContent == incoming.Content {
				startIdx++
			} else {
				break
			}
		}
	}

	for i := startIdx; i < len(body.Messages); i++ {
		msg := body.Messages[i]
		var contentPtr *string
		if msg.Content != "" {
			contentPtr = &msg.Content
		}
		msgID, err := dao.CreateMessage(body.ID, msg.Role, contentPtr)
		if err != nil {
			continue
		}
		for _, att := range msg.Attachments {
			name := att.FileName
			if name == "" {
				name = att.Name
			}
			fileType := att.FileType
			if fileType == "" {
				fileType = "file"
			}
			mimeType := att.MimeType
			if mimeType == "" {
				mimeType = "text/plain"
			}
			_, _ = dao.CreateAttachment(msgID, name, fileType, mimeType, att.FileSize, nil)
		}
	}

	// 保存执行日志（仅对尚无日志的消息创建，避免重复）
	if existing != nil {
		for _, dm := range body.DisplayMessages {
			if dm.ID == 0 || len(dm.AgentEvents) == 0 {
				continue
			}
			// 已有日志的消息跳过（logSummary 的 key 为字符串 messageId）
			if _, has := existing.LogSummary[fmt.Sprintf("%d", dm.ID)]; has {
				continue
			}
			for _, ev := range dm.AgentEvents {
				params := dao.ExecutionLogParams{
					SessionID: body.ID, MessageID: dm.ID,
					EventType: ev.Type, Round: ev.Round,
					Content: ev.Content, ToolName: ev.Tool,
					Result: ev.Result, Error: ev.Error, TotalRounds: ev.TotalRounds,
				}
				if len(ev.Args) > 0 {
					if data, err := jsonMarshal(ev.Args); err == nil {
						params.ToolArgs = data
					}
				}
				_, _ = dao.CreateExecutionLog(params)
			}
		}
	}

	writeOK(w, map[string]any{"ok": true})
}

func handleHistoryClear(w http.ResponseWriter, r *http.Request) {
	if err := dao.ClearAllSessions(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

func handleHistoryGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	session, err := dao.GetSession(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if session == nil {
		writeOK(w, session)
		return
	}
	// 补齐每条用户消息的项目归属与备注（运行时从任务管理器读取）
	for i := range session.Messages {
		if session.Messages[i].Role != "user" {
			continue
		}
		session.Messages[i].Project, session.Messages[i].Remark = service.TaskProjectRemark(session.Messages[i].ID)
	}
	writeOK(w, session)
}

func handleHistoryDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := dao.DeleteSession(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

func handleHistoryLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	messageID, err := strconv.ParseInt(r.URL.Query().Get("messageId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "缺少或非法的 messageId")
		return
	}
	logs, err := dao.GetExecutionLogsByMessage(id, messageID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, logs)
}

func handleHistoryFinalTexts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	texts, err := dao.GetFinalTexts(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, texts)
}

func handleHistoryDeleteMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	messageID, err := strconv.ParseInt(r.PathValue("messageId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "缺少或非法的 messageId")
		return
	}
	deleted, err := dao.DeleteMessagePair(id, messageID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(deleted) == 0 {
		writeError(w, http.StatusNotFound, "消息不存在或不是用户消息")
		return
	}
	writeOK(w, map[string]any{"ok": true, "deleted": deleted})
}
