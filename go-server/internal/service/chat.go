package service

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 类型定义 ========================

// ChatAttachment 附件
type ChatAttachment struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // file | image
	MimeType string `json:"mimeType"`
	Content  string `json:"content"`
	Size     int64  `json:"size"`
}

// ChatParams 对话参数
type ChatParams struct {
	Messages    []ChatMessage
	Attachments []ChatAttachment
	APIKey      string
	APIURL      string
	Model       string
	UseMCP      bool
	GeneralMode bool
	SessionID   string
	MessageID   int64 // 可选：指定已有的消息 ID（作为任务标识）
}

// AgentEvent 智能体事件
type AgentEvent struct {
	Type        string         `json:"type"`
	Round       int            `json:"round"`
	Content     string         `json:"content,omitempty"`
	Tool        string         `json:"tool,omitempty"`
	Args        map[string]any `json:"args,omitempty"`
	Result      string         `json:"result,omitempty"`
	Error       string         `json:"error,omitempty"`
	Description string         `json:"description,omitempty"`
	TotalRounds int            `json:"totalRounds,omitempty"`
	MessageId   int64          `json:"messageId,omitempty"` // 助手消息 ID，用于前端步骤映射

	// ToolResult 工具结果的结构化识别结果（仅 type="tool_result" 时非空）。
	// 由 AnalyzeToolResult 生成，包含关键词/状态/文件/操作类型/是否存储等。
	ToolResult *ToolResultMeta `json:"toolResult,omitempty"`

	// Usage 本轮 token 用量（仅 type="done" 时非空），供前端实时展示本轮/本次消耗。
	Usage *Usage `json:"usage,omitempty"`
}

// StreamEvent 统一流式事件
type StreamEvent struct {
	Type    string      `json:"type"` // agent | text | done | error
	Data    *AgentEvent `json:"data,omitempty"`
	Content string      `json:"content,omitempty"`
	Reason  string      `json:"reason,omitempty"`
	Message string      `json:"message,omitempty"`
	Usage   *Usage      `json:"usage,omitempty"`
}

// accumulateUsage 把 src 的 token 用量累加到 dst（nil 安全）。
func accumulateUsage(dst, src *Usage) {
	if dst == nil || src == nil {
		return
	}
	dst.PromptTokens += src.PromptTokens
	dst.CompletionTokens += src.CompletionTokens
	dst.TotalTokens += src.TotalTokens
}


// ======================== 系统提示词 ========================

//go:embed agent_system.md
var defaultAgentPrompt string

var (
	agentPromptCache string
	agentPromptOnce  sync.Once
)

// loadAgentPrompt 加载智能体系统提示词。
// 优先读取外部文件 <项目根>/.data/prompts/agent_system.md（用户可编辑），
// 不存在则使用编译时嵌入的默认版本。
func loadAgentPrompt() string {
	agentPromptOnce.Do(func() {
		path := filepath.Join(filepath.Dir(config.AppDir), ".data", "prompts", "agent_system.md")
		if data, err := os.ReadFile(path); err == nil {
			if content := strings.TrimSpace(string(data)); content != "" {
				agentPromptCache = content
				fmt.Printf("[Agent] 已加载外部系统提示词: %s (%d 字节)\n", path, len(data))
				return
			}
		}
		agentPromptCache = strings.TrimSpace(defaultAgentPrompt)
		fmt.Printf("[Agent] 使用内嵌系统提示词 (%d 字节)\n", len(agentPromptCache))
	})
	return agentPromptCache
}

// buildSystemPrompt 构建系统提示词，每次调用都会重新获取目录信息并注入。
func buildSystemPrompt() string {
	prompt := loadAgentPrompt()

	// 动态注入当前进程所在目录：相对路径工具在未配置数据根目录时以此为基准。
	if cwd, err := os.Getwd(); err == nil && strings.TrimSpace(cwd) != "" {
		prompt += fmt.Sprintf("\n\n## 当前进程所在目录\n当前进程工作目录为：`%s`", cwd)
	}

	// 动态注入工作区目录：每次重新从配置读取，确保提示词中的路径始终是最新的。
	ws := config.DefaultWorkspace
	if ws == "" {
		// DefaultWorkspace 为空时（用户未设置），重新读取引导配置文件以防运行时更新。
		ws = config.LoadBootstrap().DefaultWorkspace
	}
	if ws != "" {
		prompt += fmt.Sprintf("\n\n## 当前工作区目录\n当前工作区根目录为：`%s`\n文件操作工具（read_file、write_file、list_directory、delete_file、edit_file_lines、delete_file_lines）的路径参数若为相对路径，请结合工具实际路径解析规则使用此目录", ws)
	}
	return prompt
}

// 最近对话历史注入时的单条内容上限（避免历史全文占用大量 token）
const (
	// MaxRecentHistoryUserChars 单条历史中用户输入的字符上限
	MaxRecentHistoryUserChars = 200
	// MaxRecentHistoryResultChars 单条历史中助手结果的字符上限
	MaxRecentHistoryResultChars = 500
	// MaxRecentHistoryEntries 注入系统提示词的最近对话条数（只保留最近几条，避免浪费 token）
	MaxRecentHistoryEntries = 5
)

// clipRunes 按 rune 截断字符串，超出时追加省略标记
func clipRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + fmt.Sprintf("...（已省略 %d 字符）", len(r)-max)
}

// buildRecentHistory 构建最近对话历史上下文（注入系统提示词）
//
// 只注入最近 limit 条对话，且对每条的用户输入与结果做长度截断，
// 避免历史内容过长浪费 token；更完整的历史可通过 searchMemory(scope: chat) 检索。
func buildRecentHistory(sessionID string, limit int) string {
	entries := dao.GetRecentHistory(limit)
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## 最近对话历史\n")
	b.WriteString("以下是本会话中之前的对话记录，供你参考上下文（不要重复已完成的工作）：\n\n")
	for i, e := range entries {
		fmt.Fprintf(&b, "### 对话 %d\n- **用户**: %s\n- **结果**: %s\n\n",
			i+1,
			clipRunes(e.UserContent, MaxRecentHistoryUserChars),
			clipRunes(e.Result, MaxRecentHistoryResultChars))
	}
	return b.String()
}

