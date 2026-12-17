package service

import (
	"encoding/json"
	"testing"
)

func TestTryPushStep_EqualsInsteadOfColon(t *testing.T) {
	raw := `{"name"="executeTool","input":{"mcp_tool_name":"read_file","mcp_inputs":{"path":"D:\\code-project\\bi-agent\\backend\\src\\main\\java\\com\\starrocks\\biagent\\agent\\AgentService.java","startLine":140,"endLine":162},"description":"查看"}}`

	var steps []ParsedStep
	errMsg := tryPushStep(raw, &steps)
	if errMsg != "" {
		t.Fatalf("期望解析成功，但失败: %s", errMsg)
	}
	if len(steps) != 1 {
		t.Fatalf("期望 1 个 step，得到 %d", len(steps))
	}
	if steps[0].Name != "executeTool" {
		t.Fatalf("期望 name=executeTool，得到 %q", steps[0].Name)
	}
	tool, _ := steps[0].Input["mcp_tool_name"].(string)
	if tool != "read_file" {
		t.Fatalf("期望 mcp_tool_name=read_file，得到 %q", tool)
	}
}

func TestPreprocessStepJSON_EqualsOnlyOutsideString(t *testing.T) {
	// 字符串内部的等号必须原样保留，只有字符串外部的等号才转成冒号。
	raw := `{"desc"="a=b","name"="x"}`
	fixed := preprocessStepJSON(raw)
	var obj map[string]any
	if err := json.Unmarshal([]byte(fixed), &obj); err != nil {
		t.Fatalf("解析失败: %v, fixed=%s", err, fixed)
	}
	if obj["desc"] != "a=b" {
		t.Fatalf("期望 desc=a=b，得到 %q", obj["desc"])
	}
	if obj["name"] != "x" {
		t.Fatalf("期望 name=x，得到 %q", obj["name"])
	}
}
