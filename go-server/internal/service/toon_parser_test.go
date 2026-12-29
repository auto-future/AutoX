package service

import (
	"strings"
	"testing"
)

// 测试基础 TOON 格式解析：name: value 的形式（使用空格缩进）
func TestParseToonStep_BasicToon(t *testing.T) {
	raw := `
name: think
input:
  thought: 这是思考内容
`
	items, err := ParseToonStep(raw)
	if err != nil {
		t.Fatalf("ParseToonStep 失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("期望 1 个 step，得到 %d", len(items))
	}
	if items[0]["name"] != "think" {
		t.Fatalf("期望 name=think，得到 %q", items[0]["name"])
	}
}

// 测试含多级嵌套 input 的 TOON 单 step（executeTool 场景，使用空格缩进）
func TestParseToonStep_NestedInput(t *testing.T) {
	raw := `
name: executeTool
input:
  mcp_tool_name: read_file
  mcp_inputs:
    path: D:\\code-project\\test.go
    description: 测试
`
	items, err := ParseToonStep(raw)
	if err != nil {
		t.Fatalf("ParseToonStep 失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("期望 1 个 step，得到 %d", len(items))
	}
	tool, ok := items[0]["input"].(map[string]any)
	if !ok {
		t.Fatalf("input 不是对象: %T", items[0]["input"])
	}
	if tool["mcp_tool_name"] != "read_file" {
		t.Fatalf("期望 mcp_tool_name=read_file，得到 %q", tool["mcp_tool_name"])
	}
}

// 测试 JSON 花括号格式正确降级（ParseToonStep 应识别错误并触发 JSON 降级）
func TestParseToonStep_JSONFormatRejected(t *testing.T) {
	raw := `{"name":"think","input":{"thought":"测试"}}`
	items, err := ParseToonStep(raw)
	if err == nil {
		t.Fatalf("期望返回错误以便降级到 JSON，但得到了 %d 个 item", len(items))
	}
}

// 测试 tryPushStep 对 TOON 格式的支持（完整链路，使用空格缩进）
func TestTryPushStep_ToonFormat(t *testing.T) {
	raw := `
name: think
input:
  thought: 这是一个思考
`
	var steps []ParsedStep
	errMsg := tryPushStep(raw, &steps)
	if errMsg != "" {
		t.Fatalf("期望解析成功，但失败: %s", errMsg)
	}
	if len(steps) != 1 {
		t.Fatalf("期望 1 个 step，得到 %d", len(steps))
	}
	if steps[0].Name != "think" {
		t.Fatalf("期望 name=think，得到 %q", steps[0].Name)
	}
}

// 测试 tryPushStep 对 JSON 格式仍兼容（不回归）
func TestTryPushStep_JSONStillCompatible(t *testing.T) {
	raw := `{"name":"think","input":{"thought":"测试"}}`
	var steps []ParsedStep
	errMsg := tryPushStep(raw, &steps)
	if errMsg != "" {
		t.Fatalf("期望 JSON 解析成功，但失败: %s", errMsg)
	}
	if len(steps) != 1 {
		t.Fatalf("期望 1 个 step，得到 %d", len(steps))
	}
	if steps[0].Name != "think" {
		t.Fatalf("期望 name=think，得到 %q", steps[0].Name)
	}
}

// 测试 tryPushStep 对 JSON 等号格式（preprocess 修复）仍兼容
func TestTryPushStep_JSONEqualsStillCompatible(t *testing.T) {
	raw := `{"name"="think","input":{"thought":"测试"}}`
	var steps []ParsedStep
	errMsg := tryPushStep(raw, &steps)
	if errMsg != "" {
		t.Fatalf("期望 JSON 等号格式解析成功，但失败: %s", errMsg)
	}
	if len(steps) != 1 {
		t.Fatalf("期望 1 个 step，得到 %d", len(steps))
	}
	if steps[0].Name != "think" {
		t.Fatalf("期望 name=think，得到 %q", steps[0].Name)
	}
}

// 测试 TOON 多行文本（\n 转义引号字符串）解析——write_file 的 content 参数场景
func TestParseToonStep_MultilineString(t *testing.T) {
	raw := `
name: executeTool
input:
  mcp_tool_name: write_file
  mcp_inputs:
    path: D:\\test\\a.txt
    content: "第一行\n第二行"
`
	items, err := ParseToonStep(raw)
	if err != nil {
		t.Fatalf("ParseToonStep 失败: %v", err)
	}
	input := items[0]["input"].(map[string]any)
	mcpInputs := input["mcp_inputs"].(map[string]any)
	content := mcpInputs["content"].(string)
	if content != "第一行\n第二行" {
		t.Fatalf("期望 content=第一行\\n第二行，得到 %q", content)
	}
}

// 测试 finish_task 的 output 使用 YAML 块标量 `|` 语法（本次修复的核心场景）。
// 修复前：output 只会被解析成字面量 "|"，正文全部丢失（前端只显示一个竖线）。
func TestParseToonStep_BlockScalarOutput(t *testing.T) {
	raw := "name: finish_task\n" +
		"input:\n" +
		"  output: |\n" +
		"    ## 检查结果报告\n" +
		"\n" +
		"    ### 一、改造情况\n" +
		"\n" +
		"    ```java\n" +
		"    some code\n" +
		"    ```\n" +
		"\n" +
		"    结束。\n"
	items, err := ParseToonStep(raw)
	if err != nil {
		t.Fatalf("ParseToonStep 失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("期望 1 个 step，得到 %d", len(items))
	}
	input := items[0]["input"].(map[string]any)
	out, ok := input["output"].(string)
	if !ok {
		t.Fatalf("output 不是字符串: %T", input["output"])
	}
	if out == "|" {
		t.Fatalf("output 仍被解析成字面量 '|'，块标量正文丢失")
	}
	if !strings.Contains(out, "检查结果报告") {
		t.Fatalf("output 缺少正文首行，实际: %q", out)
	}
	if !strings.Contains(out, "```java") {
		t.Fatalf("output 缺少内嵌代码块，实际: %q", out)
	}
	if !strings.Contains(out, "结束。") {
		t.Fatalf("output 缺少正文末尾，实际: %q", out)
	}
}

// 测试流式累积器：finish_task 的块标量 output 中含有缩进的 ``` 代码块时，
// fence 不应被提前关闭（否则 output 会被截断）。
func TestStreamStep_BlockScalarWithInnerFence(t *testing.T) {
	var got []ParsedStep
	var parseErrs []string
	acc := NewStreamStepAccumulatorWithParseError(
		func(s ParsedStep) { got = append(got, s) },
		func(text string) {},
		func(e string) { parseErrs = append(parseErrs, e) },
	)

	content := "```step\n" +
		"name: finish_task\n" +
		"input:\n" +
		"  output: |\n" +
		"    第一段\n" +
		"\n" +
		"    ```java\n" +
		"    code here\n" +
		"    ```\n" +
		"\n" +
		"    最后一段\n" +
		"```\n"
	// 逐字符喂入，模拟流式 chunk 拆分。
	for _, ch := range content {
		acc.Feed(string(ch))
	}
	acc.Flush()

	if len(parseErrs) > 0 {
		t.Fatalf("解析报错: %v", parseErrs)
	}
	if len(got) != 1 {
		t.Fatalf("期望 1 个 step，得到 %d", len(got))
	}
	out, _ := got[0].Input["output"].(string)
	if !strings.Contains(out, "第一段") || !strings.Contains(out, "最后一段") {
		t.Fatalf("output 被截断，实际: %q", out)
	}
	if !strings.Contains(out, "```java") {
		t.Fatalf("output 缺少内嵌代码块，实际: %q", out)
	}
}

// 测试 think 的 thought 裸值多行续写（不带引号、不带块标量）——
// LLM 常在 thought 后直接换行续写多行思考，修复前只有首行被保留、其余行丢失。
func TestParseToonStep_ThinkMultilineBareThought(t *testing.T) {
	raw := "name: think\n" +
		"input:\n" +
		"  thought: 这是第一行思考\n" +
		"  这是第二行思考\n" +
		"  还有第三行\n"
	items, err := ParseToonStep(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	input := items[0]["input"].(map[string]any)
	thought, ok := input["thought"].(string)
	if !ok {
		t.Fatalf("thought 不是字符串: %T", input["thought"])
	}
	if !strings.Contains(thought, "这是第一行思考") ||
		!strings.Contains(thought, "这是第二行思考") ||
		!strings.Contains(thought, "还有第三行") {
		t.Fatalf("thought 多行内容丢失: %q", thought)
	}
}

// 测试裸值单行后紧跟新 key 时不被误合并（有冒号的行是新 key）。
func TestParseToonStep_ThinkBareValueNotSwallowNextKey(t *testing.T) {
	raw := "name: executeTool\n" +
		"input:\n" +
		"  mcp_tool_name: read_file\n" +
		"  mcp_inputs:\n" +
		"    path: D:\\test.go\n"
	items, err := ParseToonStep(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	input := items[0]["input"].(map[string]any)
	if input["mcp_tool_name"] != "read_file" {
		t.Fatalf("mcp_tool_name 被破坏: %#v", input["mcp_tool_name"])
	}
	mcpInputs, ok := input["mcp_inputs"].(map[string]any)
	if !ok {
		t.Fatalf("mcp_inputs 不是对象: %T", input["mcp_inputs"])
	}
	if mcpInputs["path"] != "D:\\test.go" {
		t.Fatalf("path 被破坏: %#v", mcpInputs["path"])
	}
}

// 测试单行裸值时类型推断不被破坏（数字仍是数字、布尔仍是布尔）。
func TestParseToonStep_BareScalarTypePreserved(t *testing.T) {
	raw := "name: think\n" +
		"input:\n" +
		"  retry: 3\n" +
		"  done: false\n"
	items, err := ParseToonStep(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	input := items[0]["input"].(map[string]any)
	if v, ok := input["retry"].(int64); !ok || v != 3 {
		t.Fatalf("retry 类型被破坏: %#v (%T)", input["retry"], input["retry"])
	}
	if v, ok := input["done"].(bool); !ok || v != false {
		t.Fatalf("done 类型被破坏: %#v (%T)", input["done"], input["done"])
	}
}
