package dao

import (
	"testing"
)

// TestGetExecutionLogsByMessage_MergeFragments verifies logs from multiple assistant
// fragments sharing the same parent user message are merged and ordered by id.
func TestGetExecutionLogsByMessage_MergeFragments(t *testing.T) {
	resetLogs(t)
	const sess = "sess-merge-logs"
	if err := CreateSession(sess); err != nil {
		t.Fatalf("create session: %v", err)
	}
	uc := "hi"
	userID, err := CreateMessage(sess, "user", &uc)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	empty := ""
	// two assistant fragments under the same parent (simulating historical crash fragments)
	a1, err := CreateMessageWithParent(sess, "assistant", &empty, userID)
	if err != nil {
		t.Fatalf("create a1: %v", err)
	}
	a2, err := CreateMessageWithParent(sess, "assistant", &empty, userID)
	if err != nil {
		t.Fatalf("create a2: %v", err)
	}
	// logs in a1 (pre-crash), then a2 (post-recovery)
	if _, err := CreateExecutionLog(ExecutionLogParams{SessionID: sess, MessageID: a1, EventType: "think", Round: 1, Content: "pre"}); err != nil {
		t.Fatalf("log a1: %v", err)
	}
	if _, err := CreateExecutionLog(ExecutionLogParams{SessionID: sess, MessageID: a2, EventType: "think", Round: 2, Content: "post"}); err != nil {
		t.Fatalf("log a2: %v", err)
	}
	// load logs of latest fragment a2 should include both
	logs, err := GetExecutionLogsByMessage(sess, a2)
	if err != nil {
		t.Fatalf("get logs: %v", err)
	}
	if len(logs) != 2 {
		t.Fatalf("expected 2 merged logs, got %d", len(logs))
	}
	if logs[0].Content != "pre" || logs[1].Content != "post" {
		t.Fatalf("logs order/content wrong: %q, %q", logs[0].Content, logs[1].Content)
	}
}
