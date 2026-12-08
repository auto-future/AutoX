package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AutoX/go-server/internal/db"
	"github.com/AutoX/go-server/internal/service"
)

// TestHandleMessageQueueList_E2E 真实写入会话+消息+队列项，
// 验证接口返回的每条队列项都带有项目归属与备注字段（可为空串但键必须存在），
// 且内存任务存在时能读到真实归属。
func TestHandleMessageQueueList_E2E(t *testing.T) {
	d := db.MustGet()
	suffix := time.Now().UnixNano()
	sessionID := "__e2e_session_" + time.Now().Format("150405.000000")
	now := time.Now().Format("2006-01-02 15:04:05")

	if _, err := d.Exec(`INSERT INTO chat_sessions (id, created_at, updated_at) VALUES (?, ?, ?)`,
		sessionID, now, now); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	defer d.Exec(`DELETE FROM chat_sessions WHERE id = ?`, sessionID)

	res, err := d.Exec(`INSERT INTO chat_messages (session_id, role, content, state, created_at) VALUES (?, 'user', ?, 'running', ?)`,
		sessionID, "改一下 D:\\code-project\\AutoX 的页面", now)
	if err != nil {
		t.Fatalf("insert message: %v", err)
	}
	messageID, _ := res.LastInsertId()

	if _, err := d.Exec(`INSERT INTO message_queue (session_id, message_id, attachments, sort_order, created_at, updated_at) VALUES (?, ?, '[]', 1, ?, ?)`,
		sessionID, messageID, now, now); err != nil {
		t.Fatalf("insert queue: %v", err)
	}

	// 在任务管理器里注册一个带归属/备注的任务，模拟真实运行态
	project := "D:\\code-project\\AutoX"
	remark := "改一下页面"
	tm := service.GetTaskManager()
	tm.RegisterTestTask(messageID, sessionID, project, remark)
	defer tm.UnregisterTestTask(messageID)

	req := httptest.NewRequest("GET", "/api/message-queue?sessionId="+sessionID, nil)
	rw := httptest.NewRecorder()
	handleMessageQueueList(rw, req)
	if rw.Code != 200 {
		t.Fatalf("want 200, got %d body=%s", rw.Code, rw.Body.String())
	}

	var items []map[string]any
	if err := json.Unmarshal(rw.Body.Bytes(), &items); err != nil {
		t.Fatalf("invalid json: %v body=%s", err, rw.Body.String())
	}
	if len(items) != 1 {
		t.Fatalf("want 1 item, got %d body=%s", len(items), rw.Body.String())
	}
	gotProject, _ := items[0]["project"].(string)
	gotRemark, _ := items[0]["remark"].(string)
	if gotProject != project {
		t.Fatalf("project = %q, want %q", gotProject, project)
	}
	if gotRemark != remark {
		t.Fatalf("remark = %q, want %q", gotRemark, remark)
	}
	_ = suffix
}
