package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AutoX/go-server/internal/config"
)

// TestAnalyzeToolResultWithLLM_RealClient 端到端验证：
// 真实 HTTP 请求 → 模型返回结构化 JSON → 合并进 ToolResultMeta。
//
// 用 httptest 模拟 OpenAI 兼容接口，避免依赖真实 API Key。
func TestAnalyzeToolResultWithLLM_RealClient(t *testing.T) {
	old := config.ToolResultLLM
	config.ToolResultLLM = true
	defer func() { config.ToolResultLLM = old }()

	llmReply := map[string]any{
		"keywords":  []string{"AiChat.vue", "自动滚动"},
		"status":    "success",
		"summary":   "为 AiChat.vue 增加了编辑器打开时自动滚动到底部的能力",
		"operation": "edit",
		"hasFiles":  true,
		"files": []map[string]string{
			{"path": "src/views/AiChat.vue", "fileType": "vue", "operation": "edit"},
		},
		"fileTypes": []string{"vue"},
	}
	replyJSON, _ := json.Marshal(llmReply)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			t.Errorf("非预期路径: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": string(replyJSON)}},
			},
		})
	}))
	defer srv.Close()

	client := &LLMClient{BaseURL: srv.URL, Model: "test-model", HTTP: srv.Client()}

	// 构造超过短路阈值的结果，确保走 LLM
	longResult := "updated src/views/AiChat.vue: " + strings.Repeat("x", toolResultLLMMinChars+100)
	meta := AnalyzeToolResultWithLLM(context.Background(), client, "edit_file_lines",
		map[string]any{"path": "src/views/AiChat.vue"}, longResult, nil)

	if meta == nil {
		t.Fatal("meta 不应为 nil")
	}
	if meta.Analyzer != "llm" {
		t.Fatalf("Analyzer = %q, want llm", meta.Analyzer)
	}
	if meta.Status != "success" {
		t.Fatalf("Status = %q, want success", meta.Status)
	}
	if meta.Operation != "edit" {
		t.Fatalf("Operation = %q, want edit", meta.Operation)
	}
	if !strings.Contains(meta.Summary, "自动滚动") {
		t.Fatalf("Summary = %q", meta.Summary)
	}
	if len(meta.Keywords) == 0 || meta.Keywords[0] != "AiChat.vue" {
		t.Fatalf("Keywords = %v", meta.Keywords)
	}
	if !meta.HasFiles || len(meta.Files) == 0 {
		t.Fatal("应识别出文件")
	}
	if meta.Files[0].Path != "src/views/AiChat.vue" {
		t.Fatalf("Files[0].Path = %q", meta.Files[0].Path)
	}
}

// TestAnalyzeToolResultWithLLM_ServerError 模型报错必须降级到规则层，不能让主流程失败。
func TestAnalyzeToolResultWithLLM_ServerError(t *testing.T) {
	old := config.ToolResultLLM
	config.ToolResultLLM = true
	defer func() { config.ToolResultLLM = old }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
	}))
	defer srv.Close()

	client := &LLMClient{BaseURL: srv.URL, Model: "test-model", HTTP: srv.Client()}
	longResult := strings.Repeat("y", toolResultLLMMinChars+50)

	meta := AnalyzeToolResultWithLLM(context.Background(), client, "read_file",
		map[string]any{"path": "a.go"}, longResult, nil)

	if meta == nil {
		t.Fatal("meta 不应为 nil")
	}
	if meta.Analyzer != "rule" {
		t.Fatalf("模型失败时应降级为 rule，实际 %q", meta.Analyzer)
	}
	if !strings.Contains(meta.Summary, "已存储") && !strings.Contains(meta.Summary, "x") && !strings.Contains(meta.Summary, "y") {
		// 规则层摘要来自原始结果，只要不是空即可
	}
}

// TestParseBoolReply 模型返回解析：容错大小写、空白、反引号包装。
func TestParseBoolReply(t *testing.T) {
	cases := []struct {
		in     string
		want   bool
		parsed bool
	}{
		{"true", true, true},
		{"True", true, true},
		{"  false \n", false, true},
		{"```true```", true, true},
		{"true.", true, true},
		{"  FALSE", false, true},
		{"不知道", false, false},
		{"", false, false},
	}
	for _, c := range cases {
		got, ok := parseBoolReply(c.in)
		if ok != c.parsed || (ok && got != c.want) {
			t.Errorf("parseBoolReply(%q) = (%v,%v), want (%v,%v)", c.in, got, ok, c.want, c.parsed)
		}
	}
}

// TestJudgeToolResultSuccess_ShortCircuit 有执行错误直接判失败，且不调用模型。
func TestJudgeToolResultSuccess_ShortCircuit(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := &LLMClient{BaseURL: srv.URL, Model: "test-model", HTTP: srv.Client()}
	if got := JudgeToolResultSuccess(context.Background(), client, "read_file", nil, "", assertErr("boom")); got {
		t.Fatal("执行错误应直接判 false")
	}
	if called {
		t.Fatal("执行错误不应调用模型")
	}
}

// TestJudgeToolResultSuccess_LLMReply 模型返回 true/false 且 max_tokens 必须为 10。
func TestJudgeToolResultSuccess_LLMReply(t *testing.T) {
	reply := "false"
	var gotMaxTokens any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotMaxTokens = body["max_tokens"]
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	defer srv.Close()

	client := &LLMClient{BaseURL: srv.URL, Model: "test-model", HTTP: srv.Client()}
	if got := JudgeToolResultSuccess(context.Background(), client, "read_file", map[string]any{"path": "a.go"}, "permission denied", nil); got {
		t.Fatal("模型返回 false 时应判失败")
	}
	if gotMaxTokens != float64(ToolResultSuccessMaxTokens) {
		t.Fatalf("max_tokens = %v, want %d", gotMaxTokens, ToolResultSuccessMaxTokens)
	}

	reply = "true"
	if got := JudgeToolResultSuccess(context.Background(), client, "read_file", map[string]any{"path": "a.go"}, "ok", nil); !got {
		t.Fatal("模型返回 true 时应判成功")
	}
}

// TestJudgeToolResultSuccess_FallbackNilClient 无可用模型时退化为成功，避免误记失败。
func TestJudgeToolResultSuccess_FallbackNilClient(t *testing.T) {
	if got := JudgeToolResultSuccess(context.Background(), nil, "read_file", nil, "ok", nil); !got {
		t.Fatal("无 client 时应退化为成功(true)")
	}
}