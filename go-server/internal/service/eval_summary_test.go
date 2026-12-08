package service

import (
	"strings"
	"testing"
)

// TestEvalSummary_WithProjectAndRemark 验证评估文案包含归属与备注
func TestEvalSummary_WithProjectAndRemark(t *testing.T) {
	e := &EvalResult{Project: "AutoX", Remark: "修改集群纳管页面", Reason: "同项目"}
	got := evalSummary(e)
	if got != "归属：AutoX；备注：修改集群纳管页面；原因：同项目" {
		t.Fatalf("unexpected: %s", got)
	}
}

// TestEvalSummary_EmptyProject 无归属时回落为未确定
func TestEvalSummary_EmptyProject(t *testing.T) {
	e := &EvalResult{Remark: "随便看看"}
	got := evalSummary(e)
	if got != "归属：未确定；备注：随便看看" {
		t.Fatalf("unexpected: %s", got)
	}
}

// TestEvalSummary_OnlyReason 仅原因
func TestEvalSummary_OnlyReason(t *testing.T) {
	e := &EvalResult{Project: "bi-agent", Reason: "不同项目"}
	got := evalSummary(e)
	if got != "归属：bi-agent；原因：不同项目" {
		t.Fatalf("unexpected: %s", got)
	}
}

// TestInferProjectFromText 从用户输入提取项目归属
func TestInferProjectFromText(t *testing.T) {
	got := inferProjectFromText("改一下 D:\\code-project\\AutoX 的页面")
	if got == "" {
		t.Fatalf("expect a project, got empty")
	}
	if !strings.Contains(got, "AutoX") && !strings.Contains(got, "code-project") {
		t.Fatalf("unexpected: %s", got)
	}
}

// TestInferProjectFromText_NoPath 无路径时为空
func TestInferProjectFromText_NoPath(t *testing.T) {
	if got := inferProjectFromText("帮我看看这个功能"); got != "" {
		t.Fatalf("unexpected: %s", got)
	}
}

// TestSummarizeRemark 备注取首行且截断
func TestSummarizeRemark(t *testing.T) {
	if got := summarizeRemark("第一行\n第二行"); got != "第一行" {
		t.Fatalf("unexpected: %s", got)
	}
	long := strings.Repeat("字", 100)
	got := summarizeRemark(long)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expect truncated with ellipsis: %s", got)
	}
}

// TestInferProjectFromText_Variants 各种路径写法
func TestInferProjectFromText_Variants(t *testing.T) {
	cases := []string{
		`请看 D:\\code-project\\AutoX`,
		`改"D:\\work\\demo"页面`,
	}
	for _, c := range cases {
		if got := inferProjectFromText(c); got == "" {
			t.Fatalf("no project from %q", c)
		}
	}
}

// TestSummarizeRemark_Multiline 多行取首行
func TestSummarizeRemark_Multiline(t *testing.T) {
	if got := summarizeRemark("  "); got != "" {
		t.Fatalf("unexpected: %q", got)
	}
}

// TestTaskProjectRemark 任务归属/备注读取
func TestTaskProjectRemark(t *testing.T) {
	tm := GetTaskManager()
	const mid int64 = 987654321
	tm.mu.Lock()
	tm.tasks[mid] = &Task{MessageID: mid, ProjectGroup: "D:", Remark: "演示备注"}
	tm.mu.Unlock()
	defer func() { tm.mu.Lock(); delete(tm.tasks, mid); tm.mu.Unlock() }()
	p, r := TaskProjectRemark(mid)
	if p != "D:" || r != "演示备注" {
		t.Fatalf("unexpected: %q/%q", p, r)
	}
	p2, r2 := TaskProjectRemark(111)
	if p2 != "" || r2 != "" {
		t.Fatalf("expect empty for unknown task, got %q/%q", p2, r2)
	}
}
