package service

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ======================== 上下文长度管理 ========================
//
// 设计目标：在【请求发出之前】就把上下文压到安全范围内，而不是等 LLM 返回
// 400 错误后再补救。原实现只在 LLM 返回后检查 usage.total_tokens，属于
// "事后诸葛亮"——超限的那次请求已经失败了。
//
// 三层防线：
//   1. 单条消息硬截断（工具结果 / 文件内容 / 命令输出）
//   2. 请求前估算 + 循环归档早期步骤
//   3. 归档后仍超限时，对剩余大消息做二次截断（保底）

const (
	// MaxTotalTokens 单次请求允许的最大总 token 数（超过 80% 触发归档）
	MaxTotalTokens = 128000

	// ContextTriggerRatio 触发压缩的阈值比例
	ContextTriggerRatio = 0.8

	// KeepRecentMessages 归档时保留的最近对话记录条数（按消息条数计，只保留最近 10 条）
	// 说明：为避免携带冗长的历史上下文浪费 token，压缩时最多保留最近 10 条消息；
	// 更早的内容已持久化到 execution_logs，可通过 searchMemory(scope: chat) 检索。
	KeepRecentMessages = 10

	// MaxSingleMessageChars 单条消息内容的最大字符数（约 15000 token）
	// 超过则截断，完整内容已在 execution_logs 中，可通过 searchMemory(scope: chat) 检索
	MaxSingleMessageChars = 60000

	// MaxToolResultChars 工具返回结果的最大字符数（约 10000 token）
	MaxToolResultChars = 40000

	// MinKeepMessages 归档循环的下限：至少保留最近 1 条消息（当前轮）
	MinKeepMessages = 1
)

// contextTriggerTokens 触发压缩的 token 阈值
func contextTriggerTokens() int {
	return int(float64(MaxTotalTokens) * ContextTriggerRatio)
}

// ======================== token 估算 ========================

// estimateTextTokens 估算一段文本的 token 数
//
// 采用保守估算（宁可高估，避免低估导致超限）：
//   - ASCII 字符：约 4 字符 = 1 token
//   - 非 ASCII（中文等）：约 1 字符 = 1 token
//   - 每条消息固定开销 4 token（role / 分隔符）
func estimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	ascii, nonASCII := 0, 0
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			nonASCII++
		}
	}
	return ascii/4 + nonASCII + 4
}

// estimateMessageTokens 估算单条消息的 token 数（含 tool_calls 参数）
func estimateMessageTokens(m ChatMessage) int {
	total := 4
	switch c := m.Content.(type) {
	case string:
		total += estimateTextTokens(c)
	case []map[string]any:
		for _, part := range c {
			if t, ok := part["text"].(string); ok {
				total += estimateTextTokens(t)
			}
			// 图片按固定 1000 token 估算（base64 长度不代表 token 数）
			if part["type"] == "image_url" {
				total += 1000
			}
		}
	case nil:
		// 无内容
	default:
		if b, err := json.Marshal(c); err == nil {
			total += estimateTextTokens(string(b))
		}
	}
	for _, tc := range m.ToolCalls {
		total += estimateTextTokens(tc.Function.Name)
		total += estimateTextTokens(tc.Function.Arguments)
	}
	return total
}

// EstimateMessagesTokens 估算整个消息列表的 token 数
func EstimateMessagesTokens(msgs []ChatMessage) int {
	total := 0
	for _, m := range msgs {
		total += estimateMessageTokens(m)
	}
	return total
}

// EstimateToolsTokens 估算工具定义的 token 数（工具定义每轮都发送，必须计入）
func EstimateToolsTokens(tools []ToolSpec) int {
	if len(tools) == 0 {
		return 0
	}
	b, err := json.Marshal(tools)
	if err != nil {
		return 0
	}
	return estimateTextTokens(string(b))
}

// ======================== 单条消息截断 ========================

// truncateContent 截断单条消息内容，保留头尾，中间标注已省略
func truncateContent(s string, maxChars int) (string, bool) {
	r := []rune(s)
	if len(r) <= maxChars {
		return s, false
	}
	// 保留前 70%、后 20%，中间省略
	headLen := maxChars * 7 / 10
	tailLen := maxChars * 2 / 10
	head := string(r[:headLen])
	tail := string(r[len(r)-tailLen:])
	omitted := len(r) - headLen - tailLen
	return fmt.Sprintf("%s\n\n... [内容过长已截断，省略 %d 字符。完整内容已保存到数据库，如需查看请调用 searchMemory(scope: chat) 检索] ...\n\n%s",
		head, omitted, tail), true
}

