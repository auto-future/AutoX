package service

import (
	"strings"
	"testing"
)

// TestParseToonStep_MultilineQuotedString 测试双引号字符串内直接写真实换行（跨行字符串）。
// LLM 常在双引号字符串内直接写真实换行（而非转义），修复前只解析到首行，output 被截断。
func TestParseToonStep_MultilineQuotedString(t *testing.T) {
	raw := `name: finish_task
input:
  output: "第一行
第二行
第三行"
`
	items, err := ParseToonStep(raw)
	if err != nil {
		t.Fatalf(`解析失败: %v`, err)
	}
	if len(items) != 1 {
		t.Fatalf(`期望 1 个 step，得到 %d`, len(items))
	}
	input := items[0][`input`].(map[string]any)
	out := input[`output`].(string)
	if !strings.Contains(out, `第一行`) || !strings.Contains(out, `第二行`) || !strings.Contains(out, `第三行`) {
		t.Fatalf(`多行内容丢失: %q`, out)
	}
}
