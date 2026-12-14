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
	QueueStateStopped    QueueState = "stopped"    // 已停止
)

// MessageQueueItem 任务队列条目
type MessageQueueItem struct {
	ID         int64      `json:"id"`
	SessionID  string     `json:"sessionId"`
	MessageID  int64      `json:"messageId"`   // 关联 chat_messages.id，同时作为任务标识
	Text       string     `json:"text"`        // 用户输入内容（从 chat_messages.content 获取）
	Attachment string     `json:"attachments"` // JSON 字符串
	State      QueueState `json:"state"`
	DependsOn  int64      `json:"dependsOn,omitempty"`  // 依赖的 message_id
	Evaluation string     `json:"evaluation,omitempty"` // LLM 评估原因（等待原因说明）
	Project    string     `json:"project,omitempty"`    // 该输入所属项目/归属（运行时由任务补齐）
	Remark     string     `json:"remark,omitempty"`     // 用户输入备注（运行时由任务补齐）
	SortOrder  int        `json:"sortOrder"`
	CreatedAt  string     `json:"createdAt"`
	UpdatedAt  string     `json:"updatedAt"`
}

// QueueAttachment 队列附件信息（JSON 序列化存储）
//
// 关键：Type=image 的附件必须携带可还原的内容，否则调度器执行时无法把图片
// 交给视觉模型。两种携带方式（二选一）：
//   - Content：入队时前端直接把 base64 内容传上来（后端落盘后清空，只留 URL）
//   - URL：附件已落盘到 DataDir 下的相对路径（后端落盘后回填）
// 调度器执行时优先读 URL，其次用 Content。
type QueueAttachment struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType,omitempty"`
	URL      string `json:"url,omitempty"`      // 相对 DataDir 的文件路径
	Content  string `json:"content,omitempty"`  // 入队时的 base64/纯文本，落盘后置空
}

