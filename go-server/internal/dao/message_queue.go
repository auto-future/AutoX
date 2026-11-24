// Package dao 任务队列数据访问层。
// 用户输入 → 评估 → 排队 → 执行 的完整生命周期管理。
package dao

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/AutoX/go-server/internal/db"
)

// QueueState 队列项状态
type QueueState string

const (
	QueueStateWaiting    QueueState = "waiting"    // 等待评估
	QueueStateEvaluating QueueState = "evaluating" // 正在评估
	QueueStateRunning    QueueState = "running"    // 正在执行
	QueueStateDone       QueueState = "done"       // 已完成
	QueueStateFailed     QueueState = "failed"     // 失败
)

// MessageQueueItem 任务队列条目
type MessageQueueItem struct {
	ID         int64      `json:"id"`
	SessionID  string     `json:"sessionId"`
	Text       string     `json:"text"`
	Attachment string     `json:"attachments"` // JSON 字符串
	State      QueueState `json:"state"`
	TaskID     string     `json:"taskId,omitempty"`
	DependsOn  string     `json:"dependsOn,omitempty"`
	SortOrder  int        `json:"sortOrder"`
	CreatedAt  string     `json:"createdAt"`
	UpdatedAt  string     `json:"updatedAt"`
}

// QueueAttachment 队列附件信息（JSON 序列化存储）
type QueueAttachment struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// CreateQueueItem 创建队列条目（初始状态为 waiting）
func CreateQueueItem(sessionID, text string, attachments []QueueAttachment, sortOrder int) (int64, error) {
	d := db.MustGet()
	attJSON, err := json.Marshal(attachments)
	if err != nil {
		attJSON = []byte("[]")
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	res, err := d.Exec(
		`INSERT INTO message_queue (session_id, text, attachments, state, sort_order, created_at, updated_at) 
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sessionID, text, string(attJSON), string(QueueStateWaiting), sortOrder, now, now,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListQueueItems 获取会话的未完成队列项（按 sort_order 升序）
// 只返回 waiting/evaluating/running 状态的，done/failed 不返回
func ListQueueItems(sessionID string) ([]MessageQueueItem, error) {
	d := db.MustGet()
	rows, err := d.Query(
		`SELECT id, session_id, text, attachments, state, task_id, depends_on, sort_order, created_at, updated_at
		 FROM message_queue WHERE session_id = ? AND state IN (?, ?, ?) ORDER BY sort_order ASC`,
		sessionID, string(QueueStateWaiting), string(QueueStateEvaluating), string(QueueStateRunning),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []MessageQueueItem{}
	for rows.Next() {
		var item MessageQueueItem
		var taskID, dependsOn sql.NullString
		if err := rows.Scan(&item.ID, &item.SessionID, &item.Text, &item.Attachment,
			&item.State, &taskID, &dependsOn, &item.SortOrder,
			&item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if taskID.Valid {
			item.TaskID = taskID.String
		}
		if dependsOn.Valid {
			item.DependsOn = dependsOn.String
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListQueueItemsByState 获取指定状态的所有队列项（按 sort_order 升序）
func ListQueueItemsByState(state QueueState) ([]MessageQueueItem, error) {
	d := db.MustGet()
	rows, err := d.Query(
		`SELECT id, session_id, text, attachments, state, task_id, depends_on, sort_order, created_at, updated_at
		 FROM message_queue WHERE state = ? ORDER BY sort_order ASC`,
		string(state),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []MessageQueueItem{}
	for rows.Next() {
		var item MessageQueueItem
		var taskID, dependsOn sql.NullString
		if err := rows.Scan(&item.ID, &item.SessionID, &item.Text, &item.Attachment,
			&item.State, &taskID, &dependsOn, &item.SortOrder,
			&item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if taskID.Valid {
			item.TaskID = taskID.String
		}
		if dependsOn.Valid {
			item.DependsOn = dependsOn.String
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpdateQueueItemState 更新队列项状态
func UpdateQueueItemState(id int64, state QueueState) error {
	d := db.MustGet()
	now := time.Now().Format("2006-01-02 15:04:05")
	_, err := d.Exec(
		`UPDATE message_queue SET state = ?, updated_at = ? WHERE id = ?`,
		string(state), now, id,
	)
	return err
}

// UpdateQueueItemTask 更新队列项的任务信息（评估后调用）
func UpdateQueueItemTask(id int64, taskID string, state QueueState, dependsOn string) error {
	d := db.MustGet()
	now := time.Now().Format("2006-01-02 15:04:05")
	_, err := d.Exec(
		`UPDATE message_queue SET task_id = ?, state = ?, depends_on = ?, updated_at = ? WHERE id = ?`,
		taskID, string(state), dependsOn, now, id,
	)
	return err
}

// GetQueueItemByTaskID 根据任务 ID 获取队列项
func GetQueueItemByTaskID(taskID string) (*MessageQueueItem, error) {
	d := db.MustGet()
	var item MessageQueueItem
	var tid, dependsOn sql.NullString
	err := d.QueryRow(
		`SELECT id, session_id, text, attachments, state, task_id, depends_on, sort_order, created_at, updated_at
		 FROM message_queue WHERE task_id = ?`,
		taskID,
	).Scan(&item.ID, &item.SessionID, &item.Text, &item.Attachment,
		&item.State, &tid, &dependsOn, &item.SortOrder,
		&item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if tid.Valid {
		item.TaskID = tid.String
	}
	if dependsOn.Valid {
		item.DependsOn = dependsOn.String
	}
	return &item, nil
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

// HasRunningOrEvaluatingItems 检查是否有正在运行或评估中的队列项
func HasRunningOrEvaluatingItems() (bool, error) {
	d := db.MustGet()
	var count int
	err := d.QueryRow(
		`SELECT COUNT(*) FROM message_queue WHERE state IN (?, ?)`,
		string(QueueStateRunning), string(QueueStateEvaluating),
	).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// HasRunningOrEvaluatingItemsInSession 检查指定会话是否有正在运行或评估中的队列项
func HasRunningOrEvaluatingItemsInSession(sessionID string) (bool, error) {
	d := db.MustGet()
	var count int
	err := d.QueryRow(
		`SELECT COUNT(*) FROM message_queue WHERE session_id = ? AND state IN (?, ?)`,
		sessionID, string(QueueStateRunning), string(QueueStateEvaluating),
	).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
