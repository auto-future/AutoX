package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AutoX/go-server/internal/db"
	"github.com/AutoX/go-server/internal/service"
)

// TestHandleHistoryGet_UserMessageHasProjectRemark
// 验证：历史接口返回的每条用户消息都带 project / remark 字段，
// 且值来自任务管理器中的真实归属与备注。
func TestHandleHistoryGet_UserMessageHasProjectRemark(t *testing.T) {
	d := db.MustGet()
	sessionID := "__e2e_hist_" + time.Now().Format("150405.000000")
	now := time.Now().Format("2006-01-02 15:04:05")

	if _, err := d.Exec(`INSERT INTO chat_sessions (id, created_at, updated_at) VALUES (?, ?, ?)`, sessionID, now, now); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	defer d.Exec(`DELETE FROM chat_sessions WHERE id = ?`, sessionID)

	res, err := d.Exec(`INSERT INTO chat_messages (session_id, role, content, state, created_at) VALUES (?, 'user', ?, 'done', ?)`,
		sessionID, "改一下 D:\\code-project\\AutoX 的集群托管页面", now)
	if err != nil {
		t.Fatalf("insert message: %v", err)
	}
	messageID, _ := res.LastInsertId()

	project := "D:\\code-project\\AutoX"
	remark := "改集群托管页面"
	tm := service.GetTaskManager()
	tm.RegisterTestTask(messageID, sessionID, project, remark)
	defer tm.UnregisterTestTask(messageID)

	req := httptest.NewRequest("GET", "/api/history/"+sessionID, nil)
	req.SetPathValue("id", sessionID)
	rw := httptest.NewRecorder()
	handleHistoryGet(rw, req)
	if rw.Code != 200 {
		t.Fatalf("want 200, got %d body=%s", rw.Code, rw.Body.String())
	}

	var detail struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(rw.Body.Bytes(), &detail); err != nil {
		t.Fatalf("invalid json: %v body=%s", err, rw.Body.String())
	}
	var found bool
	for _, m := range detail.Messages {
		if m["role"] != "user" {
			continue
		}
		found = true
		gotP, _ := m["project"].(string)
		gotR, _ := m["remark"].(string)
		if gotP != project {
			t.Fatalf("project = %q, want %q (body=%s)", gotP, project, rw.Body.String())
		}
		if gotR != remark {
			t.Fatalf("remark = %q, want %q", gotR, remark)
		}
	}
	if !found {
		t.Fatal("user message not returned")
	}
}
