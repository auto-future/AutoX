package dao

import (
	"testing"

	"github.com/AutoX/go-server/internal/db"
)

// TestBootRecovery_ReuseAcrossRestart simulates a running task at crash time and recovery after restart.
func TestBootRecovery_ReuseAcrossRestart(t *testing.T) {
	resetLogs(t)

	const sess = "sess-boot-recovery"
	if err := CreateSession(sess); err != nil {
		t.Fatalf("create session: %v", err)
	}

	userContent := "recovery task"
	userID, err := CreateMessage(sess, "user", &userContent)
	if err != nil {
		t.Fatalf("create user message: %v", err)
	}
	if err := UpdateMessageState(userID, QueueStateRunning); err != nil {
		t.Fatalf("set running: %v", err)
	}

	if _, err := CreateQueueItem(sess, userID, nil, 0); err != nil {
		t.Fatalf("create queue item: %v", err)
	}
	if err := UpdateMessageState(userID, QueueStateRunning); err != nil {
		t.Fatalf("reset running: %v", err)
	}

	empty := ""
	assistantID, err := CreateMessageWithParent(sess, "assistant", &empty, userID)
	if err != nil {
		t.Fatalf("create assistant: %v", err)
	}
	for _, l := range []ExecutionLogParams{
		{SessionID: sess, MessageID: assistantID, EventType: "think", Round: 1, Content: "pre-crash thought"},
		{SessionID: sess, MessageID: assistantID, EventType: "action", Round: 1, ToolName: "executeTool", ToolArgs: "{}"},
	} {
		if _, err := CreateExecutionLog(l); err != nil {
			t.Fatalf("write log: %v", err)
		}
	}

	if err := ResetIncompleteTasksOnBoot(); err != nil {
		t.Fatalf("ResetIncompleteTasksOnBoot: %v", err)
	}

	var stoppedCnt int
	d, _ := db.Get()
	if err := d.QueryRow("SELECT COUNT(*) FROM execution_logs WHERE session_id = ? AND message_id = ? AND event_type = 'stopped'", sess, assistantID).Scan(&stoppedCnt); err != nil {
		t.Fatalf("query stopped: %v", err)
	}
	if stoppedCnt != 0 {
		t.Fatalf("recovering assistant must not be marked stopped; got %d", stoppedCnt)
	}

	if got := GetIncompleteAssistantMessage(sess, userID); got != assistantID {
		t.Fatalf("expected reuse assistant %d, got %d", assistantID, got)
	}
}

// TestBootRecovery_StoppedWhenAbandoned verifies abandoned tasks get stopped marker.
func TestBootRecovery_StoppedWhenAbandoned(t *testing.T) {
	resetLogs(t)

	const sess = "sess-boot-abandoned"
	if err := CreateSession(sess); err != nil {
		t.Fatalf("create session: %v", err)
	}

	userContent := "abandoned task"
	userID, err := CreateMessage(sess, "user", &userContent)
	if err != nil {
		t.Fatalf("create user message: %v", err)
	}
	if err := UpdateMessageState(userID, QueueStateDone); err != nil {
		t.Fatalf("set done: %v", err)
	}

	empty := ""
	assistantID, err := CreateMessageWithParent(sess, "assistant", &empty, userID)
	if err != nil {
		t.Fatalf("create assistant: %v", err)
	}
	if _, err := CreateExecutionLog(ExecutionLogParams{SessionID: sess, MessageID: assistantID, EventType: "think", Round: 1, Content: "leftover"}); err != nil {
		t.Fatalf("write log: %v", err)
	}

	if err := ResetIncompleteTasksOnBoot(); err != nil {
		t.Fatalf("ResetIncompleteTasksOnBoot: %v", err)
	}

	var stoppedCnt int
	d, _ := db.Get()
	if err := d.QueryRow("SELECT COUNT(*) FROM execution_logs WHERE session_id = ? AND message_id = ? AND event_type = 'stopped'", sess, assistantID).Scan(&stoppedCnt); err != nil {
		t.Fatalf("query stopped: %v", err)
	}
	if stoppedCnt != 1 {
		t.Fatalf("abandoned task should get 1 stopped, got %d", stoppedCnt)
	}

	if got := GetIncompleteAssistantMessage(sess, userID); got != 0 {
		t.Fatalf("stopped message must not be reused, got %d", got)
	}
}
