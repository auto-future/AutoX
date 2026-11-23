// Package dao 消息队列数据访问层。
// 流式对话期间暂存待发送的用户消息，持久化到数据库以支持刷新恢复。
package dao

import (
	"encoding/json"

	"github.com/AutoX/go-server/internal/db"
)

// MessageQueueItem 消息队列条目
type MessageQueueItem struct {
	ID         int64  `json:"id"`
	SessionID  string `json:"sessionId"`
	Text       string `json:"text"`
	Attachment string `json:"attachments"` // JSON 字符串，前端直接解析
	SortOrder  int    `json:"sortOrder"`
	CreatedAt  string `json:"createdAt"`
}

// QueueAttachment 队列附件信息（JSON 序列化存储）
type QueueAttachment struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// CreateQueueItem 创建队列条目
func CreateQueueItem(sessionID, text string, attachments []QueueAttachment, sortOrder int) (int64, error) {
	d := db.MustGet()
	attJSON, err := json.Marshal(attachments)
	if err != nil {
		attJSON = []byte("[]")
	}
	res, err := d.Exec(
		`INSERT INTO message_queue (session_id, text, attachments, sort_order) VALUES (?, ?, ?, ?)`,
		sessionID, text, string(attJSON), sortOrder,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListQueueItems 获取会话的队列（按 sort_order 升序）
func ListQueueItems(sessionID string) ([]MessageQueueItem, error) {
	d := db.MustGet()
	rows, err := d.Query(
		`SELECT id, session_id, text, attachments, sort_order, created_at
		 FROM message_queue WHERE session_id = ? ORDER BY sort_order ASC`,
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []MessageQueueItem{}
	for rows.Next() {
		var item MessageQueueItem
		if err := rows.Scan(&item.ID, &item.SessionID, &item.Text, &item.Attachment, &item.SortOrder, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// DeleteQueueItem 删除单条队列条目
func DeleteQueueItem(id int64) error {
	d := db.MustGet()
	_, err := d.Exec(`DELETE FROM message_queue WHERE id = ?`, id)
	return err
}

// ClearQueue 清空会话的整个队列
func ClearQueue(sessionID string) error {
	d := db.MustGet()
	_, err := d.Exec(`DELETE FROM message_queue WHERE session_id = ?`, sessionID)
	return err
}

// GetQueueMaxSortOrder 获取会话当前最大 sort_order，用于追加新条目
func GetQueueMaxSortOrder(sessionID string) (int, error) {
	d := db.MustGet()
	var maxOrder int
	err := d.QueryRow(
		`SELECT COALESCE(MAX(sort_order), -1) FROM message_queue WHERE session_id = ?`,
		sessionID,
	).Scan(&maxOrder)
	if err != nil {
		return 0, err
	}
	return maxOrder, nil
}