// TruncateToolResult 截断工具返回结果（在 append 到上下文之前调用）
//
// 注意：完整结果仍会通过 emitAgent 推送给前端并持久化到 execution_logs，
// 只有进入 LLM 上下文的那一份被截断。
func TruncateToolResult(result string) string {
	out, truncated := truncateContent(result, MaxToolResultChars)
	if truncated {
		fmt.Printf("[Context] ✂ 工具结果过长(%d 字符)，已截断至 %d 字符\n",
			len([]rune(result)), len([]rune(out)))
	}
	return out
}

// TruncateObservations 把本轮多个工具执行结果拼成回填上下文的一段文本。
//
// 关键点：必须【逐条】截断后再拼接，不能拼接后整体截断。
// 否则某个超长工具结果会把预算吃光，导致本轮后续工具结果被整体截掉，
// LLM 看不到后面的观测（表现为「工具执行结果没有返回给 LLM」）。
func TruncateObservations(observations []string) string {
	if len(observations) == 0 {
		return ""
	}
	parts := make([]string, 0, len(observations))
	for _, obs := range observations {
		if strings.TrimSpace(obs) == "" {
			continue
		}
		parts = append(parts, TruncateToolResult(obs))
	}
	return strings.Join(parts, "\n\n")
}


// ======================== 归档 ========================

// archiveResult 归档结果
type archiveResult struct {
	RemovedMessages   int
	LastArchivedRound int
}

// safeKeepStart 计算「保留最近 maxMessages 条对话记录」的安全切点下标。
//
// 之所以需要「安全」，是因为 LLM 协议要求 assistant(tool_calls) 消息与其对应的
// tool 响应消息必须成组出现，绝不能在两者之间切开。因此从尾部倒数 maxMessages
// 条后，若切点落在 tool 消息上，则继续向前回溯到发出该工具调用的 assistant 消息。
func safeKeepStart(msgs []ChatMessage, maxMessages int) int {
	if maxMessages <= 0 {
		maxMessages = MinKeepMessages
	}
	n := len(msgs)
	start := n - maxMessages
	if start <= 0 {
		return 0
	}
	// 切点落在 tool 消息上 → 向前回溯到对应的 assistant 消息，保证工具调用链完整
	for start > 0 && msgs[start].Role == "tool" {
		start--
	}
	return start
}

// archiveOldSteps 归档早期步骤：只保留最近 keepMessages 条对话记录，
// 其余从 working 中移除（这些步骤已持久化到 execution_logs，可通过 searchMemory(scope: chat) 检索）
func archiveOldSteps(msgs []ChatMessage, keepMessages int) ([]ChatMessage, archiveResult) {
	res := archiveResult{}
	if keepMessages < MinKeepMessages {
		keepMessages = MinKeepMessages
	}
	if len(msgs) <= keepMessages {
		return msgs, res
	}

	// 保留开头的 system 消息（系统提示词必须始终存在），归档区间从其后开始
	startIdx := 0
	for startIdx < len(msgs) && msgs[startIdx].Role == "system" {
		startIdx++
	}
	endIdx := safeKeepStart(msgs, keepMessages) // 保留区起点
	if endIdx <= startIdx {
		return msgs, res
	}

	removed := append([]ChatMessage{}, msgs[startIdx:endIdx]...)
	out := append([]ChatMessage{}, msgs[:startIdx]...)
	out = append(out, msgs[endIdx:]...)

	res.RemovedMessages = len(removed)
	// 用被移除的 assistant 消息数量近似轮次
	rounds := 0
	for _, m := range removed {
		if m.Role == "assistant" {
			rounds++
		}
	}
	res.LastArchivedRound = rounds
	return out, res
}

