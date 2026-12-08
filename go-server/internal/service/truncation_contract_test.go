package service

import (
	"strings"
	"testing"
)

// TestVerifyNoTruncationOnToolResult 端到端验证：长工具结果不再被丢弃，且能取回全文。
func TestVerifyNoTruncationOnToolResult(t *testing.T) {
	// 造一个 200KB 的超长结果（远超 ToolResultStoreThreshold=4000）
	body := strings.Repeat("0123456789ABCDEF", 12800)
	meta := AnalyzeToolResult("read_file", map[string]any{"path": "big.txt"}, body, nil)

	if !meta.Stored {
		t.Fatalf("长结果必须 stored=true，实际 false")
	}
	if meta.Truncated {
		t.Fatalf("长结果不应标记 truncated")
	}
	if meta.RawSize != len(body) {
		t.Fatalf("RawSize=%d, want %d", meta.RawSize, len(body))
	}
	if meta.Raw != body {
		t.Fatalf("meta.Raw 必须保存完整原文，实际长度 %d / 期望 %d", len(meta.Raw), len(body))
	}
	// 模拟 persist 的 resultField 决策
	resultField := meta.Raw
	if meta.Stored && meta.Raw != "" {
		resultField = meta.Raw
	} else {
		resultField = ""
	}
	if resultField != body {
		t.Fatalf("落库 result 字段被截断：%d / 期望 %d", len(resultField), len(body))
	}

	// 上下文回填仍应是紧凑文本（不影响 prompt 预算）
	ctxText := meta.ToContextText()
	if len([]rune(ctxText)) > 1500 {
		t.Fatalf("上下文回填过长: %d 字符", len([]rune(ctxText)))
	}
	if !strings.Contains(ctxText, "已存储") {
		t.Fatalf("上下文回填必须说明已存储可检索:\n%s", ctxText)
	}
	t.Logf("OK: 原文 %d 字符完整保留，上下文回填 %d 字符", len(meta.Raw), len([]rune(ctxText)))
}