// ======================== 消息构建 ========================

// buildMessages 构建发送给 LLM 的消息列表
func buildMessages(messages []ChatMessage, attachments []ChatAttachment, systemPrompt string) []ChatMessage {
	out := []ChatMessage{{Role: "system", Content: systemPrompt}}

	for i, m := range messages {
		if i == len(messages)-1 && m.Role == "user" && len(attachments) > 0 {
			parts := []map[string]any{}
			if s, ok := m.Content.(string); ok && s != "" {
				parts = append(parts, map[string]any{"type": "text", "text": s})
			}
			for _, att := range attachments {
				if att.Type == "image" {
					parts = append(parts, map[string]any{
						"type": "image_url",
						"image_url": map[string]any{
							"url": "data:" + att.MimeType + ";base64," + att.Content,
						},
					})
				} else {
					parts = append(parts, map[string]any{
						"type": "text",
						"text": fmt.Sprintf("\n\n[附件: %s]\n```\n%s\n```", att.Name, att.Content),
					})
				}
			}
			out = append(out, ChatMessage{Role: m.Role, Content: parts})
			continue
		}
		out = append(out, m)
	}
	return out
}

// ======================== 智能体循环 ========================

// agentLoop 自主智能体循环：决策 → 行动 → 反思（由 LLM 自行决定何时停止）。
//
// 使用流式（stream）模式调用 LLM，通过 StreamStepAccumulator 实时解析 ```step 代码块。
// 当识别到完整的 step 块时，立即执行工具调用，无需等待 LLM 全部输出完毕。
// 非 step 的文本内容作为思考（think）事件实时推送。
func agentLoop(ctx context.Context, client *LLMClient, messages []ChatMessage, tools []ToolSpec,
	emit func(StreamEvent), sessionID string, assistantMessageID *int64, recentHistory string, messageID int64) []ChatMessage {

	working := append([]ChatMessage{}, messages...)
	round := 0
	archivedStepCount := 0 // 已归档的步骤消息条数（累计）
	archivedRoundTo := 0   // 已归档步骤的最大轮次

	// ── 预计算 toolsBlock（循环内压缩后注入） ──
	var toolsBlock string
	if len(tools) > 0 {
		stepTools := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			stepTools = append(stepTools, map[string]any{
				"name":        t.Function.Name,
				"description": t.Function.Description,
				"parameters":  t.Function.Parameters,
			})
		}
		toolsJSON, _ := json.Marshal(stepTools)
		toolsBlock = "\n\n## step_tools\n" + string(toolsJSON)
	}

	// 创建信箱。
	//
	// v2 关键修复：信箱必须是「任务粒度」而不是「会话粒度」。
	// v1 用 mboxID = sessionID，导致同一会话内多个任务共享同一个信箱：
	// 用户发给任务 B 的补充消息，可能被任务 A 的等待循环先取走，
	// 表现就是「发送多个任务后 messageId 匹配错误」。
	// 改成按 messageID 隔离后，每个任务的补充只会被它自己消费。
	mboxID := mailboxIDFor(messageID, sessionID)
	mboxID = RegisterTaskMailbox(mboxID, sessionID)
	defer ReleaseTaskMailbox(mboxID)

	persist := func(ev AgentEvent) {
		if sessionID == "" || assistantMessageID == nil {
			fmt.Printf("[Agent] ⚠ persist skipped: sessionID=%q, assistantMessageID=%v (event=%s)\n", sessionID, assistantMessageID, ev.Type)
			return
		}
		// tool_result 事件的 Result 字段携带的是「摘要」，原始全文在 ToolResult.Raw。
		// 落库策略：只要原始结果已存储（当前恒为 true），就把全文写进 result 列，
		// 保证 searchMemory 能检索到完整内容，而不是只剩摘要。
		// 其它事件类型的 Result 语义不变（就是工具原始输出）。
		resultField := ev.Result
		if ev.Type == "tool_result" && ev.ToolResult != nil {
			if ev.ToolResult.Stored && ev.ToolResult.Raw != "" {
				resultField = ev.ToolResult.Raw
			} else {
				resultField = ""
			}
		}
		// done 事件：把本次任务的 token 用量与折算费用以 JSON 存入 result 列，
		// 供历史回放（loadMessageLogs）还原「本次消耗」，刷新页面后仍可见。
		if ev.Type == "done" && ev.Usage != nil {
			if data, err := json.Marshal(ev.Usage); err == nil {
				resultField = string(data)
			}
		}
		params := dao.ExecutionLogParams{
			MessageID: *assistantMessageID,
			EventType: ev.Type, Round: ev.Round,
			Content: ev.Content, ToolName: ev.Tool, Result: resultField,
			Error: ev.Error, TotalRounds: ev.TotalRounds,
			Description: ev.Description,
		}
		if len(ev.Args) > 0 {
			if data, err := json.Marshal(ev.Args); err == nil {
				params.ToolArgs = string(data)
			}
		}
		// tool_result：把结构化识别结果平铺到 execution_logs 的 result_* 列。
		// 原始结果始终完整落库（stored 恒为 true），summary/keywords 仅用于快速检索。
		if ev.ToolResult != nil {
			stored := ev.ToolResult.Stored
			params.ResultStored = &stored
			params.ResultSummary = ev.ToolResult.Summary
			if len(ev.ToolResult.Keywords) > 0 {
				if data, err := json.Marshal(ev.ToolResult.Keywords); err == nil {
					params.ResultKeywords = string(data)
				}
			}
			if len(ev.ToolResult.Files) > 0 {
				if data, err := json.Marshal(ev.ToolResult.Files); err == nil {
					params.ResultFiles = string(data)
				}
			}
			if meta, err := json.Marshal(map[string]any{
				"status":    ev.ToolResult.Status,
				"operation": ev.ToolResult.Operation,
				"hasFiles":  ev.ToolResult.HasFiles,
				"fileTypes": ev.ToolResult.FileTypes,
				"rawSize":   ev.ToolResult.RawSize,
				"truncated": ev.ToolResult.Truncated,
				"analyzer":  ev.ToolResult.Analyzer,
			}); err == nil {
				params.ResultMeta = string(meta)
			}
		}
		if ev.Type == "action" {
			params.StartedAt = NowISO()
		}
		if ev.Type == "observation" || ev.Type == "error" || ev.Type == "tool_result" {
			params.CompletedAt = NowISO()
		}
		if id, err := dao.CreateExecutionLog(params); err != nil {
			fmt.Printf("[Agent] ✗ persist FAILED: event=%s, msgID=%d, err=%v\n", ev.Type, *assistantMessageID, err)
		} else if ev.Type == "done" || ev.Type == "final_text" {
			fmt.Printf("[Agent] ✓ persisted %s: logID=%d, msgID=%d, contentLen=%d\n", ev.Type, id, *assistantMessageID, len(ev.Content))
		}
	}

	emitAgent := func(ev AgentEvent) {
		if assistantMessageID != nil {
			ev.MessageId = *assistantMessageID
		}
		emit(StreamEvent{Type: "agent", Data: &ev})
		persist(ev)
	}
	// 累计整个 agentLoop 的 token 用量，供 done 事件携带（前端实时展示总消耗）。
	// 声明在 executeStep 闭包之前，闭包里才能访问到。
	var loopUsage Usage
	// 工具结果识别（AnalyzeToolResult）调用 LLM 的用量，同样计入本轮/本次消耗。
	var analyzeUsage Usage


	// executeStep 执行单个 step 并返回观测结果。
	// 这是一个纯函数，提取出来方便在流式回调中调用。
	executeStep := func(r int, step ParsedStep) (observation string, isFinish bool, finishOutput string) {
		funcName := step.Name
		funcArgs := step.Input
		if funcArgs == nil {
			funcArgs = map[string]any{}
		}

		fmt.Printf("[Agent] step: %s %v\n", funcName, funcArgs)
		actionDesc, _ := funcArgs["description"].(string)
		if actionDesc == "" {
			actionDesc = coreToolDescription(funcName, funcArgs)
		}
		emitAgent(AgentEvent{Type: "action", Round: r, Tool: funcName, Args: funcArgs, Description: actionDesc})

		// ── think：记录思考 ──
		if funcName == "think" {
			thought, _ := funcArgs["thought"].(string)
			fmt.Printf("[Agent] 💭 思考: %s\n", thought)
			emitAgent(AgentEvent{Type: "think", Round: r, Content: thought})
			return "[think] 思考已记录", false, ""
		}

		// ── finish_task：终止智能体循环 ──
		if funcName == "finish_task" {
			output, _ := funcArgs["output"].(string)
			fmt.Printf("[Agent] 🏁 任务结束: %s\n", output)
			finishResult := output
			if finishResult == "" {
				finishResult = "任务已完成"
			}
			// 最终回答由 final_text 事件一次性推送并落库。
			// observation 只保留摘要，避免动作卡片“结果”展开时再次渲染完整 markdown，
			// 造成用户看到最终回答被拆成多块。
			observation := fmt.Sprintf("最终回答已生成，共 %d 个字符。", len([]rune(finishResult)))
			emitAgent(AgentEvent{Type: "observation", Round: r, Tool: "finish_task", Result: observation})

			if strings.TrimSpace(output) != "" {
				emitAgent(AgentEvent{Type: "final_text", Round: r, Content: output})
				return fmt.Sprintf("[finish_task] %s", observation), true, output
			}
			return "[finish_task] 任务已结束，请输出最终回答。", true, ""
		}

		// ── wait_for：切片等待 + 检查点，尽量缩短单次阻塞时间 ──
		if funcName == "wait_for" {
			reason, _ := funcArgs["reason"].(string)
			if reason == "" {
				reason = "等待异步任务"
			}

			// timeout 单位：秒。默认 15 秒，单次最多 30 秒，最小 1 秒。
			// 刻意压小：等待由「一次长阻塞」改为「多次短等待 + 检查点」，
			// 便于及时感知消息、及时响应任务取消，也避免上下文长时间不刷新。
			totalSec := int(DefaultWaitTotal / time.Second)
			if v, ok := funcArgs["timeout"].(float64); ok && v > 0 {
				totalSec = int(v)
			}
			if minSec := int(MinWaitTotal / time.Second); minSec > 0 && totalSec < minSec {
				totalSec = minSec
			}
			if maxSec := int(MaxWaitTotal / time.Second); totalSec > maxSec {
				totalSec = maxSec
			}
			totalTimeout := time.Duration(totalSec) * time.Second

			fmt.Printf("[Agent] ⏰ 等待: %s (上限 %ds, 分片 %v, 信箱: %s)\n", reason, totalSec, DefaultWaitSlice, mboxID)

			// 检查点进度只推事件、不落库：前端会把同一 tool 的 observation
			// 覆盖进同一张 action 卡片，因此不会污染对话也不会膨胀执行日志。
			pushProgress := func(text string) {
				ev := AgentEvent{Type: "observation", Round: r, Tool: "wait_for", Result: text}
				if assistantMessageID != nil {
					ev.MessageId = *assistantMessageID
				}
				emit(StreamEvent{Type: "agent", Data: &ev})
			}

			pushProgress(fmt.Sprintf("检查点 #0：开始等待（%s），上限 %ds，每 %v 检查一次…", reason, totalSec, DefaultWaitSlice))

			msgs := WaitTaskSlices(ctx, mboxID, totalTimeout, DefaultWaitSlice, func(cp TaskWaitCheckpoint) {

				// 终态（收到消息/取消/超时）由下方统一汇报，这里只推进度。
				if len(cp.Messages) > 0 || cp.Cancelled || cp.TimedOut {
					return
				}
				pushProgress(fmt.Sprintf("检查点 #%d：已等待 %.0fs / %ds，暂无通知…", cp.Index, cp.ElapsedSec, totalSec))
			})

			var result string
			switch {
			case len(msgs) > 0:
				var b strings.Builder
				fmt.Fprintf(&b, "等待结束，收到 %d 条通知：\n\n", len(msgs))
				for _, m := range msgs {
					fmt.Fprintf(&b, "[%s] %s\n\n", m.Source, m.Content)
				}
				result = b.String()
			case ctx.Err() != nil:
				result = "任务已取消，wait_for 提前结束。"
			default:
				result = fmt.Sprintf("等待上限已到（%d秒），未收到任何异步通知。建议继续执行其他步骤，或稍后再调用一次 wait_for（单次最多 %d 秒）。", totalSec, totalSec)
			}
			emitAgent(AgentEvent{Type: "observation", Round: r, Tool: "wait_for", Result: result})
			return "[wait_for] " + result, false, ""
		}

		// ── 核心工具（executeTool / searchMemory）：直接执行 ──
		if !isCoreTool(funcName) {
			hint := fmt.Sprintf("工具 %q 不能直接调用。请通过 executeTool 调用：\n"+
				"1. 先 searchMemory(query: \"<你要做的事>\", scope: \"tools\") 查询工具名与参数；\n"+
				"2. 再 executeTool(mcp_tool_name: %q, mcp_inputs: { ...参数 })。", funcName, funcName)
			fmt.Printf("[Agent] ⚠ 非核心工具被直接调用: %s\n", funcName)
			emitAgent(AgentEvent{Type: "observation", Round: r, Tool: funcName, Result: hint})
			return fmt.Sprintf("[%s] %s", funcName, hint), false, ""
		}

		// 执行工具
		result, err := callTool(funcName, funcArgs, sessionID, assistantMessageID)

		// ── tool_result：对工具结果做结构化识别（关键词/状态/文件/操作类型/是否存储）──
		// 识别结果以独立 step 形式写入 execution_logs 并推送给前端；
		// 长文本/文件内容按存储阈值判定是否丢弃原始结果（stored=false 时只保留摘要）。
		//
		// 优先走 LLM 识别：由模型判断「这次工具调用到底做了什么、涉及哪些文件、结论是什么」，
		// 比正则规则更准确（尤其是 summary 与 keywords）。
		// LLM 不可用 / 超时 / 结果过短时自动降级到规则层（见 shouldUseLLMAnalyzer）。
		meta, anaUsage := AnalyzeToolResultWithUsage(ctx, client, funcName, funcArgs, result, err)
		accumulateUsage(&analyzeUsage, anaUsage)

		if err != nil {
			fmt.Printf("[Agent] ✗ 失败: %s: %v\n", funcName, err)
			emitAgent(AgentEvent{Type: "error", Round: r, Tool: funcName, Error: err.Error()})
			emitAgent(AgentEvent{Type: "tool_result", Round: r, Tool: funcName, Result: meta.Summary, ToolResult: meta})
			return fmt.Sprintf("[%s] 工具执行失败: %s", funcName, err.Error()), false, ""
		}
		if strings.TrimSpace(result) == "" {
			result = "工具无输出"
			var anaUsage2 *Usage
			meta, anaUsage2 = AnalyzeToolResultWithUsage(ctx, client, funcName, funcArgs, result, nil)
			accumulateUsage(&analyzeUsage, anaUsage2)
		}

		// 原始结果已完整落库且 stored 恒为 true，因此 observation 直接携带原文；
		// 仅在极端情况下（stored=false）才退化为结构化摘要。
		observationText := result
		if !meta.Stored {
			observationText = meta.ToContextText()
		}
		emitAgent(AgentEvent{Type: "observation", Round: r, Tool: funcName, Result: observationText})
		emitAgent(AgentEvent{Type: "tool_result", Round: r, Tool: funcName, Result: meta.Summary, ToolResult: meta})
		fmt.Printf("[Agent] ⚡ 行动结果: %s %s (stored=%v)\n", funcName, observationText, meta.Stored)
		return fmt.Sprintf("[%s] %s", funcName, observationText), false, ""
	}




	for {
		// 显式停止：停止按钮触发 taskCancel 后，在下一轮开始前退出循环。
		select {
		case <-ctx.Done():
			fmt.Printf("[Agent] 收到停止指令，退出循环（第 %d 轮）\n", round)
			emitAgent(AgentEvent{Type: "observation", Round: round, Tool: "stop", Result: "用户已停止执行。"})
			emitAgent(AgentEvent{Type: "done", Round: round, TotalRounds: round, Usage: &loopUsage})
			return working
		default:
		}

		round++

		// ── 动态注入：读取信箱中的待处理消息 ──
		if injected := DrainTaskMailbox(mboxID); len(injected) > 0 {

			for _, msg := range injected {
				working = append(working, ChatMessage{
					Role:    "user",
					Content: TruncateToolResult(fmt.Sprintf("[系统通知 - %s]\n%s", msg.Source, msg.Content)),
				})
				emitAgent(AgentEvent{
					Type: "observation", Round: round,
					Tool: "mailbox:" + msg.Source, Result: msg.Content,
				})
			}
		}

		fmt.Printf("[Agent] ─── 第 %d 轮 (信箱: %s, 待处理: %d) ───\n", round, mboxID, TaskMailboxPendingCount(mboxID))

		// ── 请求发出前压缩上下文 ──
		var comp CompressResult
		working, comp = EnsureContextWithinLimit(working, tools, archivedStepCount, archivedRoundTo)
		if comp.ArchivedCount > 0 {
			archivedStepCount += comp.ArchivedCount
			archivedRoundTo += comp.ArchivedRound
			emitAgent(AgentEvent{
				Type: "observation", Round: round, Tool: "context_archive",
				Result: fmt.Sprintf("上下文超限（估算 %d tokens），已将 %d 条早期步骤归档到数据库（累计 %d 条）。如需查询请调用 searchMemory(scope: chat)。",
					comp.OriginalTokens, comp.ArchivedCount, archivedStepCount),
			})
		}
		if comp.TruncatedMsgs > 0 {
			emitAgent(AgentEvent{
				Type: "observation", Round: round, Tool: "context_truncate",
				Result: fmt.Sprintf("上下文超限，已截断 %d 条超长消息（完整内容已存数据库，可用 searchMemory(scope: chat) 检索）。",
					comp.TruncatedMsgs),
			})
		}

		// ── 压缩后始终注入最新的 system prompt + recentHistory + tools 作为第一条消息 ──
		if toolsBlock != "" {
			prompt := buildSystemPrompt()
			working[0] = ChatMessage{Role: "system", Content: prompt + recentHistory + toolsBlock}
		}

		// ── 流式调用 LLM，实时解析 step 块并即时执行 ──
		var (
			mu           sync.Mutex
			observations []string

			fullContent  strings.Builder
			streamUsage  *Usage
			finishCalled bool
		)

		streamOpts := StreamOptions{
			Temperature: 1.0,
			MaxTokens:   16384,
			ToolChoice:  "none",
		}

		// 创建流式 step 累积解析器
		accum := NewStreamStepAccumulatorWithParseError(
			// onStep: 检测到完整 step 块时立即执行
			func(step ParsedStep) {
				mu.Lock()
				defer mu.Unlock()
				if finishCalled {
					return
				}
				obs, isFinish, _ := executeStep(round, step)
				observations = append(observations, obs)
				if isFinish {
					finishCalled = true
				}
			},
			// onText: 非 step 文本作为思考推送。
			// 如果本轮已经执行 finish_task，则不再推送聚合文本：
			// finish_task.output 会作为 final_text 一次性返回，前面再发 think 会让最终回答看起来被切开。
			func(text string) {
				mu.Lock()
				finished := finishCalled
				mu.Unlock()
				if finished {
					return
				}
				emitAgent(AgentEvent{Type: "think", Round: round, Content: text})
			},
			// onParseError: step JSON 解析失败时收集错误，并作为下一轮输入回填给 LLM，避免主循环卡住。
			func(errMsg string) {
				mu.Lock()
				defer mu.Unlock()
				if finishCalled {
					return
				}
				observations = append(observations, fmt.Sprintf(
					"[step_parse_error] %s\n请根据该错误信息修正 step JSON 格式并继续输出合法 step；如果任务尚未完成，不要调用 finish_task。",
					errMsg,
				))
			},
		)

		// 发起流式请求
		streamErr := WithRetry(fmt.Sprintf("Agent-R%d", round), func() error {
			return client.ChatStreamWithOptions(ctx, working, streamOpts, func(chunk StreamChunk) error {
				// 停止按钮触发 cancel 后立即中断流式读取，避免继续等待 LLM 输出。
				if ctx.Err() != nil {
					return ctx.Err()
				}

				if chunk.Usage != nil {
					// 上游可能分多块返回 usage，累加而非覆盖，避免丢失。
					if streamUsage == nil {
						streamUsage = &Usage{}
					}
					streamUsage.PromptTokens += chunk.Usage.PromptTokens
					streamUsage.CompletionTokens += chunk.Usage.CompletionTokens
					streamUsage.TotalTokens += chunk.Usage.TotalTokens
				}
				if chunk.Done {
					accum.Flush()
					full := fullContent.String()
					if strings.TrimSpace(full) != "" {
						mu.Lock()
						hasSteps := len(observations) > 0
						mu.Unlock()
						if !hasSteps {
							thoughtJSON, _ := json.Marshal(full)
							thinkBlock := fmt.Sprintf("```step\n{\"name\":\"think\",\"input\":{\"thought\":%s}}\n```", thoughtJSON)
							working = append(working, ChatMessage{Role: "assistant", Content: thinkBlock})
						} else {
							working = append(working, ChatMessage{Role: "assistant", Content: full})
						}
					} else {
						thoughtJSON, _ := json.Marshal("未收到LLM响应，content是空的，请重新生成")
						thinkBlock := fmt.Sprintf("```step\n{\"name\":\"think\",\"input\":{\"thought\":%s}}\n```", thoughtJSON)
						working = append(working, ChatMessage{Role: "assistant", Content: thinkBlock})
					}
					// 不再向 streamDone 写入；ChatStreamWithOptions 返回即代表流结束。
					return nil
				}
				if chunk.Content != "" {
					fullContent.WriteString(chunk.Content)
					accum.Feed(chunk.Content)
				}
				return nil
			})
		})

		// ChatStreamWithOptions 是同步调用，返回即代表本轮流已结束（正常结束或异常/取消结束）。
		// 之前这里单独等待 streamDone；当停止请求取消 HTTP 流时，不会再收到 [DONE]，
		// 导致主 goroutine 永久卡在 <-streamDone，这是流式改造后停止任务失效的根因。

		// 记录 token 用量：本轮对话流过结束后，把本轮 usage 与工具结果识别 usage 一并记入账本。
		// 识别调用（AnalyzeToolResultWithUsage）每轮可能触发多次，此前完全漏账。
		roundUsage := Usage{}
		if streamUsage != nil {
			roundUsage.PromptTokens += streamUsage.PromptTokens
			roundUsage.CompletionTokens += streamUsage.CompletionTokens
			roundUsage.TotalTokens += streamUsage.TotalTokens
		}
		// 快照并清空本轮识别用量，避免重复计入下一轮
		if analyzeUsage.TotalTokens > 0 || analyzeUsage.PromptTokens > 0 || analyzeUsage.CompletionTokens > 0 {
			roundUsage.PromptTokens += analyzeUsage.PromptTokens
			roundUsage.CompletionTokens += analyzeUsage.CompletionTokens
			roundUsage.TotalTokens += analyzeUsage.TotalTokens
			analyzeUsage = Usage{}
		}
		if roundUsage.TotalTokens > 0 {
			loopUsage.PromptTokens += roundUsage.PromptTokens
			loopUsage.CompletionTokens += roundUsage.CompletionTokens
			loopUsage.TotalTokens += roundUsage.TotalTokens
			if messageID > 0 {
				// 记账同时拿到本轮费用，累加进下发给前端的 loopUsage.Cost
				loopUsage.Cost += GetTaskManager().addTokenUsage(messageID, "agent", &roundUsage)
			}
		}

		// 用户点击停止时，http.Request 的 context 会被取消，ChatStreamWithOptions 返回 context.Canceled。
		// 取消错误不能再喂给 LLM 进入下一轮，也不能重试，必须立即退出 agentLoop。
		if errors.Is(streamErr, context.Canceled) || ctx.Err() != nil {
			fmt.Printf("[Agent] 收到停止指令，退出流式循环（第 %d 轮）\n", round)
			emitAgent(AgentEvent{Type: "observation", Round: round, Tool: "stop", Result: "用户已停止执行。"})
			emitAgent(AgentEvent{Type: "done", Round: round, TotalRounds: round, Usage: &loopUsage})
			return working
		}

		if streamErr != nil {
			fmt.Printf("[Agent] ✗ 第 %d 轮 LLM 流式调用失败: %v\n", round, streamErr)
			emitAgent(AgentEvent{Type: "error", Round: round, Tool: "llm_api",
				Error: "LLM 流式调用失败: " + streamErr.Error()})
			working = append(working, ChatMessage{
				Role:    "user",
				Content: fmt.Sprintf("【系统提示】上一轮 LLM 调用失败（%s）。请继续执行任务：若尚未完成，输出 step 块继续；只有任务真正完成时才调用 finish_task。", streamErr.Error()),
			})
			continue
		}

		// ── 二次保险：用真实 usage 校正 ──
		if streamUsage != nil && streamUsage.TotalTokens >= contextTriggerTokens() {
			fmt.Printf("[Agent] ⚠ 实际用量 %d tokens 超阈值，追加压缩\n", streamUsage.TotalTokens)
			var comp2 CompressResult
			working, comp2 = EnsureContextWithinLimit(working, tools, archivedStepCount, archivedRoundTo)
			if comp2.ArchivedCount > 0 {
				archivedStepCount += comp2.ArchivedCount
				archivedRoundTo += comp2.ArchivedRound
				emitAgent(AgentEvent{
					Type: "observation", Round: round, Tool: "context_archive",
					Result: fmt.Sprintf("实际用量 %d tokens 超限，已追加归档 %d 条早期步骤（累计 %d 条）。",
						streamUsage.TotalTokens, comp2.ArchivedCount, archivedStepCount),
				})
			}
		}

		// 如果调用了 finish_task，退出主循环
		if finishCalled {
			fmt.Printf("[Agent] 🏁 finish_task 已调用，准备退出循环\n")
			break
		}

		// ── 反思：把本轮所有步骤的执行结果合并成一条 user 消息回填给 LLM ──
		if len(observations) > 0 {
			working = append(working, ChatMessage{
				Role:    "user",
				Content: TruncateToolResult("【工具执行结果】\n\n" + strings.Join(observations, "\n\n")),
			})
		}
	}

	emitAgent(AgentEvent{Type: "done", Round: round, TotalRounds: round, Usage: &loopUsage})
	return working
}

