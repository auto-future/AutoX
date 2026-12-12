package dao

import (
	"testing"
)

// TestGetIncompleteAssistantMessage 验证恢复执行复用未完成助手消息的判断逻辑。
//
// 覆盖场景：
//  1. 无助手消息 → 返回 0（首次执行，应新建）
//  2. 有助手消息但无终止事件 → 返回该助手消息 ID（恢复执行，应复用）
//  3. 有助手消息且已有 done → 返回 0（已结束，应新建）
//  4. 有助手消息且已有 stopped → 返回 0（用户已停止，应新建）
func TestGetIncompleteAssistantMessage(t *testing.T) {
	resetLogs(t)

	const sess = "sess-incomplete"
	if err := CreateSession(sess); err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}

	userContent := "帮我分析项目"
	userID, err := CreateMessage(sess, "user", &userContent)
	if err != nil {
		t.Fatalf("创建用户消息失败: %v", err)
	}

	// 场景 1：还没有助手消息
	if got := GetIncompleteAssistantMessage(sess, userID); got != 0 {
		t.Fatalf("无助手消息时应返回 0，实际 %d", got)
	}

	// 创建助手消息（parent = userID）
	empty := ""
	assistantID, err := CreateMessageWithParent(sess, "assistant", &empty, userID)
	if err != nil {
		t.Fatalf("创建助手消息失败: %v", err)
	}

	// 场景 2：助手消息存在但无任何终止事件 → 应复用
	if _, err := CreateExecutionLog(ExecutionLogParams{
		SessionID: sess, MessageID: assistantID, EventType: "think", Round: 1, Content: "正在思考",
	}); err != nil {
		t.Fatalf("写入 think 日志失败: %v", err)
	}
	if got := GetIncompleteAssistantMessage(sess, userID); got != assistantID {
		t.Fatalf("未完成助手消息应复用 %d，实际 %d", assistantID, got)
	}

	// 场景 3：写入 done → 应返回 0
	if _, err := CreateExecutionLog(ExecutionLogParams{
		SessionID: sess, MessageID: assistantID, EventType: "done", Round: 1, Content: "完成",
	}); err != nil {
		t.Fatalf("写入 done 日志失败: %v", err)
	}
	if got := GetIncompleteAssistantMessage(sess, userID); got != 0 {
		t.Fatalf("已有 done 时应返回 0，实际 %d", got)
	}
}

// TestGetIncompleteAssistantMessage_Stopped 验证 stopped 场景不复用。
func TestGetIncompleteAssistantMessage_Stopped(t *testing.T) {
	resetLogs(t)

	const sess = "sess-incomplete-stopped"
	if err := CreateSession(sess); err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	userContent := "停止测试"
	userID, err := CreateMessage(sess, "user", &userContent)
	if err != nil {
		t.Fatalf("创建用户消息失败: %v", err)
	}
	empty := ""
	assistantID, err := CreateMessageWithParent(sess, "assistant", &empty, userID)
	if err != nil {
		t.Fatalf("创建助手消息失败: %v", err)
	}
	if _, err := CreateExecutionLog(ExecutionLogParams{
		SessionID: sess, MessageID: assistantID, EventType: "think", Round: 1, Content: "执行中",
	}); err != nil {
		t.Fatalf("写入 think 日志失败: %v", err)
	}
	if _, err := CreateExecutionLog(ExecutionLogParams{
		SessionID: sess, MessageID: assistantID, EventType: "stopped", Round: 1, Content: "已停止",
	}); err != nil {
		t.Fatalf("写入 stopped 日志失败: %v", err)
	}
	if got := GetIncompleteAssistantMessage(sess, userID); got != 0 {
		t.Fatalf("已有 stopped 时应返回 0，实际 %d", got)
	}
}
