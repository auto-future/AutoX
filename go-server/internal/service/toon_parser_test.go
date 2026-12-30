package service

import (
	"github.com/toon-format/toon-go"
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
	input, ok := items[0]["input"].(map[string]any)
	if !ok {
		t.Fatalf("input 不是对象: %T", items[0]["input"])
	}
	if input["mcp_tool_name"] != "read_file" {
		t.Fatalf("期望 mcp_tool_name=read_file，得到 %q", input["mcp_tool_name"])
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
// toon-go 将数字解析为 float64、布尔为 bool。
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
	if v, ok := input["retry"].(float64); !ok || v != 3 {
		t.Fatalf("retry 类型被破坏: %#v (%T)", input["retry"], input["retry"])
	}
	if v, ok := input["done"].(bool); !ok || v != false {
		t.Fatalf("done 类型被破坏: %#v (%T)", input["done"], input["done"])
	}
}

// 直接校验官方 toon-go 解析器对标准单 step 的返回类型，
// 确保 ParseToonStep 的类型断言与库实现一致。
func TestToonGo_DecodeTypeContract(t *testing.T) {
	v, err := toon.DecodeString("name: think\ninput:\n  thought: x\n")
	if err != nil {
		t.Fatalf("toon-go 解析失败: %v", err)
	}
	if _, ok := v.(map[string]any); !ok {
		t.Fatalf("期望 map[string]any，实际 %T", v)
	}
}