// isCoreTool 判断是否为可直接调用的核心工具
func isCoreTool(name string) bool {
	switch name {
	case "executeTool", "searchMemory":
		return true
	}
	return false
}

// coreToolDescription 为核心工具生成人类可读的步骤描述。
func coreToolDescription(name string, args map[string]any) string {
	str := func(k string) string {
		v, _ := args[k].(string)
		return strings.TrimSpace(v)
	}
	switch name {
	case "searchMemory":
		q := str("query")
		scope := str("scope")
		if q == "" {
			q = "（未指定关键词）"
		}
		if scope != "" && scope != "all" {
			return fmt.Sprintf("检索记忆：%s（范围 %s）", q, scope)
		}
		return "检索记忆：" + q
	case "wait_for":
		r := str("reason")
		if r == "" {
			r = "等待异步结果"
		}
		return "等待：" + r
	case "finish_task":
		return "结束任务"
	}
	return ""
}

// callTool 调用工具（由 tools 包注入，避免循环依赖）
var callTool func(name string, args map[string]any, sessionID string, messageID *int64) (string, error)

// SetToolCaller 注入工具调用实现
func SetToolCaller(fn func(name string, args map[string]any, sessionID string, messageID *int64) (string, error)) {
	callTool = fn
}

// ======================== 流式对话 ========================

