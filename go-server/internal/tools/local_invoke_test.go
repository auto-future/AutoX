package tools

import (
	"runtime"
	"strings"
	"testing"
)

// TestLocalToolRegistryCoverage 校验所有内置工具都注册了进程内直连通道。
// 这是「关键工具不依赖 MCP」的基础保证：注册了才能直连。
func TestLocalToolRegistryCoverage(t *testing.T) {
	if len(mcpToolRegistry) == 0 {
		t.Fatal("内置工具注册表为空，init 未生效")
	}
	for _, e := range mcpToolRegistry {
		if e.localFn == nil {
			t.Errorf("工具 %q (group=%s) 缺少进程内直连函数", e.name, e.group)
		}
		if _, ok := localToolRegistry[e.name]; !ok {
			t.Errorf("工具 %q 未注册到 localToolRegistry", e.name)
		}
	}
}

// TestKeyToolsAreLocal 关键工具必须支持进程内直连（非 MCP）。
func TestKeyToolsAreLocal(t *testing.T) {
	keyTools := []string{
		"execute_command",
		"read_file",
		"write_file",
		"list_directory",
		"edit_file_lines",
		"find_files",
		"file_info",
		"delete_file",
	}
	for _, name := range keyTools {
		if !HasLocalTool(name) {
			t.Errorf("关键工具 %q 未注册进程内直连通道", name)
		}
	}
}

// TestInvokeLocalToolExecuteCommand 验证 execute_command 可完全绕开 MCP 执行。
func TestInvokeLocalToolExecuteCommand(t *testing.T) {
	cmd := "echo acm-local-direct"
	if runtime.GOOS == "windows" {
		cmd = "Write-Output acm-local-direct"
	}
	out, found, err := InvokeLocalTool("execute_command", map[string]any{
		"command": cmd,
		"timeout": float64(20000), // 模拟 JSON 反序列化后的 float64
	})
	if !found {
		t.Fatal("execute_command 未在本地直连注册表中")
	}
	if err != nil {
		t.Fatalf("直连执行报错: %v", err)
	}
	if !strings.Contains(out, "acm-local-direct") {
		t.Fatalf("输出未包含预期文本，实际输出: %q", out)
	}
}

// TestInvokeLocalToolUnknown 未知工具应返回 found=false 而不是报错。
func TestInvokeLocalToolUnknown(t *testing.T) {
	out, found, err := InvokeLocalTool("definitely_not_a_tool", map[string]any{})
	if found {
		t.Fatal("未知工具不应被判定为已找到")
	}
	if err != nil {
		t.Fatalf("未知工具不应返回错误: %v", err)
	}
	if out != "" {
		t.Fatalf("未知工具应返回空结果，实际: %q", out)
	}
}

// TestLocalToolMetas 元信息导出应完整（用于 MCP 不可用时的工具发现降级）。
func TestLocalToolMetas(t *testing.T) {
	metas := LocalToolMetas()
	if len(metas) != len(mcpToolRegistry) {
		t.Fatalf("元信息条目数 %d != 注册表条目数 %d", len(metas), len(mcpToolRegistry))
	}
	for _, m := range metas {
		if m.Name == "" {
			t.Error("存在空工具名")
		}
		if m.Description == "" {
			t.Errorf("工具 %q 缺少描述（会影响工具发现语义检索）", m.Name)
		}
	}
}