// buildArchiveNotice 构建归档提示（注入 system prompt，告知 LLM 已归档步骤数量与检索方式）
func buildArchiveNotice(archivedCount, archivedRoundTo int) string {
	roundDesc := "早期轮次"
	if archivedRoundTo > 0 {
		roundDesc = fmt.Sprintf("第 1 ~ %d 轮", archivedRoundTo)
	}
	return fmt.Sprintf(`【步骤归档提示】
由于上下文长度限制，本次对话中较早的 %d 条步骤记录（%s）已从上下文中移除，并完整保存到数据库（包含思考过程、工具调用参数、工具返回结果）。
- 如果你需要回忆这些早期步骤（例如之前读到的文件内容、执行过的命令结果、搜索到的信息），请调用 searchMemory(scope: chat) 工具检索。
- 调用示例：searchMemory({ query: "读取 chat.go 的结果", scope: "chat" })、searchMemory({ query: "之前执行过的命令", scope: "chat", limit: 10 })
- 不要凭空猜测早期步骤的内容，需要时务必先检索。`, archivedCount, roundDesc)
}

// applyArchiveNotice 把归档提示写入 system prompt（替换上一次的提示，避免重复堆叠）
func applyArchiveNotice(working []ChatMessage, notice string) []ChatMessage {
	const marker = "\n\n【步骤归档提示】"
	for i := range working {
		if working[i].Role != "system" {
			continue
		}
		s, ok := working[i].Content.(string)
		if !ok {
			continue
		}
		if idx := strings.Index(s, marker); idx >= 0 {
			s = s[:idx]
		}
		working[i].Content = s + "\n\n" + notice
		return working
	}
	// 没有 system 消息则插到最前面
	return append([]ChatMessage{{Role: "system", Content: notice}}, working...)
}

// ======================== 核心：请求前压缩 ========================

// CompressResult 压缩结果
type CompressResult struct {
	OriginalTokens int
	FinalTokens    int
	ArchivedCount  int
	ArchivedRound  int
	TruncatedMsgs  int
	Compressed     bool
}

// EnsureContextWithinLimit 在【请求发出之前】把上下文压到安全范围内。
//
// 这是修复"后端限制了 131072 却仍然发出 180 万 token 请求"的核心函数。
// 原实现只在 LLM 返回后检查 usage，超限的那次请求已经失败了。
//
// 压缩策略（逐级加强，直到低于阈值）：
//  1. 单条消息截断（> MaxSingleMessageChars）
//  2. 循环归档早期步骤，仅保留最近 10 条对话记录（10 → 6 → 4 → 2 条）
//  3. 仍超限：对剩余最大的 tool 消息做激进截断
//  4. 仍超限：截断 system prompt 中的知识库检索结果
func EnsureContextWithinLimit(working []ChatMessage, tools []ToolSpec,
	archivedStepCount, archivedRoundTo int) ([]ChatMessage, CompressResult) {

	trigger := contextTriggerTokens()
	toolsTokens := EstimateToolsTokens(tools)
	res := CompressResult{}

	// 预算 = 阈值 - 工具定义 - 输出预留
	reserve := 32768 // max_tokens
	budget := trigger - toolsTokens - reserve
	if budget < 8000 {
		budget = 8000
	}

	res.OriginalTokens = EstimateMessagesTokens(working) + toolsTokens
	if res.OriginalTokens <= trigger {
		res.FinalTokens = res.OriginalTokens
		return working, res
	}

	fmt.Printf("[Context] ⚠ 请求前估算 %d tokens（阈值 %d，工具定义 %d），开始压缩\n",
		res.OriginalTokens, trigger, toolsTokens)

	// ── 第 1 步：单条消息截断 ──
	// 兼容多格式消息：除了纯文本 string，也要对多模态 parts 数组中的
	// text part 做截断（图片等非文本 part 保持不变）。
	for i := range working {
		switch v := working[i].Content.(type) {
		case string:
			if out, truncated := truncateContent(v, MaxSingleMessageChars); truncated {
				working[i].Content = out
				res.TruncatedMsgs++
			}
		case []map[string]any:
			changed := false
			for _, p := range v {
				if t, _ := p["type"].(string); t != "text" {
					continue
				}
				if s, _ := p["text"].(string); s != "" {
					if out, truncated := truncateContent(s, MaxSingleMessageChars); truncated {
						p["text"] = out
						changed = true
					}
				}
			}
			if changed {
				res.TruncatedMsgs++
			}
		case []any:
			changed := false
			for _, raw := range v {
				p, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				if t, _ := p["type"].(string); t != "text" {
					continue
				}
				if s, _ := p["text"].(string); s != "" {
					if out, truncated := truncateContent(s, MaxSingleMessageChars); truncated {
						p["text"] = out
						changed = true
					}
				}
			}
			if changed {
				res.TruncatedMsgs++
			}
		}
	}
	if res.TruncatedMsgs > 0 {
		fmt.Printf("[Context] ✂ 截断 %d 条超长消息\n", res.TruncatedMsgs)
	}

	// ── 第 2 步：循环归档，仅保留最近 N 条对话记录（条数逐级递减）──
	// 保留条数逐级递减：最近 10 条 → 6 条 → 4 条 → 2 条
	for _, keep := range []int{KeepRecentMessages, 6, 4, 2} {
		if EstimateMessagesTokens(working) <= budget {
			break
		}
		var archived archiveResult
		working, archived = archiveOldSteps(working, keep)
		if archived.RemovedMessages == 0 {
			continue
		}
		res.ArchivedCount += archived.RemovedMessages
		res.ArchivedRound += archived.LastArchivedRound
		fmt.Printf("[Context] 📦 归档 %d 条早期步骤（仅保留最近 %d 条，累计归档 %d 条）\n",
			archived.RemovedMessages, keep, res.ArchivedCount)
	}

	// 写入归档提示
	if res.ArchivedCount > 0 {
		notice := buildArchiveNotice(archivedStepCount+res.ArchivedCount, archivedRoundTo+res.ArchivedRound)
		working = applyArchiveNotice(working, notice)
	}

	// ── 第 3 步：仍超限 → 对剩余最大的 tool 消息激进截断 ──
	if EstimateMessagesTokens(working) > budget {
		working = aggressiveTruncate(working, budget)
	}

	// ── 第 4 步：仍超限 → 截断 system prompt 中的检索结果 ──
	if EstimateMessagesTokens(working) > budget {
		working = shrinkSystemPrompt(working, budget)
	}

	res.FinalTokens = EstimateMessagesTokens(working) + toolsTokens
	res.Compressed = true
	fmt.Printf("[Context] ✓ 压缩完成：%d → %d tokens（归档 %d 条，截断 %d 条）\n",
		res.OriginalTokens, res.FinalTokens, res.ArchivedCount, res.TruncatedMsgs)
	return working, res
}

