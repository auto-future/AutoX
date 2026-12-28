package service

import (
    "fmt"
    "testing"
)

func TestMdProbe2(t *testing.T) {
    // TOON 规范多行文本：content 使用 \n 转义的引号字符串
    raw := "```step\nname: executeTool\ninput:\n  mcp_tool_name: write_file\n  mcp_inputs:\n    path: /tmp/a.txt\n    content: \"line1\\nline2\"\n```"
    steps, errs := parseStepsFromMarkdown(raw)
    fmt.Printf("errs=%v len=%d\n", errs, len(steps))
    if len(steps) > 0 {
        in, _ := steps[0].Input["mcp_inputs"].(map[string]any)
        fmt.Printf("CONTENT=%q\n", in["content"])
        if in["content"] != "line1\nline2" {
            t.Fatalf("期望 content=line1\\nline2，得到 %q", in["content"])
        }
    }
}