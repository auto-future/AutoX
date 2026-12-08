package service

import (
	"context"
	"strings"
	"testing"

	"github.com/AutoX/go-server/internal/config"
)

// TestAnalyzeToolResult_ShortStored 短结果：应存储，可检索
func TestAnalyzeToolResult_ShortStored(t *testing.T) {
	result := "success: wrote 42 bytes to D:\\code-project\\AutoX\\main.go"
	meta := AnalyzeToolResult("write_file", map[string]any{"path": "D:\\code-project\\AutoX\\main.go"}, result, nil)

	if meta.ToolName != "write_file" {
		t.Fatalf("ToolName = %q", meta.ToolName)
	}
	if meta.Status != "success" {
		t.Fatalf("Status = %q, want success", meta.Status)
	}
	if meta.Operation != "write" {
		t.Fatalf("Operation = %q, want write", meta.Operation)
	}
	if !meta.Stored {
		t.Fatal("短结果应 stored=true")
	}
	if meta.Truncated {
		t.Fatal("短结果不应 truncated")
	}
	if !meta.HasFiles || len(meta.Files) == 0 {
		t.Fatal("应识别出涉及文件")
	}
	if meta.Files[0].FileType != "go" {
		t.Fatalf("FileType = %q, want go", meta.Files[0].FileType)
	}
	if meta.Files[0].Operation != "write" {
		t.Fatalf("File Operation = %q, want write", meta.Files[0].Operation)
	}
}

// TestAnalyzeToolResult_LongStillStored 长结果：原始内容一律落库，不得丢弃
// 回归背景：旧实现超阈值即 stored=false，导致工具返回内容被「丢弃」，
// searchMemory 检索不到、LLM 只能拿到 600 字摘要——用户明确要求不得截断丢弃。
func TestAnalyzeToolResult_LongStillStored(t *testing.T) {
	long := strings.Repeat("x", ToolResultStoreThreshold+100)
	meta := AnalyzeToolResult("read_file", map[string]any{"path": "a/big.ts"}, long, nil)

	if !meta.Stored {
		t.Fatal("超阈值结果也必须 stored=true（原始内容一律落库，可检索）")
	}
	if meta.Truncated {
		t.Fatal("原始内容未被丢弃，truncated 必须为 false")
	}
	if meta.RawSize != ToolResultStoreThreshold+100 {
		t.Fatalf("RawSize = %d, want %d", meta.RawSize, ToolResultStoreThreshold+100)
	}
	if !strings.Contains(meta.Summary, "searchMemory") {
		t.Fatal("摘要必须提示可用 searchMemory 检索")
	}
}

// TestAnalyzeToolResult_Failure 错误：状态应为 failure
func TestAnalyzeToolResult_Failure(t *testing.T) {
	meta := AnalyzeToolResult("read_file", map[string]any{"path": "x.go"}, "", assertErr("permission denied"))
	if meta.Status != "failure" {
		t.Fatalf("Status = %q, want failure", meta.Status)
	}
}

// TestAnalyzeToolResult_Empty 空输出
func TestAnalyzeToolResult_Empty(t *testing.T) {
	meta := AnalyzeToolResult("list_directory", map[string]any{"path": "C:\\tmp"}, "", nil)
	if meta.Status != "empty" {
		t.Fatalf("Status = %q, want empty", meta.Status)
	}
	if !meta.Stored {
		t.Fatal("空结果 rawSize=0，应 stored=true")
	}
}

