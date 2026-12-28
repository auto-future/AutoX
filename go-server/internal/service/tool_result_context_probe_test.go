package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestVerify_ToolResultReachesLLMContext 端到端契约：
// 第 1 轮 LLM 输出一个 executeTool step，工具返回带唯一标记的内容；
// 第 2 轮 LLM 收到的请求体里必须包含该标记（工具结果必须进入上下文）。
func TestVerify_ToolResultReachesLLMContext(t *testing.T) {
	const marker = "TOOL_RESULT_MARKER_9f3a"

	// 注入假的工具调用实现，避免依赖 tools 包（服务层测试保持解耦）。
	oldCaller := callTool
	defer func() { callTool = oldCaller }()
	SetToolCaller(func(name string, args map[string]any, userID string, messageID *int64) (string, error) {
		return "" + marker + " 工具真实返回内容", nil
	})

	var (
		mu      sync.Mutex
		round   int
		bodies  []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		round++
		cur := round
		bodies = append(bodies, string(body))
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		var payload string
		if cur == 1 {
			payload = "```step\n{\"name\":\"executeTool\",\"input\":{\"mcp_tool_name\":\"read_file\",\"mcp_inputs\":{\"path\":\"a.txt\"},\"description\":\"读取 a.txt\"}}\n```\n"
		} else {
			payload = "```step\n{\"name\":\"finish_task\",\"input\":{\"output\":\"done\"}}\n```\n"
		}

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

	tools := []ToolSpec{{Type: "function", Function: FunctionDef{Name: "executeTool", Description: "执行工具"}}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agentLoop(ctx, client, []ChatMessage{{Role: "user", Content: "hi"}}, tools, func(ev StreamEvent) {}, "", nil, "", 0)

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 2 {
		t.Fatalf("LLM 只被调用了 %d 轮，期望 >= 2", len(bodies))
	}
	if !strings.Contains(bodies[1], marker) {
		t.Fatalf("第 2 轮请求体中未包含工具结果标记 %q，工具结果没有进入上下文。\n请求体片段:\n%s", marker, truncateForLog(bodies[1]))
	}
	t.Logf("OK: 第 2 轮请求体包含工具结果标记，长度 %d", len(bodies[1]))
}

func truncateForLog(s string) string {
	r := []rune(s)
	if len(r) <= 2000 {
		return s
	}
	return string(r[:2000]) + "…"
}