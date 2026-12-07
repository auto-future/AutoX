package dao

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestToolResultPersistAndSearch 验证 tool_result step 的端到端链路：
// 结构化元信息 → execution_logs.result_* 列 → searchMemory 检索命中。
func TestToolResultPersistAndSearch(t *testing.T) {
	resetLogs(t)

	if err := CreateSession("sess-tr"); err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	msgContent := "工具结果测试"
	msgID, err := CreateMessage("sess-tr", "user", &msgContent)
	if err != nil {
		t.Fatalf("创建消息失败: %v", err)
	}

	keywords, _ := json.Marshal([]string{"candidate_compressor", "tri_recall_curve"})
	files, _ := json.Marshal([]map[string]string{
		{"path": "src/views/AiChat.vue", "fileType": "vue", "operation": "edit"},
	})
	meta, _ := json.Marshal(map[string]any{
		"status": "success", "operation": "edit", "hasFiles": true,
		"fileTypes": []string{"vue"}, "rawSize": 120, "truncated": false, "analyzer": "rule",
	})

	stored := false
	_, err = CreateExecutionLog(ExecutionLogParams{
		SessionID:      "sess-tr",
		MessageID:      msgID,
		EventType:      "tool_result",
		Round:          1,
		ToolName:       "edit_file_lines",
		Result:         "", // stored=false 时原始结果必须为空
		ResultStored:   &stored,
		ResultSummary:  "为 AiChat.vue 的步骤面板增加自动滚动到底部的能力",
		ResultKeywords: string(keywords),
		ResultFiles:    string(files),
		ResultMeta:     string(meta),
	})
	if err != nil {
		t.Fatalf("写入 tool_result 日志失败: %v", err)
	}

	// 1. 按摘要关键词检索
	hits, err := SearchExecutionLogsBySession("自动滚动到底部", "sess-tr", 8, 0, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("应通过摘要命中 tool_result 步骤")
	}
	if hits[0].EventType != "tool_result" {
		t.Fatalf("Top1 事件类型 = %q, want tool_result", hits[0].EventType)
	}

	// 2. 按关键词检索
	hits2, err := SearchExecutionLogsBySession("candidate_compressor", "sess-tr", 8, 0, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(hits2) == 0 {
		t.Fatal("应通过 result_keywords 命中 tool_result 步骤")
	}

	// 3. 按文件路径检索（result_files 参与检索文本）
	hits3, err := SearchExecutionLogsBySession("AiChat.vue", "sess-tr", 8, 0, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(hits3) == 0 {
		t.Fatal("应通过 result_files 命中 tool_result 步骤")
	}

	// 4. 结构化列回读完整（ExecutionLogRow 的 result_* 是 any，需归一化为字符串）
	log, err := GetExecutionLogByID(hits[0].ID)
	if err != nil {
		t.Fatalf("回读日志失败: %v", err)
	}
	toStr := func(v any) string {
		if s, ok := v.(string); ok {
			return s
		}
		return ""
	}
	if storedVal, ok := log.ResultStored.(bool); !ok || storedVal {
		t.Errorf("result_stored 应为 false，实际 %v", log.ResultStored)
	}
	if got := toStr(log.ResultSummary); !strings.Contains(got, "自动滚动") {
		t.Errorf("result_summary 未回读正确: %q", got)
	}
	if got := toStr(log.ResultKeywords); !strings.Contains(got, "candidate_compressor") {
		t.Errorf("result_keywords 未回读正确: %q", got)
	}
	if got := toStr(log.ResultFiles); !strings.Contains(got, "AiChat.vue") {
		t.Errorf("result_files 未回读正确: %q", got)
	}
	if got := toStr(log.ResultMeta); !strings.Contains(got, "\"operation\":\"edit\"") {
		t.Errorf("result_meta 未回读正确: %q", got)
	}
}
