package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/db"
)

// TestHandleHistoryGet_ProjectRemarkPersisted
// 任务已结束（内存中不存在）后，历史接口仍必须返回落库的归属与备注。
func TestHandleHistoryGet_ProjectRemarkPersisted(t *testing.T) {
	d := db.MustGet()
	sessionID := "__e2e_persist_" + time.Now().Format("150405.000000")
	now := time.Now().Format("2006-01-02 15:04:05")

	if _, err := d.Exec(`INSERT INTO chat_sessions (id, created_at, updated_at) VALUES (?, ?, ?)`, sessionID, now, now); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	defer d.Exec(`DELETE FROM chat_sessions WHERE id = ?`, sessionID)

	res, err := d.Exec(`INSERT INTO chat_messages (session_id, role, content, state, created_at) VALUES (?, 'user', ?, 'done', ?)`,
		sessionID, "改一下 D:\\code-project\\AutoX 的页面", now)
	if err != nil {
		t.Fatalf("insert message: %v", err)
	}
	messageID, _ := res.LastInsertId()

	project := "D:\\code-project\\AutoX"
	remark := "改一下页面"
	if err := dao.UpdateMessageProjectRemark(messageID, project, remark); err != nil {
		t.Fatalf("persist: %v", err)
	}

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
		t.Fatalf("invalid json: %v", err)
	}
	for _, m := range detail.Messages {
		if m["role"] != "user" {
			continue
		}
		if m["project"] != project {
			t.Fatalf("project = %v, want %q", m["project"], project)
		}
		if m["remark"] != remark {
			t.Fatalf("remark = %v, want %q", m["remark"], remark)
		}
		return
	}
	t.Fatal("user message not returned")
}
