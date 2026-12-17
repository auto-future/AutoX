package service

import (
	"encoding/json"
	"strings"
	"testing"
)

// 复现用户报错：think 的 thought 字段里含真实换行（未转义的 \n），
// 标准 json.Unmarshal 会报 invalid character '\n' in string literal。
func TestTryPushStep_RawNewlineInsideString(t *testing.T) {
	// 注意这里 raw 中包含真正的换行符（Go 字符串里的 \n 会变成真实换行）。
	raw := "{\"name\":\"think\",\"input\":{\"thought\":\"修改已完成\n还需要优化\n继续\"}}"

	var steps []ParsedStep
	if errMsg := tryPushStep(raw, &steps); errMsg != "" {
		t.Fatalf("tryPushStep failed: %s", errMsg)
	}
	if len(steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(steps))
	}
	if steps[0].Name != "think" {
		t.Fatalf("name = %q, want think", steps[0].Name)
	}
	thought, _ := steps[0].Input["thought"].(string)
	if thought != "修改已完成\n还需要优化\n继续" {
		t.Fatalf("thought = %q, 换行未被正确保留", thought)
	}
}

// 裸回车符 \r 也要能转义。
func TestTryPushStep_RawCarriageReturnInsideString(t *testing.T) {
	raw := "{\"name\":\"finish_task\",\"input\":{\"output\":\"a\rb\"}}"
	var steps []ParsedStep
	if errMsg := tryPushStep(raw, &steps); errMsg != "" {
		t.Fatalf("tryPushStep failed: %s", errMsg)
	}
	out, _ := steps[0].Input["output"].(string)
	if out != "a\rb" {
		t.Fatalf("output = %q, 回车未被正确保留", out)
	}
}

// 裸制表符 \t 也要能转义。
func TestTryPushStep_RawTabInsideString(t *testing.T) {
	raw := "{\"name\":\"think\",\"input\":{\"thought\":\"a\tb\"}}"
	var steps []ParsedStep
	if errMsg := tryPushStep(raw, &steps); errMsg != "" {
		t.Fatalf("tryPushStep failed: %s", errMsg)
	}
	thought, _ := steps[0].Input["thought"].(string)
	if thought != "a\tb" {
		t.Fatalf("thought = %q, 制表符未被正确保留", thought)
	}
}

// 已经正确转义（\n 作为两个字符）的合法 JSON 不受影响。
func TestTryPushStep_AlreadyEscapedJSON_Unchanged(t *testing.T) {
	raw := `{"name":"think","input":{"thought":"a\nb"}}`
	var steps []ParsedStep
	if errMsg := tryPushStep(raw, &steps); errMsg != "" {
		t.Fatalf("tryPushStep failed: %s", errMsg)
	}
	thought, _ := steps[0].Input["thought"].(string)
	if thought != "a\nb" {
		t.Fatalf("thought = %q, 合法转义被破坏", thought)
	}
}

// 中文字符不得被破坏。
func TestPreprocessStepJSON_ChineseUnchanged(t *testing.T) {
	raw := `{"name":"think","input":{"thought":"修改已完成，需要优化"}}`
	fixed := preprocessStepJSON(raw)
	if !strings.Contains(fixed, "修改已完成，需要优化") {
		t.Fatalf("中文被破坏: %q", fixed)
	}
	var obj map[string]any
	// 这里用标准库验证 fixed 是合法 JSON。
	if err := json.Unmarshal([]byte(fixed), &obj); err != nil {
		t.Fatalf("preprocess 后仍非法: %v", err)
	}
}

// 字符串外部的结构空白（对象键之间的空格）不受影响。
func TestPreprocessStepJSON_StructuralWhitespaceKept(t *testing.T) {
	raw := "{\n  \"name\" : \"think\" , \"input\" : { \"thought\" : \"x\" }\n}"
	fixed := preprocessStepJSON(raw)
	if !strings.Contains(fixed, "\n  ") {
		t.Fatalf("结构空白被破坏: %q", fixed)
	}
	if strings.Contains(fixed, "\\n  ") {
		t.Fatalf("结构空白被误转义: %q", fixed)
	}
}
