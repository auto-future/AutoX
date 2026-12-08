package tools

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

// execute_command 的 schema 中 background 必须是可选参数（非 required）。
// 历史问题：Background 字段 json tag 未加 omitempty，导致被判定为必填，
// 调用方不传时容易引发困惑。
func TestExecuteCommandInputSchemaRequired(t *testing.T) {
	schema, err := jsonschema.ForType(
		reflect.TypeOf(ExecuteCommandInput{}),
		&jsonschema.ForOptions{IgnoreInvalidTypes: true},
	)
	if err != nil {
		t.Fatalf("schema 推断失败: %v", err)
	}

	required := map[string]bool{}
	for _, r := range schema.Required {
		required[r] = true
	}

	if !required["command"] {
		t.Errorf("command 应为必填，实际 required=%v", schema.Required)
	}
	if required["background"] {
		t.Errorf("background 应为可选（不应出现在 required 中），实际 required=%v", schema.Required)
	}
	if required["timeout"] {
		t.Errorf("timeout 应为可选，实际 required=%v", schema.Required)
	}
	if required["cwd"] {
		t.Errorf("cwd 应为可选，实际 required=%v", schema.Required)
	}

	if prop, ok := schema.Properties["timeout"]; ok {
		if !strings.Contains(prop.Description, "毫秒") {
			t.Errorf("timeout 描述应明确单位毫秒，实际=%q", prop.Description)
		}
	}
}

// 极小的 timeout（毫秒）必然导致超时，且错误文案应回显实际超时值，
// 便于调用方发现「把秒当毫秒传」的误用。
func TestExecuteCommandTimeoutMessageIncludesValue(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过")
	}
	out, err := ExecuteCommand("echo probe", "", 1)
	if err != nil {
		t.Fatalf("ExecuteCommand 不应返回 Go error，实际: %v", err)
	}
	if !strings.Contains(out, "超时") {
		t.Fatalf("timeout=1ms 应返回超时提示，实际输出: %q", out)
	}
	if !strings.Contains(out, "timeout=1ms") {
		t.Errorf("超时文案应回显实际超时值 timeout=1ms，实际输出: %q", out)
	}
}

// background 缺省（零值 false）必须走前台执行路径并返回输出。
func TestHandleExecuteCommandDefaultForeground(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过")
	}
	out, err := handleExecuteCommand(ExecuteCommandInput{Command: "echo hello"})
	if err != nil {
		t.Fatalf("handler 返回 error: %v", err)
	}
	if !strings.Contains(strings.ToLower(out), "hello") {
		t.Errorf("前台执行应返回命令输出，实际: %q", out)
	}
}
