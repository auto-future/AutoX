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

// TestVerify_MultipleToolResultsReachLLM 一轮内多个工具调用，结果都必须出现在下一轮上下文。
// 回归：把所有 observation 拼成一条消息再整体截断时，中间的结果会被整段删掉。
func TestVerify_MultipleToolResultsReachLLM(t *testing.T) {
	markers := []string{"MARKER_A_1111", "MARKER_B_2222", "MARKER_C_3333"}

	oldCaller := callTool
	defer func() { callTool = oldCaller }()
	callIdx := 0
	SetToolCaller(func(name string, args map[string]any, userID string, messageID *int64) (string, error) {
		i := callIdx
		callIdx++
		if i >= len(markers) {
			i = len(markers) - 1
		}
		body := strings.Repeat("y", 30000)
		return markers[i] + body, nil
	})

	var (
		mu     sync.Mutex
		round  int
		bodies []string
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
			for i := 0; i < 3; i++ {
				payload += fmt.Sprintf("```step\n{\"name\":\"executeTool\",\"input\":{\"mcp_tool_name\":\"read_file\",\"mcp_inputs\":{\"path\":\"f%d.txt\"},\"description\":\"读取 f%d\"}}\n```\n", i, i)
			}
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

	client := &LLMClient{APIKey: "test", BaseURL: srv.URL, Model: "test-model", HTTP: srv.Client()}
	tools := []ToolSpec{{Type: "function", Function: FunctionDef{Name: "executeTool", Description: "执行工具"}}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agentLoop(ctx, client, []ChatMessage{{Role: "user", Content: "hi"}}, tools, func(ev StreamEvent) {}, "", nil, "", 0)

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 2 {
		t.Fatalf("LLM 只被调用了 %d 轮", len(bodies))
	}
	missing := []string{}
	for _, m := range markers {
		if !strings.Contains(bodies[1], m) {
			missing = append(missing, m)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("第 2 轮上下文缺少工具结果标记: %v（本轮 %d 个工具结果被整体拼接后截断丢失）\n请求体长度: %d",
			missing, len(markers), len(bodies[1]))
	}
	t.Logf("OK: 三个工具结果标记都在第 2 轮上下文中（请求体 %d 字节）", len(bodies[1]))
}
