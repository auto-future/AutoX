package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// sseEscape 把内容转成单条 SSE data 行（JSON 字符串转义）。
func sseContentDelta(s string) string {
	// 简单转义：换行 -> \\n，引号 -> \\"
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	s = strings.ReplaceAll(s, "\n", "\\n")
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":\"%s\"}}]}\n\n", s)
}

// TestVerify_AgentLoopEventOrder 端到端验证事件顺序：think 文本必须在 action 之前推送。
func TestVerify_AgentLoopEventOrder(t *testing.T) {
	round := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		var payload string
		switch round {
		case 1:
			payload = "第一段思考\n\n" +
				"```step\n{\"name\":\"think\",\"input\":{\"thought\":\"第一次思考\"}}\n```\n\n" +
				"第二段思考\n\n" +
				"```step\n{\"name\":\"think\",\"input\":{\"thought\":\"第二次思考\"}}\n```\n\n" +
				"第三段思考"
		default:
			payload = "```step\n{\"name\":\"finish_task\",\"input\":{\"output\":\"完成\"}}\n```\n"
		}

		// 逐字符推送，模拟最小 chunk
		for _, r := range payload {
			fmt.Fprint(w, sseContentDelta(string(r)))
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	client := &LLMClient{
		APIKey:  "test",
		BaseURL: srv.URL,
		Model:   "test-model",
		HTTP:    srv.Client(),
	}

	var events []string
	emit := func(ev StreamEvent) {
		if ev.Type != "agent" || ev.Data == nil {
			return
		}
		content := ev.Data.Content
		if len([]rune(content)) > 18 {
			content = string([]rune(content)[:18]) + "…"
		}
		events = append(events, fmt.Sprintf("%s|%s", ev.Data.Type, strings.ReplaceAll(content, "\n", "⏎")))
	}

	// tools 给一个最小工具集（agentLoop 只用到名称做提示词）
	tools := []ToolSpec{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agentLoop(ctx, client, []ChatMessage{{Role: "user", Content: "hi"}}, tools, emit, "", nil, "", 0)

	t.Logf("事件序列（共 %d 条）:", len(events))
	for i, e := range events {
		t.Logf("  [%02d] %s", i, e)
	}

	// 找到所有 think/action 事件，校验：think 文本出现在对应 action 之前
	var order []string
	for _, e := range events {
		kind := strings.SplitN(e, "|", 2)[0]
		switch kind {
		case "think", "action", "final_text":
			order = append(order, kind)
		}
	}
	t.Logf("关键事件顺序: %v", order)

	// 期望：think(第一段), action(think), think(第二次思考), think(第二段), action(think), think(第二次思考), think(第三段)
	// 简化校验：第一段文本 think 必须出现在第一个 action 之前
	firstAction := -1
	for i, e := range events {
		if strings.HasPrefix(e, "action|") {
			firstAction = i
			break
		}
	}
	if firstAction < 0 {
		t.Fatalf("没有 action 事件")
	}
	foundTextBefore := false
	for i := 0; i < firstAction; i++ {
		if strings.HasPrefix(events[i], "think|") && strings.Contains(events[i], "第一段思考") {
			foundTextBefore = true
		}
	}
	if !foundTextBefore {
		t.Fatalf("第一段思考没有出现在第一个 action 之前；events=%v", events)
	}
}