// ChatStreamResult 流式对话结果
type ChatStreamResult struct {
	Events           <-chan StreamEvent
	MessageID        int64     `json:"messageId"`
	State            TaskState `json:"state"`
	DependsOnMessage int64     `json:"dependsOnMessage,omitempty"`
	Evaluation       string    `json:"evaluation,omitempty"`
	EvalNote         string    `json:"evalNote,omitempty"`
	Project          string    `json:"project,omitempty"` // 该输入所属项目/归属
	Remark           string    `json:"remark,omitempty"`  // 用户输入备注
}

// ChatStream 流式对话，返回事件通道
func ChatStream(ctx context.Context, params ChatParams) (*ChatStreamResult, error) {
	cfg := GetAIConfig()
	if params.APIKey != "" {
		cfg.APIKey = params.APIKey
	}
	if params.APIURL != "" {
		cfg.APIURL = params.APIURL
	}
	if params.Model != "" {
		cfg.Model = params.Model
	}
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("未配置 API Key，请在设置中配置 AI 提供商")
	}

	tm := GetTaskManager()
	messageID := params.MessageID

	if messageID == 0 {
		fmt.Printf("[ChatStream] messageID 为 0，作为普通对话处理\n")
	}

	client := NewLLMClient(cfg)

	var toolSpecs []ToolSpec
	if params.UseMCP {
		toolSpecs = toolSpecsProvider()
	}

	systemPrompt := buildSystemPrompt()
	recentHistory := buildRecentHistory(params.SessionID, MaxRecentHistoryEntries)
	if recentHistory != "" {
		systemPrompt += recentHistory
		fmt.Printf("[Chat Stream] ✓ 已注入最近 %d 次对话历史到系统提示词\n", strings.Count(recentHistory, "### 对话"))
	}

	evalNote := ""
	if messageID > 0 {
		if t := tm.GetTask(messageID); t != nil {
			evalNote = t.EvalNote
		}
	}
	if evalNote != "" {
		systemPrompt += "\n\n## 任务评估备注\n以下是任务评估阶段检索到的当前环境状态，请参考这些信息来规划执行（避免重复探索已知内容）：\n" + evalNote
		fmt.Printf("[Chat Stream] ✓ 已注入评估备注到系统提示词 (%d 字符)\n", len([]rune(evalNote)))
	}

	if messageID > 0 && params.SessionID != "" {
		prevStepInfo := dao.GetPreviousStepInfo(messageID, 3)
		if prevStepInfo != "" {
			systemPrompt += prevStepInfo
			fmt.Printf("[Chat Stream] ✓ 已注入之前的执行步骤到系统提示词（服务重启恢复）\n")
		}
	}

	builtMessages := buildMessages(params.Messages, params.Attachments, systemPrompt)

	var assistantMessageID *int64
	if params.SessionID != "" {
		dao.EnsureSession(params.SessionID)
		emptyContent := ""
		var id int64
		var err error
		// 恢复执行：若该用户消息下已存在「未完成」的助手消息（宕机前中断、无 done/final_text/stopped），
		// 复用它继续追加步骤，而不是新建一条。否则同一条用户输入会散落多条助手消息，
		// 前端只绑定最新一条，导致「恢复后的步骤看不到宕机前的步骤」。
		if messageID > 0 {
			if reuseID := dao.GetIncompleteAssistantMessage(messageID); reuseID > 0 {
				id = reuseID
				fmt.Printf("[Chat Stream] ↻ 复用未完成的助手消息: %d (parent=%d) — 恢复执行，继续追加步骤\n", id, messageID)
			}
		}
		if id == 0 {
			if messageID > 0 {
				id, err = dao.CreateMessageWithParent(params.SessionID, "assistant", &emptyContent, messageID)
				if err != nil {
					// 兜底：外键约束（parent 消息不存在）等导致带父消息创建失败时，降级为无父消息创建，
					// 避免 assistantMessageID 为 nil 导致后续所有步骤静默丢失。
					fmt.Printf("[Chat Stream] ⚠ 带父消息创建助手消息失败（parent=%d）: %v，降级为无父消息创建\n", messageID, err)
					id, err = dao.CreateMessage(params.SessionID, "assistant", &emptyContent)
				}
			} else {
				id, err = dao.CreateMessage(params.SessionID, "assistant", &emptyContent)
			}
		}
		if err == nil {
			assistantMessageID = &id
			fmt.Printf("[Chat Stream] ✓ 助手消息就绪: %d (parent=%d)\n", id, messageID)
			// 依赖 ID 用用户消息 ID；执行日志用助手消息 ID。这里记下映射，供后续同项目评估使用。
			if messageID > 0 {
				GetTaskManager().SetTaskAssistantMessageID(messageID, id)
			}
		} else {
			// 连无父消息都无法创建：属于严重错误，必须让调用方感知（任务会被标记为 failed 并可重试），
			// 而不是继续执行导致步骤全部丢失、任务完成后前端一片空白。
			fmt.Printf("[Chat Stream] ✗ 创建助手消息失败: sessionID=%s, err=%v\n", params.SessionID, err)
			return nil, fmt.Errorf("创建助手消息失败（步骤将无法落库）: %w", err)
		}
	}

	streamedText := ""
	// updateContent 节流：流式回答按 token chunk 到达时（模型很快时一秒上百次），
	// 若每个 chunk 都同步 UPDATE 整段 content，SQLite 写锁会被打满（busy_timeout 10s），
	// 全站写请求排队，表现为「后端卡死」。这里改为「最少间隔 200ms 落盘一次」，
	// 并在流结束时强制 FlushContent 落最终结果，断线重连/刷新仍能看到最新内容。
	var contentMu sync.Mutex
	var contentLastWrite time.Time
	updateContent := func(content string) {
		if assistantMessageID == nil {
			return
		}
		contentMu.Lock()
		if !contentLastWrite.IsZero() && time.Since(contentLastWrite) < 200*time.Millisecond {
			contentMu.Unlock()
			return
		}
		contentLastWrite = time.Now()
		contentMu.Unlock()
		if err := dao.UpdateMessageContent(*assistantMessageID, content); err != nil {
			fmt.Printf("[Chat Stream] ✗ updateContent failed: msgID=%d, err=%v\n", *assistantMessageID, err)
		}
	}
	// flushContent 强制立即落盘（流结束/停止时调用，保证最终内容完整写入）
	flushContent := func(content string) {
		if assistantMessageID == nil {
			return
		}
		contentMu.Lock()
		contentLastWrite = time.Now()
		contentMu.Unlock()
		if err := dao.UpdateMessageContent(*assistantMessageID, content); err != nil {
			fmt.Printf("[Chat Stream] ✗ flushContent failed: msgID=%d, err=%v\n", *assistantMessageID, err)
		}
	}

	taskCtx, taskCancel := context.WithCancel(context.WithoutCancel(ctx))

	out := make(chan StreamEvent, 64)

	var liveMsgID int64
	if assistantMessageID != nil {
		liveMsgID = *assistantMessageID
	}
	RegisterLiveTask(params.SessionID, liveMsgID, taskCancel)
	if messageID > 0 {
		RegisterLiveTaskByID(fmt.Sprintf("%d", messageID), liveMsgID, taskCancel)
		tm.StartTask(messageID, taskCancel)
	}

	go func() {
		defer close(out)
		defer func() {
			FinishLiveTask(params.SessionID)
			if messageID > 0 {
				FinishLiveTaskByID(fmt.Sprintf("%d", messageID))
			}
			taskCancel()
			if messageID > 0 {
				tm.CompleteTask(messageID, 0)
			}
			if params.SessionID != "" {
				sid := params.SessionID
				time.AfterFunc(10*time.Minute, func() { RemoveLiveTask(sid) })
			}
			if messageID > 0 {
				mid := fmt.Sprintf("%d", messageID)
				time.AfterFunc(10*time.Minute, func() { RemoveLiveTaskByID(mid) })
			}
		}()

		emit := func(ev StreamEvent) {
			PushLiveEvent(params.SessionID, ev)
			if messageID > 0 {
				PushLiveEventByID(fmt.Sprintf("%d", messageID), ev)
			}
			select {
			case out <- ev:
			case <-taskCtx.Done():
			}
		}

		hasAgent := len(toolSpecs) > 0
		finalMessages := builtMessages
		hasTextOutput := false

		if hasAgent {
			finalMessages = agentLoop(taskCtx, client, builtMessages, toolSpecs, func(ev StreamEvent) {
				if ev.Type == "agent" && ev.Data != nil && ev.Data.Type == "final_text" {
					hasTextOutput = true
					streamedText += ev.Data.Content
					updateContent(streamedText)
					fmt.Printf("[Chat Stream] ✓ final_text received: msgID=%v, contentLen=%d\n", assistantMessageID, len(ev.Data.Content))
				}
				emit(ev)
			}, params.SessionID, assistantMessageID, recentHistory, messageID)
		}

		// 智能体循环被停止后，不能再进入最终回答生成阶段，否则停止按钮只会中断 agent，
		// 随后又启动一次新的非 agent 流式请求，表现为“停不下来”。
		if taskCtx.Err() != nil {
			fmt.Printf("[Chat Stream] 任务已停止，跳过最终回答生成\n")
			emit(StreamEvent{Type: "done", Reason: "stopped"})
			return
		}

		if hasTextOutput {
			flushContent(streamedText)
			emit(StreamEvent{Type: "done", Reason: "stop"})
			return
		}

		var comp CompressResult
		finalMessages, comp = EnsureContextWithinLimit(finalMessages, nil, 0, 0)
		if comp.Compressed {
			fmt.Printf("[Chat Stream] 阶段二上下文压缩：%d → %d tokens\n", comp.OriginalTokens, comp.FinalTokens)
			emit(StreamEvent{Type: "agent", Data: &AgentEvent{
				Type: "observation", Tool: "context_archive",
				Result: fmt.Sprintf("生成最终回答前压缩上下文：%d → %d tokens（归档 %d 条步骤）。",
					comp.OriginalTokens, comp.FinalTokens, comp.ArchivedCount),
			}})
		}

		var usage *Usage
		// text 事件合并：模型跑得快时 chunk 一秒上百个，逐个 emit 会让 SSE 写 + 
		// PushLiveEvent 广播 + 前端渲染都跟着洪峰跑。这里累积到 100 字符或
		// 距上次发射超过 60ms 才推送一次，用户观感几乎无差别，量级降 10~50 倍。
		pendingText := ""
		lastTextEmit := time.Time{}
		flushText := func() {
			if pendingText == "" {
				return
			}
			emit(StreamEvent{Type: "text", Content: pendingText})
			pendingText = ""
			lastTextEmit = time.Now()
		}
		err := WithRetry("Stream", func() error {
			return client.ChatStream(taskCtx, finalMessages, func(chunk StreamChunk) error {
				if chunk.Usage != nil {
					usage = chunk.Usage
				}
				if chunk.Content != "" {
					streamedText += chunk.Content
					updateContent(streamedText) // 内部已节流到 200ms
					pendingText += chunk.Content
					if len(pendingText) >= 100 || time.Since(lastTextEmit) >= 60*time.Millisecond {
						flushText()
					}
				}
				return nil
			})
		})
		// 无论成功还是失败，把剩余合并中的文本先推送出去，避免结尾丢字。
		flushText()
		if err != nil {
			fmt.Printf("[Chat Stream] ✗ 流式失败: %v\n", err)
			emit(StreamEvent{Type: "error", Message: err.Error()})
			return
		}
		if usage != nil && messageID > 0 {
			// 记账同时拿到本次费用，填进下发前端的 usage.cost
			usage.Cost = tm.addTokenUsage(messageID, "agent", usage)
		}
		flushContent(streamedText) // 强制落盘最终回答，即使距上次写 < 200ms
		emit(StreamEvent{Type: "done", Reason: "stop", Usage: usage})
	}()

	result := &ChatStreamResult{
		Events:    out,
		MessageID: messageID,
		State:     TaskStateRunning,
	}
	return result, nil
}

// toolSpecsProvider 由 tools 包注入，避免循环依赖
var toolSpecsProvider func() []ToolSpec

// SetToolSpecsProvider 注入工具定义提供者
func SetToolSpecsProvider(fn func() []ToolSpec) {
	toolSpecsProvider = fn
}

// ReadAttachment 读取上传文件为附件
func ReadAttachment(filePath, originalName string) (*ChatAttachment, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(originalName))

	imageExts := map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true}
	if imageExts[ext] {
		mime := "image/" + strings.TrimPrefix(ext, ".")
		if ext == ".jpg" {
			mime = "image/jpeg"
		}
		return &ChatAttachment{
			Name: originalName, Type: "image", MimeType: mime,
			Content: base64Encode(data), Size: int64(len(data)),
		}, nil
	}

	if len(data) > 1024*1024 {
		data = data[:1024*1024]
	}
	return &ChatAttachment{
		Name: originalName, Type: "file", MimeType: "text/plain",
		Content: string(data), Size: int64(len(data)),
	}, nil
}