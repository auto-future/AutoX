package tools

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestRenderPage_Basic 验证分页切片、页码标注与页脚元信息。
func TestRenderPage_Basic(t *testing.T) {
	items := []searchItem{
		{Scope: "chat", Header: "A", Body: "body-a"},
		{Scope: "chat", Header: "B", Body: "body-b"},
		{Scope: "chat", Header: "C", Body: "body-c"},
	}

	page1 := renderPage(items, 0, 2, "chat", "q")
	if !strings.Contains(page1, "总数: 3") {
		t.Fatalf("页脚应包含总数 3，实际:\n%s", page1)
	}
	if !strings.Contains(page1, "[1] A") || !strings.Contains(page1, "[2] B") {
		t.Fatalf("第 1 页应返回 A/B，实际:\n%s", page1)
	}
	if strings.Contains(page1, "[3] C") {
		t.Fatalf("第 1 页不应包含 C，实际:\n%s", page1)
	}
	if !strings.Contains(page1, "offset=2") {
		t.Fatalf("第 1 页应提示下一页 offset=2，实际:\n%s", page1)
	}

	page2 := renderPage(items, 2, 2, "chat", "q")
	if !strings.Contains(page2, "[3] C") {
		t.Fatalf("第 2 页应返回 C，实际:\n%s", page2)
	}
	if !strings.Contains(page2, "已返回全部结果") {
		t.Fatalf("最后一页应提示已返回全部，实际:\n%s", page2)
	}
}

// TestRenderPage_NoTruncation 验证内容零截断：
// 超长正文（200KB）在分页后依然完整输出，不出现任何「省略/丢弃」字样。
func TestRenderPage_NoTruncation(t *testing.T) {
	longBody := strings.Repeat("x", 200000)
	items := []searchItem{{Scope: "chat", Header: "LONG", Body: longBody}}

	out := renderPage(items, 0, 10, "chat", "q")
	if !strings.Contains(out, longBody) {
		t.Fatalf("正文被截断：期望包含完整 %d 字符，实际输出 %d 字符",
			utf8.RuneCountInString(longBody), utf8.RuneCountInString(out))
	}
	for _, marker := range []string{"已丢弃", "未存储", "截断", "省略"} {
		if strings.Contains(out, marker) {
			t.Fatalf("输出中不应出现截断标记 %q", marker)
		}
	}
}

// TestRenderPage_OffsetOutOfRange 验证 offset 超出范围时给出明确提示而非空串。
func TestRenderPage_OffsetOutOfRange(t *testing.T) {
	items := []searchItem{{Scope: "chat", Header: "A"}}
	out := renderPage(items, 5, 10, "chat", "q")
	if !strings.Contains(out, "已全部取完") {
		t.Fatalf("offset 越界应提示已取完，实际:\n%s", out)
	}
}

// TestRenderPage_PageSizeBound 验证单页输出体量受 limit 控制，
// 即「靠分页控制体量」而非「靠截断」。
func TestRenderPage_PageSizeBound(t *testing.T) {
	items := make([]searchItem, 0, 100)
	for i := 0; i < 100; i++ {
		items = append(items, searchItem{
			Scope:  "chat",
			Header: fmt.Sprintf("item-%d", i),
			Body:   strings.Repeat("y", 1000),
		})
	}

	onePage := renderPage(items, 0, 5, "chat", "q")
	allAtOnce := renderPage(items, 0, 100, "chat", "q")

	if utf8.RuneCountInString(onePage) >= utf8.RuneCountInString(allAtOnce) {
		t.Fatalf("limit=5 的输出应当显著小于 limit=100（实际 %d vs %d）",
			utf8.RuneCountInString(onePage), utf8.RuneCountInString(allAtOnce))
	}
	if !strings.Contains(onePage, "还有 95 条未返回") {
		t.Fatalf("应提示还有 95 条未返回，实际:\n%s", onePage)
	}
}

// TestHandleSearchMemory_ParamValidation 验证参数校验与未知 scope 提示（不依赖 DB）。
func TestHandleSearchMemory_ParamValidation(t *testing.T) {
	out, err := handleSearchMemory(map[string]any{}, "s1")
	if err != nil {
		t.Fatalf("不应返回 error: %v", err)
	}
	if !strings.Contains(out, "缺少必填参数") {
		t.Fatalf("空 query 应提示缺少参数，实际: %s", out)
	}

	out, err = handleSearchMemory(map[string]any{"query": "x", "scope": "unknown"}, "s1")
	if err != nil {
		t.Fatalf("不应返回 error: %v", err)
	}
	if !strings.Contains(out, "未知的搜索范围") {
		t.Fatalf("未知 scope 应被拒绝，实际: %s", out)
	}
}

// TestSearchLimitConstants 验证分页默认/上限常量符合约定。
func TestSearchLimitConstants(t *testing.T) {
	if defaultSearchLimit != 10 {
		t.Fatalf("defaultSearchLimit 期望 10，实际 %d", defaultSearchLimit)
	}
	if maxSearchLimit != 100 {
		t.Fatalf("maxSearchLimit 期望 100，实际 %d", maxSearchLimit)
	}
	if searchCandidatePad <= 0 {
		t.Fatalf("searchCandidatePad 必须为正，实际 %d", searchCandidatePad)
	}
}
