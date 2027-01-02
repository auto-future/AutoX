package service

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 上下文布局（每轮消息组织） ========================
//
// 设计约定（与 agentLoop 配合）：
//  1. 系统提示词只注入：智能体提示词、工作目录、当前系统时间。
//     【不再注入最近历史对话】，避免历史长期占用 token 并干扰当前任务。
//  2. 第一轮请求时，把「最近 5 次任务」拼成的历史记录前置到 user 消息里，
//     与用户当前输入拼在一起；该轮 LLM 调用完成后立即覆盖回纯用户输入。
//  3. 每轮工具执行结果以带轮次标识的 user 消息回填，且保证 role 交替
//     （连续 user 消息会被合并），避免上游网关丢弃工具结果。

const (
	// HistoryTaskLimit 首轮注入的最近任务条数
	HistoryTaskLimit = 5
)

// roundMarker 生成轮次标识，写入消息内容，便于模型区分不同轮次的上下文。
func roundMarker(round int) string {
	return fmt.Sprintf("<!-- round:%d -->", round)
}

// roundMarkerRe 匹配轮次标识注释（<!-- round:N -->），忽略大小写与内部空白。
var roundMarkerRe = regexp.MustCompile(`(?i)<!--\s*round\s*:\s*\d+\s*-->`)

// stripRoundMarkers 剥离字符串中的轮次标识注释（<!-- round:N -->）并去除首尾空白。
//
// LLM 会模仿上下文中的 roundMarker 格式，把「<!-- round:N -->」当作 think/思考
// 内容输出。这些注释对前端是无效 HTML（渲染后为空），直接推送会造成空白思考卡片。
// 因此推送前先剥离，剥离后为空则不推送。
func stripRoundMarkers(s string) string {
	return strings.TrimSpace(roundMarkerRe.ReplaceAllString(s, ""))
}

// currentTimeBlock 当前系统时间注入块（系统提示词用）。
func currentTimeBlock() string {
	now := time.Now()
	return fmt.Sprintf("\n\n## 当前系统时间\n%s（%s）",
		now.Format("2006-01-02 15:04:05"), now.Weekday().String())
}

// clipHistoryText 按 rune 截断历史文本，避免历史条目过长占用上下文。
func clipHistoryText(s string, max int) string {
	if max <= 0 {
		return ""
	}
	trimmed := strings.TrimSpace(s)
	r := []rune(trimmed)
	if len(r) <= max {
		return trimmed
	}
	return string(r[:max]) + "…（已截断）"
}

// buildHistoryBlock 拉取最近 N 次任务，拼成可注入 user 消息的历史对话记录。
//
// 规则：有最终结果的使用最终结果；无结果的回退为该任务最近 5 条 step。
// 返回空字符串表示没有历史（首次使用）。
func buildHistoryBlock(userID string, messageID int64) string {
	entries := dao.GetRecentHistoryExcluding(userID, messageID, HistoryTaskLimit)
	if len(entries) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("## 历史对话记录（按时间从早到晚的执行顺序，最近 ")
	b.WriteString(fmt.Sprintf("%d", len(entries)))
	b.WriteString(" 次任务，仅供背景参考，不要重复已完成的工作；当前任务以下方【当前用户输入】为准）\n")
	for i, e := range entries {
		b.WriteString(fmt.Sprintf("\n### 历史任务 %d\n- 用户: %s\n- 结果: %s\n",
			i+1,
			clipHistoryText(e.UserContent, MaxRecentHistoryUserChars),
			clipHistoryText(e.Result, MaxRecentHistoryResultChars)))
	}
	b.WriteString("\n---\n\n【当前用户输入】\n")
	return b.String()
}

// appendUserMessage 向 working 追加 user 消息，并保证 role 交替。
//
// 若最后一条已经是 user，则把内容合并进去（用空行分隔），而不是新增一条，
// 避免出现连续两条 user 消息——部分 OpenAI 兼容网关会把连续同角色消息
// 合并为最后一条，导致工具执行结果被丢弃。
//
// 合并时统一走 MergeContent，兼容 string 与多模态 parts 两种 Content 形态。
func appendUserMessage(working []ChatMessage, content string) []ChatMessage {
	content = strings.TrimSpace(content)
	if content == "" {
		return working
	}
	return appendUserMessageContent(working, content)
}

// appendUserMessageContent 向 working 追加 user 消息（内容可以是 string 或多模态 parts）。
//
// 智能体回填工具执行结果时，若结果里含 image 内容消息（截屏等），
// 这里按消息类型直接把 parts 交给 OpenAI 多模态格式组装，LLM 便能看到图片。
func appendUserMessageContent(working []ChatMessage, content any) []ChatMessage {
	if DetectMessageKind(content) == MessageKindEmpty {
		return working
	}
	if n := len(working); n > 0 && working[n-1].Role == "user" {
		working[n-1].Content = MergeContent(working[n-1].Content, content)
		return working
	}
	return append(working, ChatMessage{Role: "user", Content: content})
}

// appendAssistantMessage 向 working 追加 assistant 消息，并保证 role 交替。
//
// 若最后一条已经是 assistant（极少见，例如流式失败后重复回填），
// 则合并内容，避免连续同角色消息。
func appendAssistantMessage(working []ChatMessage, content string) []ChatMessage {
	if strings.TrimSpace(content) == "" {
		return working
	}
	if n := len(working); n > 0 && working[n-1].Role == "assistant" {
		working[n-1].Content = MergeContent(working[n-1].Content, content)
		return working
	}
	return append(working, ChatMessage{Role: "assistant", Content: content})
}

// extractUserInput 从消息列表中提取最后一条 user 消息的纯文本内容（用户原始输入）。
// 用于将用户原始输入注入系统提示词，确保 LLM 始终能看到最初始的用户指令，
// 不被后续每轮循环拼装的历史记录、工具结果等内容干扰或覆盖。
//
// 兼容多格式消息：Content 既可以是纯文本 string，也可以是 OpenAI 多模态
// parts 数组（此时仅提取其中 type=text 的片段，图片等非文本 part 被忽略）。
func extractUserInput(messages []ChatMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		if text := PartsToPlainText(messages[i].Content); text != "" {
			return text
		}
	}
	return ""
}

// lastUserContent 返回最后一条 user 消息的原始 Content（保留 string / parts 形态）。
// 与 extractUserInput 的区别：extractUserInput 只取纯文本，本函数用于在多格式消息
// 场景下完整保留 user 消息的原始内容（例如首轮历史注入后需要还原）。
func lastUserContent(messages []ChatMessage) any {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" && DetectMessageKind(messages[i].Content) != MessageKindEmpty {
			return messages[i].Content
		}
	}
	return nil
}


// userInputBlock 生成「用户原始输入」区块，用于注入系统提示词。
// 用户原始输入是任务最开始那条用户消息，而不是每轮循环拼装的输入。
func userInputBlock(userInput string) string {
	if userInput == "" {
		return ""
	}
	return "\n\n## 用户原始输入\n" + userInput
}