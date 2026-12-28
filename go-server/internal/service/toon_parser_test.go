package service

import (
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