// CreateQueueItem 创建队列条目，同时设置 chat_messages.state = 'waiting'
func CreateQueueItem(sessionID string, messageID int64, attachments []QueueAttachment, sortOrder int) (int64, error) {
	d := db.MustGet()
	attJSON, err := json.Marshal(attachments)
	if err != nil {
		attJSON = []byte("[]")
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		`INSERT INTO message_queue (session_id, message_id, attachments, sort_order, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		sessionID, messageID, string(attJSON), sortOrder, now, now,
	)
	if err != nil {
		return 0, err
	}
	// 设置消息状态为 waiting
	if _, err := tx.Exec(`UPDATE chat_messages SET state = ? WHERE id = ?`,
		string(QueueStateWaiting), messageID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// scanQueueItem 从 JOIN 查询中扫描队列项
func scanQueueItem(rows *sql.Rows) (MessageQueueItem, error) {
	var item MessageQueueItem
	var dependsOn sql.NullInt64
	var content sql.NullString
	var evaluation sql.NullString
	err := rows.Scan(&item.ID, &item.SessionID, &item.MessageID, &content,
		&item.Attachment, &item.State, &dependsOn, &evaluation, &item.SortOrder,
		&item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return item, err
	}
	if content.Valid {
		item.Text = content.String
	}
	if dependsOn.Valid {
		item.DependsOn = dependsOn.Int64
	}
	if evaluation.Valid {
		item.Evaluation = evaluation.String
	}
	return item, nil
}

// scanQueueItemRow 从单行 JOIN 查询中扫描队列项
func scanQueueItemRow(row *sql.Row) (MessageQueueItem, error) {
	var item MessageQueueItem
	var dependsOn sql.NullInt64
	var content sql.NullString
	var evaluation sql.NullString
	err := row.Scan(&item.ID, &item.SessionID, &item.MessageID, &content,
		&item.Attachment, &item.State, &dependsOn, &evaluation, &item.SortOrder,
		&item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return item, err
	}
	if content.Valid {
		item.Text = content.String
	}
	if dependsOn.Valid {
		item.DependsOn = dependsOn.Int64
	}
	if evaluation.Valid {
		item.Evaluation = evaluation.String
	}
	return item, nil
}

// queueItemJoinQuery 队列项查询模板（JOIN chat_messages 获取 state 和 content）
const queueItemJoinQuery = `SELECT mq.id, mq.session_id, mq.message_id, cm.content, mq.attachments, cm.state, mq.depends_on, mq.evaluation, mq.sort_order, mq.created_at, mq.updated_at
	FROM message_queue mq JOIN chat_messages cm ON cm.id = mq.message_id`

// ListQueueItems 获取会话的未完成队列项（按 sort_order 升序）
// 只返回 waiting/evaluating/running 状态的，done/failed 不返回
func ListQueueItems(sessionID string) ([]MessageQueueItem, error) {
	d := db.MustGet()
	rows, err := d.Query(
		queueItemJoinQuery+` WHERE mq.session_id = ? AND cm.state IN (?, ?, ?) ORDER BY mq.sort_order ASC`,
		sessionID, string(QueueStateWaiting), string(QueueStateEvaluating), string(QueueStateRunning),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []MessageQueueItem{}
	for rows.Next() {
		item, err := scanQueueItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListQueueItemsByState 获取指定状态的所有队列项（按 sort_order 升序）
func ListQueueItemsByState(state QueueState) ([]MessageQueueItem, error) {
	d := db.MustGet()
	rows, err := d.Query(
		queueItemJoinQuery+` WHERE cm.state = ? ORDER BY mq.sort_order ASC`,
		string(state),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []MessageQueueItem{}
	for rows.Next() {
		item, err := scanQueueItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpdateMessageState 更新消息状态（state 存储在 chat_messages 上）
func UpdateMessageState(messageID int64, state QueueState) error {
	d := db.MustGet()
	_, err := d.Exec(`UPDATE chat_messages SET state = ? WHERE id = ?`, string(state), messageID)
	return err
}

// UpdateQueueItemDepends 更新队列项的依赖关系和消息状态
func UpdateQueueItemDepends(messageID int64, state QueueState, dependsOn int64) error {
	return UpdateQueueItemDependsEval(messageID, state, dependsOn, "")
}

// UpdateQueueItemDependsEval 更新队列项的依赖关系、消息状态和评估原因
func UpdateQueueItemDependsEval(messageID int64, state QueueState, dependsOn int64, evaluation string) error {
	d := db.MustGet()
	now := time.Now().Format("2006-01-02 15:04:05")
	var dep any
	if dependsOn > 0 {
		dep = dependsOn
	}
	_, err := d.Exec(
		`UPDATE message_queue SET depends_on = ?, evaluation = ?, updated_at = ? WHERE message_id = ?`,
		dep, evaluation, now, messageID,
	)
	if err != nil {
		return err
	}
	return UpdateMessageState(messageID, state)
}

// GetQueueItemByMessageID 根据 message_id 获取队列项
func GetQueueItemByMessageID(messageID int64) (*MessageQueueItem, error) {
	d := db.MustGet()
	item, err := scanQueueItemRow(d.QueryRow(
		queueItemJoinQuery+` WHERE mq.message_id = ?`, messageID,
	))
	if err != nil {
		return nil, err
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
		`SELECT COUNT(*) FROM message_queue mq JOIN chat_messages cm ON cm.id = mq.message_id
		 WHERE cm.state IN (?, ?)`,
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
		`SELECT COUNT(*) FROM message_queue mq JOIN chat_messages cm ON cm.id = mq.message_id
		 WHERE mq.session_id = ? AND cm.state IN (?, ?)`,
		sessionID, string(QueueStateRunning), string(QueueStateEvaluating),
	).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// ResolveResolvedDependencies 根据数据库真实消息状态清理已经满足/失效的依赖。
// 这是为防止“依赖 ID 映射错误导致 waiting 任务永久不执行”而设的兜底：
//   - depends_on 指向的消息已经 done/failed/stopped：视为依赖已结束，允许后续任务执行；
//   - depends_on 指向的消息不存在：说明旧数据里的依赖 ID 不合法，直接清除。
//
// 返回本次清理的队列项数量。
func ResolveResolvedDependencies() (int64, error) {
	d := db.MustGet()
	res, err := d.Exec(`
		UPDATE message_queue
		SET depends_on = NULL
		WHERE depends_on IS NOT NULL
		  AND (
		    NOT EXISTS (SELECT 1 FROM chat_messages cm WHERE cm.id = message_queue.depends_on)
		    OR EXISTS (
		      SELECT 1 FROM chat_messages cm
		      WHERE cm.id = message_queue.depends_on
		        AND cm.state IN (?, ?, ?)
		    )
		  )`,
		string(QueueStateDone), string(QueueStateFailed), string(QueueStateStopped),
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}