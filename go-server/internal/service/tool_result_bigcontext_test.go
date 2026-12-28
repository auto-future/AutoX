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

// TestVerify_BigToolResultReachesLLMContext 验证超长工具结果在上下文压缩后
// 仍然能让 LLM 看到「本次工具调用」的结果（至少包含头部内容与截断说明）。
func TestVerify_BigToolResultReachesLLMContext(t *testing.T) {
	const head = "BIG_HEAD_MARKER_7c1d"
	const tail = "BIG_TAIL_MARKER_2b8e"

	oldCaller := callTool
	defer func() { callTool = oldCaller }()
	SetToolCaller(func(name string, args map[string]any, userID string, messageID *int64) (string, error) {
		mid := strings.Repeat("x", 120000)
		return head + mid + tail, nil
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
			payload = "```step\n{\"name\":\"executeTool\",\"input\":{\"mcp_tool_name\":\"read_file\",\"mcp_inputs\":{\"path\":\"big.txt\"},\"description\":\"读取大文件\"}}\n```\n"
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
	t.Logf("第 2 轮请求体长度: %d", len(bodies[1]))
	if !strings.Contains(bodies[1], head) {
		t.Fatalf("第 2 轮上下文缺少工具结果头部标记 %q（工具结果丢失）", head)
	}
	if !strings.Contains(bodies[1], tail) {
		t.Logf("⚠ 第 2 轮上下文缺少尾部标记 %q（可能被截断，属预期）", tail)
	}
	t.Logf("OK: 第 2 轮上下文包含工具结果头部标记")
}
