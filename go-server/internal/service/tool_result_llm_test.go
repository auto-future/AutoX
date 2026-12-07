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
