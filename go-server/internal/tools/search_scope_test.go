package tools

import (
	"strings"
	"testing"
)

// TestHandleSearchMemory_HistoryScopeRegistered 验证 history 是合法 scope，不会被当成未知范围。
func TestHandleSearchMemory_HistoryScopeRegistered(t *testing.T) {
	out, err := handleSearchMemory(map[string]any{
		"query": "部署",
		"scope": "history",
	}, "sess-test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out, "未知的搜索范围") {
		t.Fatalf("history 未被识别为合法 scope: %s", out)
	}
}

// TestHandleSearchMemory_ChatVsHistory 验证 chat 与 history 走的是不同检索路径。
// cross_session=true 时 chat 等价于 history，两者的「未找到」提示应一致且都标明「其他会话」。
func TestHandleSearchMemory_ChatVsHistory(t *testing.T) {
	chatOut, _ := handleSearchMemory(map[string]any{"query": "不存在的关键词xyz", "scope": "chat"}, "sess-test")
	histOut, _ := handleSearchMemory(map[string]any{"query": "不存在的关键词xyz", "scope": "history"}, "sess-test")
	crossOut, _ := handleSearchMemory(map[string]any{"query": "不存在的关键词xyz", "scope": "chat", "cross_session": true}, "sess-test")

	if strings.Contains(chatOut, "其他会话") {
		t.Errorf("chat 不应描述为其他会话: %s", chatOut)
	}
	if !strings.Contains(histOut, "其他会话") {
		t.Errorf("history 应描述为其他会话: %s", histOut)
	}
	if !strings.Contains(crossOut, "其他会话") {
		t.Errorf("chat + cross_session 应等价于 history: %s", crossOut)
	}
}

// TestHandleSearchMemory_UnknownScope 验证非法 scope 仍被拒绝。
func TestHandleSearchMemory_UnknownScope(t *testing.T) {
	out, _ := handleSearchMemory(map[string]any{"query": "x", "scope": "nope"}, "sess-test")
	if !strings.Contains(out, "未知的搜索范围") {
		t.Fatalf("非法 scope 应被拒绝，实际: %s", out)
	}
}

// TestHandleSearchMemory_HistorySplitScopes 验证 history-user-input / history-step 是合法 scope，
// 且 history-step 支持 message_id 参数（不会被当成未知范围或报错）。
func TestHandleSearchMemory_HistorySplitScopes(t *testing.T) {
	cases := []map[string]any{
		{"query": "部署", "scope": "history-user-input"},
		{"query": "部署", "scope": "history-step"},
		{"query": "部署", "scope": "history-step", "message_id": 12345},
	}
	for _, args := range cases {
		out, err := handleSearchMemory(args, "sess-test")
		if err != nil {
			t.Fatalf("scope=%v 不应返回 error: %v", args["scope"], err)
		}
		if strings.Contains(out, "未知的搜索范围") {
			t.Fatalf("scope=%v 未被识别为合法 scope: %s", args["scope"], out)
		}
	}
}
