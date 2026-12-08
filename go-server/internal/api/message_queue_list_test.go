package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

// TestHandleMessageQueueList_NoSession 缺少 sessionId 时应返回 400

func TestHandleMessageQueueList_NoSession(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/message-queue", nil)
	rw := httptest.NewRecorder()
	handleMessageQueueList(rw, req)
	if rw.Code != 400 {
		t.Fatalf("want 400, got %d", rw.Code)
	}
}

// TestHandleMessageQueueList_EmptySession 未知会话应返回空数组且不 panic
func TestHandleMessageQueueList_EmptySession(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/message-queue?sessionId=__no_such_session__", nil)
	rw := httptest.NewRecorder()
	handleMessageQueueList(rw, req)
	if rw.Code != 200 {
		t.Fatalf("want 200, got %d body=%s", rw.Code, rw.Body.String())
	}
	var items []map[string]any
	if err := json.Unmarshal(rw.Body.Bytes(), &items); err != nil {
		t.Fatalf("invalid json: %v body=%s", err, rw.Body.String())
	}
	if len(items) != 0 {
		t.Fatalf("want empty list, got %d", len(items))
	}
}