// TestToolResultMeta_ToContextText 上下文回填格式
func TestToolResultMeta_ToContextText(t *testing.T) {
	meta := AnalyzeToolResult("edit_file_lines", map[string]any{"path": "src/App.vue"}, "ok", nil)
	txt := meta.ToContextText()

	for _, want := range []string{"[tool_result]", "edit_file_lines", "状态:", "操作类型:", "涉及文件:", "App.vue", "原始结果: 已存储"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("ToContextText 缺少 %q，实际:\n%s", want, txt)
		}
	}

	// 长结果：原始内容已落库（可检索），回填上下文仍是紧凑摘要，不整段塞进 prompt
	long := AnalyzeToolResult("read_file", map[string]any{"path": "a.go"}, strings.Repeat("y", ToolResultStoreThreshold+10), nil)
	lt := long.ToContextText()
	if !strings.Contains(lt, "原始结果: 已存储") {
		t.Fatalf("长结果应标记已存储（可检索全文）:\n%s", lt)
	}
	if !strings.Contains(lt, "searchMemory") {
		t.Fatalf("长结果回填必须提示可按需检索全文:\n%s", lt)
	}
	// 上下文文本保持紧凑（这是 prompt 预算控制，与「原始内容不丢弃」不冲突）
	if n := len([]rune(lt)); n > toolResultSummaryMaxChars+400 {
		t.Fatalf("回填上下文过长: %d 字符（上限 %d）", n, toolResultSummaryMaxChars+400)
	}
}

// TestResolveOperationAndFileType 操作类型/文件类型推断
func TestResolveOperationAndFileType(t *testing.T) {
	cases := []struct{ tool, want string }{
		{"read_file", "read"},
		{"write_file", "write"},
		{"edit_file_lines", "edit"},
		{"delete_file", "delete"},
		{"execute_command", "execute"},
		{"searchMemory", "search"},
		{"wait_for", "wait"},
		{"unknown_tool_xyz", "other"},
	}
	for _, c := range cases {
		if got := resolveOperation(c.tool); got != c.want {
			t.Errorf("resolveOperation(%q) = %q, want %q", c.tool, got, c.want)
		}
	}

	types := map[string]string{"a.go": "go", "b.vue": "vue", "c.md": "markdown", "d.unknown": "unknown", "e": "other"}
	for p, want := range types {
		if got := inferFileType(p); got != want {
			t.Errorf("inferFileType(%q) = %q, want %q", p, got, want)
		}
	}
}

// TestShouldUseLLMAnalyzer 短路判定：非必要场景必须走规则层，避免每轮都打模型。
func TestShouldUseLLMAnalyzer(t *testing.T) {
	old := config.ToolResultLLM
	defer func() { config.ToolResultLLM = old }()

	long := strings.Repeat("a", toolResultLLMMinChars+50)

	cases := []struct {
		name     string
		tool     string
		result   string
		enabled  bool
		wantLLM  bool
	}{
		{"think 跳过", "think", long, true, false},
		{"finish_task 跳过", "finish_task", long, true, false},
		{"wait_for 跳过", "wait_for", long, true, false},
		{"空结果跳过", "read_file", "   ", true, false},
		{"短结果无文件跳过", "read_file", "ok", true, false},
		{"开关关闭跳过", "read_file", long, false, false},
		{"长文本走 LLM", "read_file", long, true, true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			config.ToolResultLLM = c.enabled
			base := AnalyzeToolResult(c.tool, map[string]any{}, c.result, nil)
			if got := shouldUseLLMAnalyzer(c.tool, base, c.result); got != c.wantLLM {
				t.Fatalf("shouldUseLLMAnalyzer(%q) = %v, want %v", c.tool, got, c.wantLLM)
			}
		})
	}
}

// TestAnalyzeToolResultWithLLM_Fallback 无 client 时必须降级到规则层，不 panic。
func TestAnalyzeToolResultWithLLM_Fallback(t *testing.T) {
	result := strings.Repeat("x", toolResultLLMMinChars+10)
	meta := AnalyzeToolResultWithLLM(context.Background(), nil, "read_file", map[string]any{"path": "a.go"}, result, nil)
	if meta == nil {
		t.Fatal("降级结果不应为 nil")
	}
	if meta.Analyzer != "rule" {
		t.Fatalf("无 client 时应降级为 rule，实际 %q", meta.Analyzer)
	}
	if !meta.Stored {
		t.Fatal("降级后仍应按阈值判定存储（该结果未超阈值）")
	}
}

// assertErr 测试用错误
func assertErr(msg string) error { return &testError{msg} }

type testError struct{ msg string }

func (e *testError) Error() string { return e.msg }