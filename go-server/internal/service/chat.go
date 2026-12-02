package service

import (
	"context"
	_ "embed"
	"encoding/json"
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

// buildSystemPrompt 构建系统提示词，每次调用都会重新获取工作区目录并注入。
func buildSystemPrompt() string {
	prompt := loadAgentPrompt()
	// 动态注入工作区目录：每次重新从配置读取，确保提示词中的路径始终是最新的。
	ws := config.DefaultWorkspace
	if ws == "" {
		// DefaultWorkspace 为空时（用户未设置），重新读取引导配置文件以防运行时更新。
		ws = config.LoadBootstrap().DefaultWorkspace
	}
	if ws != "" {
		prompt += fmt.Sprintf("\n\n## 当前工作区目录\n当前工作区根目录为：`%s`\n文件操作工具（read_file、write_file、list_directory、delete_file、edit_file_lines、delete_file_lines）的路径参数若为相对路径，均相对于此目录。\n如需切换项目，请在工作区面板中修改工作区路径。", ws)
	}
	return prompt
}

// buildRecentHistory 构建最近对话历史上下文（注入系统提示词）
// 注意：不截断用户输入和结果内容，完整保留历史对话上下文，
// 确保智能体能正确识别用户的完整意图（特别是首次输入识别）。
// 上下文长度控制由 EnsureContextWithinLimit 统一处理。
func buildRecentHistory(sessionID string, limit int) string {
	entries := dao.GetRecentHistory(sessionID, limit)
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## 最近对话历史\n")
	b.WriteString("以下是本会话中之前的对话记录，供你参考上下文（不要重复已完成的工作）：\n\n")
	for i, e := range entries {
		fmt.Fprintf(&b, "### 对话 %d\n- **用户**: %s\n- **结果**: %s\n\n", i+1, e.UserContent, e.Result)
	}
	return b.String()
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}

// ======================== 消息构建 ========================

// buildMessages 构建发送给 LLM 的消息列表
func buildMessages(messages []ChatMessage, attachments []ChatAttachment, systemPrompt string) []ChatMessage {
	out := []ChatMessage{{Role: "system", Content: systemPrompt}}

	for i, m := range messages {
		// 最后一条用户消息附加附件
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
// 不使用大模型内置的 tool_calls / function calling。
// LLM 只返回 markdown 格式的 content，工具调用写在 ```step 代码块中，
// 由 parseStepsFromMarkdown 拦截解析后逐个执行，执行结果回填给 LLM 进入下一轮。
// 事件通过 emit 回调实时推送。
func agentLoop(ctx context.Context, client *LLMClient, messages []ChatMessage, tools []ToolSpec,
	emit func(StreamEvent), sessionID string, assistantMessageID *int64, recentHistory string, messageID int64) []ChatMessage {

	working := append([]ChatMessage{}, messages...)
	round := 0
	shouldFinish := false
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

	// 创建信箱
	mboxID := sessionID
	if mboxID == "" {
		mboxID = fmt.Sprintf("agent_%d", time.Now().UnixMilli())
	}
	CreateMailbox(mboxID)
	defer DestroyMailbox(mboxID)

	persist := func(ev AgentEvent) {
		if sessionID == "" || assistantMessageID == nil {
			fmt.Printf("[Agent] ⚠ persist skipped: sessionID=%q, assistantMessageID=%v (event=%s)\n", sessionID, assistantMessageID, ev.Type)
			return
		}
		params := dao.ExecutionLogParams{
			SessionID: sessionID, MessageID: *assistantMessageID,
			EventType: ev.Type, Round: ev.Round,
			Content: ev.Content, ToolName: ev.Tool, Result: ev.Result,
			Error: ev.Error, TotalRounds: ev.TotalRounds,
			Description: ev.Description,
		}
		if len(ev.Args) > 0 {
			if data, err := json.Marshal(ev.Args); err == nil {
				params.ToolArgs = string(data)
			}
		}
		if ev.Type == "action" {
			params.StartedAt = NowISO()
		}
		if ev.Type == "observation" || ev.Type == "error" {
			params.CompletedAt = NowISO()
		}
		if id, err := dao.CreateExecutionLog(params); err != nil {
			fmt.Printf("[Agent] ✗ persist FAILED: event=%s, msgID=%d, err=%v\n", ev.Type, *assistantMessageID, err)
		} else if ev.Type == "done" || ev.Type == "final_text" {
			fmt.Printf("[Agent] ✓ persisted %s: logID=%d, msgID=%d, contentLen=%d\n", ev.Type, id, *assistantMessageID, len(ev.Content))
		}
	}

	emitAgent := func(ev AgentEvent) {
		emit(StreamEvent{Type: "agent", Data: &ev})
		persist(ev)
	}

	for {
		// 显式停止：停止按钮触发 taskCancel 后，在下一轮开始前退出循环。
		// 与 Node 版一致，先推一条 observation(stop) 让用户看到「已停止」，再结束任务。
		select {
		case <-ctx.Done():
			fmt.Printf("[Agent] 收到停止指令，退出循环（第 %d 轮）\n", round)
			emitAgent(AgentEvent{Type: "observation", Round: round, Tool: "stop", Result: "用户已停止执行。"})
			emitAgent(AgentEvent{Type: "done", Round: round, TotalRounds: round})
			return working
		default:
		}

		round++

		// ── 动态注入：读取信箱中的待处理消息 ──
		if injected := ReadMailbox(mboxID); len(injected) > 0 {
			for _, msg := range injected {
				// 信箱消息同样做长度截断，防止异步任务返回的巨量内容撑爆上下文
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

		fmt.Printf("[Agent] ─── 第 %d 轮 (信箱: %s, 待处理: %d) ───\n", round, mboxID, PendingCount(mboxID))

		// ── 【关键】请求发出前压缩上下文 ──
		// 原实现只在 LLM 返回后检查 usage，超限的那次请求已经 400 失败了。
		// 这里在发送前按估算值压缩，确保请求本身不会超限。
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

		// ── 调用 LLM：只返回 markdown content ──
		var resp *ChatResponse
		err := WithRetry(fmt.Sprintf("Agent-R%d", round), func() error {
			var e error
			resp, e = client.Chat(ctx, working)
			return e
		})
		// 统一 Token 追踪：通过 TaskManager 记录 agent 维度的 token 用量
		if resp != nil && resp.Usage != nil && messageID > 0 {
			GetTaskManager().addTokenUsage(messageID, "agent", resp.Usage)
		}
		if err != nil {
			// 【不结束循环】LLM 调用异常时回填错误提示并 continue，而不是 return 结束。
			// 循环只能由 finish_task 终止。
			fmt.Printf("[Agent] ✗ 第 %d 轮 LLM 调用失败: %v\n", round, err)
			emitAgent(AgentEvent{Type: "error", Round: round, Tool: "llm_api",
				Error: "LLM 调用失败: " + err.Error()})
			working = append(working, ChatMessage{
				Role:    "user",
				Content: fmt.Sprintf("【系统提示】上一轮 LLM 调用失败（%s）。请继续执行任务：若尚未完成，输出 step 块继续；只有任务真正完成时才调用 finish_task。", err.Error()),
			})
			continue
		}

		// ── 二次保险：用真实 usage 校正（估算可能偏低，或网关返回了实际值）──
		if resp.Usage != nil && resp.Usage.TotalTokens >= contextTriggerTokens() {
			fmt.Printf("[Agent] ⚠ 实际用量 %d tokens 超阈值，追加压缩\n", resp.Usage.TotalTokens)
			var comp2 CompressResult
			working, comp2 = EnsureContextWithinLimit(working, tools, archivedStepCount, archivedRoundTo)
			if comp2.ArchivedCount > 0 {
				archivedStepCount += comp2.ArchivedCount
				archivedRoundTo += comp2.ArchivedRound
				emitAgent(AgentEvent{
					Type: "observation", Round: round, Tool: "context_archive",
					Result: fmt.Sprintf("实际用量 %d tokens 超限，已追加归档 %d 条早期步骤（累计 %d 条）。",
						resp.Usage.TotalTokens, comp2.ArchivedCount, archivedStepCount),
				})
			}
		}
		content := resp.Content

		if strings.TrimSpace(content) == "" {
			// 【不结束循环】LLM 返回空内容时不插入催促提示，直接进入下一轮重新请求。
			// 循环只能由 finish_task 终止。
			fmt.Printf("[Agent] 第 %d 轮 LLM 返回空内容，直接重新请求\n", round)
			thoughtJSON, _ := json.Marshal("未收到LLM响应，content是空的，请重新生成")
			thinkBlock := fmt.Sprintf("```step\n{\"name\":\"think\",\"input\":{\"thought\":%s}}\n```", thoughtJSON)
			working = append(working, ChatMessage{Role: "assistant", Content: thinkBlock})
			continue
		}
		fmt.Printf("[Agent] R%d content: %s\n", round, truncateRunes(content, 200))
		// 解析 markdown 块：丢弃含特殊 token 的块，抽取 step 代码块为工具调用
		steps, parseErrors := parseStepsFromMarkdown(content)
		fmt.Printf("[Agent] 第 %d 轮解析到 %d 个 step 块, %d 个解析错误\n", round, len(steps), len(parseErrors))

		// 加入 AI 回复到历史
		if len(steps) == 0 && strings.TrimSpace(content) != "" {
			// 没有工具调用时，包裹为 think step 格式写入历史 + 推送事件
			thoughtJSON, _ := json.Marshal(content)
			thinkBlock := fmt.Sprintf("```step\n{\"name\":\"think\",\"input\":{\"thought\":%s}}\n```", thoughtJSON)
			working = append(working, ChatMessage{Role: "assistant", Content: thinkBlock})
			emitAgent(AgentEvent{Type: "think", Round: round, Content: content})
		} else {
			working = append(working, ChatMessage{Role: "assistant", Content: content})
		}

		// ── 行动：循环遍历执行每个 step 块 ──
		observations := []string{} // 本轮所有步骤的执行结果（合并回填给 LLM）

		// 将解析错误作为 observation 反馈给 LLM，让它自我纠正 JSON 语法
		for _, pe := range parseErrors {
			feedback := fmt.Sprintf("[parse_error] 你的 ```step 代码块 JSON 解析失败，请修正语法后重新输出。\n错误: %s\n\n常见原因: 字符串内未转义的换行符、使用反引号而非双引号、尾随逗号、注释。", pe)
			observations = append(observations, feedback)
		}

		for _, step := range steps {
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
			emitAgent(AgentEvent{Type: "action", Round: round, Tool: funcName, Args: funcArgs, Description: actionDesc})

			// ── think：记录思考 ──
			if funcName == "think" {
				thought, _ := funcArgs["thought"].(string)
				fmt.Printf("[Agent] 💭 思考: %s\n", truncateRunes(thought, 200))
				emitAgent(AgentEvent{Type: "think", Round: round, Content: thought})
				observations = append(observations, "[think] 思考已记录")
				continue
			}

			// ── finish_task：终止智能体循环 ──
			if funcName == "finish_task" {
				output, _ := funcArgs["output"].(string)
				fmt.Printf("[Agent] 🏁 任务结束: %s\n", truncateRunes(output, 200))
				finishResult := output
				if finishResult == "" {
					finishResult = "任务已完成"
				}
				emitAgent(AgentEvent{Type: "observation", Round: round, Tool: "finish_task", Result: finishResult})

				if strings.TrimSpace(output) != "" {
					// 有最终产出 → 持久化到执行日志 + 推送事件，作为最终回答
					emitAgent(AgentEvent{Type: "final_text", Round: round, Content: output})
					shouldFinish = true
					break
				}
				// 无最终产出 → 让 LLM 继续输出最终回答
				observations = append(observations, "[finish_task] 任务已结束，请输出最终回答。")
				shouldFinish = true
				break
			}

			// ── wait_for：暂停智能体，等待信箱消息 ──
			if funcName == "wait_for" {
				reason, _ := funcArgs["reason"].(string)
				if reason == "" {
					reason = "等待异步任务"
				}
				timeoutSec := 120
				if v, ok := funcArgs["timeout"].(float64); ok && v > 0 {
					timeoutSec = int(v)
				}
				if timeoutSec > 300 {
					timeoutSec = 300
				}

				fmt.Printf("[Agent] ⏰ 等待: %s (超时 %ds, 信箱: %s)\n", reason, timeoutSec, mboxID)
				emitAgent(AgentEvent{Type: "observation", Round: round, Tool: "wait_for",
					Result: fmt.Sprintf("开始等待: %s (最长 %ds)...", reason, timeoutSec)})

				msgs := WaitForMailbox(mboxID, time.Duration(timeoutSec)*time.Second)
				var result string
				if len(msgs) > 0 {
					var b strings.Builder
					fmt.Fprintf(&b, "等待结束，收到 %d 条通知：\n\n", len(msgs))
					for _, m := range msgs {
						fmt.Fprintf(&b, "[%s] %s\n\n", m.Source, m.Content)
					}
					result = b.String()
				} else {
					result = fmt.Sprintf("等待时间已到（%d秒），未收到任何异步通知。你可以继续执行其他步骤，或稍后再次调用 wait_for 等待。", timeoutSec)
				}
				emitAgent(AgentEvent{Type: "observation", Round: round, Tool: "wait_for", Result: result})
				observations = append(observations, "[wait_for] "+result)
				continue
			}

			// ── 核心工具（executeTool / searchMemory）：直接执行 ──
			// 其他工具不允许直接调用，必须通过 executeTool 统一入口
			if !isCoreTool(funcName) {
				hint := fmt.Sprintf("工具 %q 不能直接调用。请通过 executeTool 调用：\n"+
					"1. 先 searchMemory(query: \"<你要做的事>\", scope: \"tools\") 查询工具名与参数；\n"+
					"2. 再 executeTool(mcp_tool_name: %q, mcp_inputs: { ...参数 })。", funcName, funcName)
				fmt.Printf("[Agent] ⚠ 非核心工具被直接调用: %s\n", funcName)
				emitAgent(AgentEvent{Type: "observation", Round: round, Tool: funcName, Result: hint})
				observations = append(observations, fmt.Sprintf("[%s] %s", funcName, hint))
				continue
			}

			// 执行工具
			result, err := callTool(funcName, funcArgs, sessionID, assistantMessageID)
			if err != nil {
				fmt.Printf("[Agent] ✗ 失败: %s: %v\n", funcName, err)
				emitAgent(AgentEvent{Type: "error", Round: round, Tool: funcName, Error: err.Error()})
				observations = append(observations, fmt.Sprintf("[%s] 工具执行失败: %s", funcName, err.Error()))
				continue
			}
			// 完整结果推送给前端 + 持久化到 execution_logs（供 searchMemory(scope:chat) 检索）
			emitAgent(AgentEvent{Type: "observation", Round: round, Tool: funcName, Result: result})
			fmt.Printf("[Agent] ⚡ 行动结果: %s %s\n", funcName, truncateRunes(result, 300))
			if strings.TrimSpace(result) == "" {
				result = "工具无输出"
			}
			observations = append(observations, fmt.Sprintf("[%s] %s", funcName, result))
		}

		// 如果调用了 finish_task，退出主循环
		if shouldFinish {
			fmt.Printf("[Agent] 🏁 finish_task 已调用，准备退出循环\n")
			break
		}

		// ── 反思：把本轮所有步骤的执行结果合并成一条 user 消息回填给 LLM ──
		if len(observations) > 0 {

			// 只回填工具执行结果原文，不附加任何催促语，由 LLM 自行决策下一步。
			working = append(working, ChatMessage{
				Role:    "user",
				Content: TruncateToolResult("【工具执行结果】\n\n" + strings.Join(observations, "\n\n")),
			})
		}
	}

	emitAgent(AgentEvent{Type: "done", Round: round, TotalRounds: round})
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

// coreToolDescription 为核心工具生成人类可读的步骤描述（基于参数动态生成，非硬编码动词）。
// 用于前端工具卡片统一展示「描述 + 结果」，避免核心工具只显示工具名。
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
	EvalNote         string    `json:"evalNote,omitempty"` // 评估备注：注入给智能体的先验上下文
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

	// ── 任务管理：提交 / 评估 / 排队 ──
	tm := GetTaskManager()
	messageID := params.MessageID
	var submitResult *TaskSubmitResult

	if messageID == 0 {
		// messageID 为 0，说明是普通对话（非队列任务），直接执行
		// 任务将由 ChatStream 内部自动管理
		fmt.Printf("[ChatStream] messageID 为 0，作为普通对话处理\n")
	}

	client := NewLLMClient(cfg)

	// 【关键】任务上下文与 HTTP 连接解耦。
	// 使用 WithoutCancel 保留 ctx 中的 value，但不继承取消信号，
	// 这样页面刷新 / SSE 断开不会杀掉正在执行的智能体任务。
	// 任务只能通过 StopLiveTask（停止按钮）或自然结束来终止。
	taskCtx, taskCancel := context.WithCancel(context.WithoutCancel(ctx))

	// 工具准备
	var toolSpecs []ToolSpec
	if params.UseMCP {
		toolSpecs = toolSpecsProvider()
	}

	systemPrompt := buildSystemPrompt()
	recentHistory := buildRecentHistory(params.SessionID, 5)
	if recentHistory != "" {
		systemPrompt += recentHistory
		fmt.Printf("[Chat Stream] ✓ 已注入最近 %d 次对话历史到系统提示词\n", strings.Count(recentHistory, "### 对话"))
	}

	// 注入评估备注：评估阶段检索到的先验上下文（运行中任务的文件、模块、进展）
	evalNote := ""
	if submitResult != nil {
		evalNote = submitResult.EvalNote
	} else if messageID > 0 {
		// 从队列中启动的任务，从 TaskManager 获取评估备注
		if t := tm.GetTask(messageID); t != nil {
			evalNote = t.EvalNote
		}
	}
	if evalNote != "" {
		systemPrompt += "\n\n## 任务评估备注\n以下是任务评估阶段检索到的当前环境状态，请参考这些信息来规划执行（避免重复探索已知内容）：\n" + evalNote
		fmt.Printf("[Chat Stream] ✓ 已注入评估备注到系统提示词 (%d 字符)\n", len([]rune(evalNote)))
	}

	// ── 服务重启恢复：如果该用户输入之前已有关联的助手消息（说明服务重启前执行过），
	// 查询之前最新的 3 条步骤信息，注入到系统提示词中，让 LLM 知道之前的进度。
	if messageID > 0 && params.SessionID != "" {
		prevStepInfo := dao.GetPreviousStepInfo(params.SessionID, messageID, 3)
		if prevStepInfo != "" {
			systemPrompt += prevStepInfo
			fmt.Printf("[Chat Stream] ✓ 已注入之前的执行步骤到系统提示词（服务重启恢复）\n")
		}
	}

	builtMessages := buildMessages(params.Messages, params.Attachments, systemPrompt)

	// 创建助手消息占位符（content 初始为空串，后续由 updateContent 更新）
	var assistantMessageID *int64
	if params.SessionID != "" {
		dao.EnsureSession(params.SessionID)
		emptyContent := ""
		// 助手消息关联用户消息 ID（messageID）
		var id int64
		var err error
		if messageID > 0 {
			id, err = dao.CreateMessageWithParent(params.SessionID, "assistant", &emptyContent, messageID)
		} else {
			id, err = dao.CreateMessage(params.SessionID, "assistant", &emptyContent)
		}
		if err == nil {
			assistantMessageID = &id
			fmt.Printf("[Chat Stream] ✓ 创建助手消息: %d (parent=%d)\n", id, messageID)
		} else {
			fmt.Printf("[Chat Stream] ✗ 创建助手消息失败: sessionID=%s, err=%v\n", params.SessionID, err)
		}
	}

	streamedText := ""
	updateContent := func(content string) {
		if assistantMessageID != nil {
			if err := dao.UpdateMessageContent(*assistantMessageID, content); err != nil {
				fmt.Printf("[Chat Stream] ✗ updateContent failed: msgID=%d, err=%v\n", *assistantMessageID, err)
			}
		}
	}

	out := make(chan StreamEvent, 64)

	// 注册实时任务：支持 messageID 和 sessionID 双键查找
	var liveMsgID int64
	if assistantMessageID != nil {
		liveMsgID = *assistantMessageID
	}
	RegisterLiveTask(params.SessionID, liveMsgID, taskCancel)
	if messageID > 0 {
		RegisterLiveTaskByID(fmt.Sprintf("%d", messageID), liveMsgID, taskCancel)
		tm.StartTask(messageID, taskCancel)
		// 检查是否有其他运行中的任务
		runningTasks := tm.GetRunningTasks()
		hasOtherRunning := false
		for _, t := range runningTasks {
			if t.MessageID != messageID {
				hasOtherRunning = true
				break
			}
		}
		if hasOtherRunning {
			// 有其他运行中任务，经过评估流程
			dao.UpdateMessageState(messageID, dao.QueueStateEvaluating)
		}
		// 直接设置为 running
		dao.UpdateMessageState(messageID, dao.QueueStateRunning)
	}

	go func() {
		defer close(out)
		defer func() {
			FinishLiveTask(params.SessionID)
			if messageID > 0 {
				FinishLiveTaskByID(fmt.Sprintf("%d", messageID))
			}
			taskCancel()
			// 任务完成通知：触发依赖链启动排队任务
			if messageID > 0 {
				tm.CompleteTask(messageID, 0) // totalRounds 在 agentLoop 结束时由 done 事件记录
			}
			// 延迟移除注册，保证前端仍能回放最终事件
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
			// 阶段一：智能体循环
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

		if hasTextOutput {
			updateContent(streamedText)
			emit(StreamEvent{Type: "done", Reason: "stop"})
			return
		}

		// 阶段二：文本流
		//
		// 【重要】这里必须再做一次上下文压缩。
		// agentLoop 在 finish_task 时直接 break 返回 working，那一轮 append 的
		// assistant/tool 消息没有经过任何长度检查；如果直接拿 finalMessages 去
		// 请求，就会重现"后端限制了 131072 却发出 180 万 token 请求"的问题。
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
		err := WithRetry("Stream", func() error {
			return client.ChatStream(taskCtx, finalMessages, func(chunk StreamChunk) error {
				if chunk.Usage != nil {
					usage = chunk.Usage
				}
				if chunk.Content != "" {
					streamedText += chunk.Content
					updateContent(streamedText)
					emit(StreamEvent{Type: "text", Content: chunk.Content})
				}
				return nil
			})
		})
		if err != nil {
			fmt.Printf("[Chat Stream] ✗ 流式失败: %v\n", err)
			emit(StreamEvent{Type: "error", Message: err.Error()})
			return
		}
		// 流式文本的 token 也记入 agent 维度
		if usage != nil && messageID > 0 {
			tm.addTokenUsage(messageID, "agent", usage)
		}
		updateContent(streamedText)
		emit(StreamEvent{Type: "done", Reason: "stop", Usage: usage})
	}()

	result := &ChatStreamResult{
		Events:    out,
		MessageID: messageID,
		State:     TaskStateRunning,
	}
	if submitResult != nil {
		result.Evaluation = submitResult.Evaluation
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

	// 文本文件
	if len(data) > 1024*1024 {
		data = data[:1024*1024]
	}
	return &ChatAttachment{
		Name: originalName, Type: "file", MimeType: "text/plain",
		Content: string(data), Size: int64(len(data)),
	}, nil
}