// aggressiveTruncate 对剩余最大的 tool 消息做激进截断（保底手段）
func aggressiveTruncate(working []ChatMessage, budget int) []ChatMessage {
	// 从大到小依次截断 tool 消息，直到达标
	type idxLen struct {
		idx int
		len int
	}
	candidates := []idxLen{}
	for i, m := range working {
		if m.Role != "tool" {
			continue
		}
		if s, ok := m.Content.(string); ok {
			candidates = append(candidates, idxLen{i, len([]rune(s))})
		}
	}
	// 简单选择排序（数量少，无需复杂排序）
	for i := 0; i < len(candidates); i++ {
		for j := i + 1; j < len(candidates); j++ {
			if candidates[j].len > candidates[i].len {
				candidates[i], candidates[j] = candidates[j], candidates[i]
			}
		}
	}

	for _, c := range candidates {
		if EstimateMessagesTokens(working) <= budget {
			break
		}
		s, _ := working[c.idx].Content.(string)
		// 逐级压缩：先压到 8000 字符，再压到 2000 字符
		for _, limit := range []int{8000, 2000, 500} {
			out, truncated := truncateContent(s, limit)
			if !truncated {
				break
			}
			working[c.idx].Content = out
			if EstimateMessagesTokens(working) <= budget {
				break
			}
		}
	}
	fmt.Printf("[Context] ✂ 激进截断后估算 %d tokens\n", EstimateMessagesTokens(working))
	return working
}

// shrinkSystemPrompt 截断 system prompt 中的知识库检索结果（最后手段）
func shrinkSystemPrompt(working []ChatMessage, budget int) []ChatMessage {
	for i := range working {
		if working[i].Role != "system" {
			continue
		}
		s, ok := working[i].Content.(string)
		if !ok {
			continue
		}
		// 优先砍掉知识库检索结果段落
		for _, marker := range []string{"\n## 知识库检索结果", "\n## 代码链路"} {
			if idx := strings.Index(s, marker); idx >= 0 {
				s = s[:idx]
			}
		}
		working[i].Content = s
		if EstimateMessagesTokens(working) <= budget {
			break
		}
	}
	return working
}