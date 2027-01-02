// Package dao 提供数据库访问层，封装所有 SQL 操作。
package dao

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AutoX/go-server/internal/db"
)

// nowISO 返回本地时间的 ISO8601 字符串
func nowISO() string {
	return time.Now().Format("2006-01-02T15:04:05.000Z")
}

// Attachment 消息附件
type Attachment struct {
	ID         int64  `json:"id"`
	FileName   string `json:"fileName"`
	FileType   string `json:"fileType"`
	MimeType   string `json:"mimeType"`
	FileSize   int64  `json:"fileSize"`
	StorageURL any    `json:"storageUrl"`
}

// Message 聊天消息
type Message struct {
	ID          int64        `json:"id"`
	Role        string       `json:"role"`
	Content     any          `json:"content"`
	ContentParts any         `json:"contentParts,omitempty"` // 多模态内容（图片等）的 JSON 数组
	State       string       `json:"state"` // 消息状态：waiting/evaluating/running/done/failed
	CreatedAt   string       `json:"createdAt"`
	Attachments []Attachment `json:"attachments,omitempty"`
	// ParentID / AssistantMessageID 用于前端把用户消息和真实助手消息绑定。
	// 多任务排队/跳过等待场景中，助手消息创建顺序可能与用户消息顺序不同，
	// 不能再用“用户消息之后第一条 assistant”猜。
	ParentID           int64 `json:"parentId,omitempty"`
	AssistantMessageID int64 `json:"assistantMessageId,omitempty"`
	// Project / Remark 用户输入的评估归属与备注（运行时填充，不落库）
	Project string `json:"project,omitempty"`
	Remark  string `json:"remark,omitempty"`
}

// ExecutionLog 执行日志
type ExecutionLog struct {
	ID          int64  `json:"id"`
	MessageID   int64  `json:"messageId"`
	EventType   string `json:"eventType"`
	Round       int    `json:"round"`
	Content     any    `json:"content"`
	ToolName    any    `json:"toolName"`
	ToolArgs    any    `json:"toolArgs"`
	Description any    `json:"description"`
	Status      any    `json:"status"`
	Result      any    `json:"result"`
	Error       any    `json:"error"`
	TotalRounds any    `json:"totalRounds"`
	StartedAt   any    `json:"startedAt"`
	CompletedAt any    `json:"completedAt"`
	CreatedAt   string `json:"createdAt"`

	// ===== tool_result 专用 =====
	// ResultStored   原始工具结果是否已存储（false 时 result 为空，仅 summary 可检索）
	// ResultSummary  LLM 识别后的结果摘要
	// ResultKeywords 关键词（原始 JSON 数组字符串）
	// ResultFiles    涉及文件（原始 JSON 数组字符串）
	// ResultMeta     其它元信息（原始 JSON 对象字符串）
	ResultStored   any `json:"resultStored"`
	ResultSummary  any `json:"resultSummary"`
	ResultKeywords any `json:"resultKeywords"`
	ResultFiles    any `json:"resultFiles"`
	ResultMeta     any `json:"resultMeta"`
}

// LogSummaryItem 单条消息的执行日志摘要（只含条数与是否含最终回答标记）。
// 单个会话可能累积上万条日志、数十 MB 的工具返回结果，全量返回会让接口超时、
// 前端渲染卡死。明细由 GetExecutionLogsByMessage() 按消息按需拉取。
type LogSummaryItem struct {
	Count        int  `json:"count"`
	HasFinalText bool `json:"hasFinalText"`
	// HasDone 表示该消息的 agent 循环已真正结束（存在 event_type='done' 的日志）。
	// 前端据此区分「运行中」与「已执行」：仅凭 Count>0 会把刚开始运行的任务误判为已执行。
	HasDone bool `json:"hasDone"`
	// HasStopped 表示用户主动点击了停止按钮（存在 event_type='stopped' 的日志）。
	// 前端据此展示「已停止」状态，与「已执行」区分。
	HasStopped bool `json:"hasStopped"`
}

// SessionDetail 会话详情
type SessionDetail struct {
	ID         string                    `json:"id"`
	CreatedAt  string                    `json:"createdAt"`
	UpdatedAt  string                    `json:"updatedAt"`
	Messages   []Message                 `json:"messages"`
	LogSummary map[string]LogSummaryItem `json:"logSummary"`
}

// DeleteMessagePair 删除单条用户输入及其对应的助手回复。
//
// 删除范围：
//  1. 该用户消息（chat_messages）
//  2. 紧随其后的助手消息（同一会话中 id 大于该用户消息的第一条 assistant）
//  3. 上述两条消息的全部执行日志（execution_logs）
//  4. 上述两条消息的附件（message_attachments）
//
// 说明：对话步骤（execution_logs）采用关键词检索，不存在独立的向量索引，
// 因此无需额外清理向量存储。
//
// 返回实际删除的消息 id 列表；消息不存在或不是用户消息时返回空列表。
// DeleteMessagePair 删除单条用户消息及其对应的助手回复（彻底去 session：仅按 message_id 操作）。
func DeleteMessagePair(userMessageID int64) ([]int64, error) {
	d := db.MustGet()

	// 校验该消息是用户消息
	var role string
	err := d.QueryRow(`SELECT role FROM chat_messages WHERE id = ?`,
		userMessageID).Scan(&role)
	if err == sql.ErrNoRows {
		return []int64{}, nil
	}
	if err != nil {
		return nil, err
	}
	if role != "user" {
		return []int64{}, nil
	}

	// 找到紧随其后的助手消息（该用户输入对应的回答）
	ids := []int64{userMessageID}
	var assistantID int64
	err = d.QueryRow(`SELECT id FROM chat_messages
		WHERE id > ? AND role = 'assistant' AND parent_id = ?
		ORDER BY id ASC LIMIT 1`, userMessageID, userMessageID).Scan(&assistantID)
	if err == nil {
		ids = append(ids, assistantID)
	} else if err != sql.ErrNoRows {
		return nil, err
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}

	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// 执行日志
	if _, err := tx.Exec(`DELETE FROM execution_logs WHERE message_id IN (`+placeholders+`)`, args...); err != nil {
		return nil, err
	}
	// 附件（message_attachments 无 session_id 列，仅按 message_id 过滤）
	attArgs := make([]any, 0, len(ids))
	for _, id := range ids {
		attArgs = append(attArgs, id)
	}
	if _, err := tx.Exec(`DELETE FROM message_attachments WHERE message_id IN (`+placeholders+`)`, attArgs...); err != nil {
		return nil, err
	}
	// 消息本体
	if _, err := tx.Exec(`DELETE FROM chat_messages WHERE id IN (`+placeholders+`)`, args...); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

// ==================== 消息管理 ====================

// CreateMessage 创建消息，返回自增 ID
func CreateMessage(userID, role string, content *string) (int64, error) {
	return CreateMessageWithParent(userID, role, content, 0)
}

// CreateMessageWithParent 创建消息并关联父消息。
// role='assistant' 时写入独立表 assistant_messages（user_message_id=parentID），
// 其他角色（user）写入 chat_messages。
func CreateMessageWithParent(userID, role string, content *string, parentID int64) (int64, error) {
	d := db.MustGet()
	var c any
	if content != nil {
		c = *content
	}
	if role == "assistant" {
		// 助手消息写入独立表 assistant_messages，通过外键 user_message_id 关联用户消息
		if parentID <= 0 {
			// 没有关联用户消息时，回退写入 chat_messages（兼容旧逻辑）
			res, err := d.Exec(`INSERT INTO chat_messages (user_id, role, content, state) VALUES (?, 'assistant', ?, 'done')`,
				userID, c)
			if err != nil {
				return 0, err
			}
			return res.LastInsertId()
		}
		res, err := d.Exec(`INSERT INTO assistant_messages (user_id, user_message_id, content, state) VALUES (?, ?, ?, 'done')`,
			userID, parentID, c)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	// 用户消息写入 chat_messages
	var res sql.Result
	var err error
	if parentID > 0 {
		res, err = d.Exec(`INSERT INTO chat_messages (user_id, role, content, state, parent_id) VALUES (?, ?, ?, 'done', ?)`,
			userID, role, c, parentID)
	} else {
		res, err = d.Exec(`INSERT INTO chat_messages (user_id, role, content, state) VALUES (?, ?, ?, 'done')`,
			userID, role, c)
	}
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateUserMessageWithParts 创建用户消息，并写入多模态内容（content_parts JSON 数组）。
// 用于把图片等非文本内容以 OpenAI message content 数组格式持久化，支持后续查询还原。
func CreateUserMessageWithParts(userID string, text string, partsJSON string) (int64, error) {
	d := db.MustGet()
	var c any
	if text != "" {
		c = text
	}
	res, err := d.Exec(`INSERT INTO chat_messages (user_id, role, content, content_parts, state) VALUES (?, 'user', ?, ?, 'done')`,
		userID, c, partsJSON)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateMessageParts 更新消息的多模态内容（content_parts）。
// 优先更新 assistant_messages，不存在时回退 chat_messages。
func UpdateMessageParts(messageID int64, partsJSON string) error {
	d := db.MustGet()
	res, err := d.Exec(`UPDATE assistant_messages SET content_parts = ? WHERE id = ?`, partsJSON, messageID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = d.Exec(`UPDATE chat_messages SET content_parts = ? WHERE id = ?`, partsJSON, messageID)
	return err
}

// GetMessageParts 获取消息的多模态内容（content_parts JSON 字符串）。
// 先查 assistant_messages，再查 chat_messages；无内容返回空字符串。
func GetMessageParts(messageID int64) (string, error) {
	d := db.MustGet()
	var parts sql.NullString
	if err := d.QueryRow(`SELECT content_parts FROM assistant_messages WHERE id = ?`, messageID).Scan(&parts); err == nil && parts.Valid {
		return parts.String, nil
	}
	if err := d.QueryRow(`SELECT content_parts FROM chat_messages WHERE id = ?`, messageID).Scan(&parts); err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	if parts.Valid {
		return parts.String, nil
	}
	return "", nil
}

// ListImageMessages 查询指定用户包含图片（content_parts 中含 image_url）的消息，按 id 倒序。
func ListImageMessages(userID string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 50
	}
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, role, content, content_parts, state, created_at FROM chat_messages
		WHERE user_id = ? AND content_parts IS NOT NULL AND content_parts LIKE '%image_url%'
		ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var content, parts, state sql.NullString
		if err := rows.Scan(&m.ID, &m.Role, &content, &parts, &state, &m.CreatedAt); err != nil {
			return nil, err
		}
		if content.Valid {
			m.Content = content.String
		}
		if parts.Valid {
			var arr []map[string]any
			if json.Unmarshal([]byte(parts.String), &arr) == nil {
				m.Content = arr
				m.ContentParts = arr
			} else {
				m.ContentParts = parts.String
			}
		}
		if state.Valid {
			m.State = state.String
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetLatestMessage 获取会话中指定角色的最新消息
func GetLatestMessage(userID, role string) (*SessionMessage, error) {
	d := db.MustGet()
	var m SessionMessage
	var content sql.NullString
	err := d.QueryRow(`SELECT id, role, content, created_at FROM chat_messages 
		WHERE user_id = ? AND role = ? ORDER BY id DESC LIMIT 1`,
		userID, role).Scan(&m.ID, &m.Role, &content, &m.CreatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	m.Content = content.String
	return &m, nil
}

// UpdateMessageContent 更新消息内容。
// 优先尝试更新 assistant_messages（助手消息），若不存在则回退更新 chat_messages。
func UpdateMessageContent(messageID int64, content string) error {
	d := db.MustGet()
	// 先检查是否在 assistant_messages 中（助手消息已迁移到独立表）
	res, err := d.Exec(`UPDATE assistant_messages SET content = ? WHERE id = ?`, content, messageID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	// 不在 assistant_messages 中，回退更新 chat_messages
	_, err = d.Exec(`UPDATE chat_messages SET content = ? WHERE id = ?`, content, messageID)
	return err
}

// GetMessageContent 根据消息 ID 获取消息内容
func GetMessageContent(messageID int64) (string, error) {
	d := db.MustGet()
	var content sql.NullString
	err := d.QueryRow(`SELECT content FROM chat_messages WHERE id = ?`, messageID).Scan(&content)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	if content.Valid {
		return content.String, nil
	}
	return "", nil
}

// SessionMessage 会话消息（简化版，供 LLM 上下文使用）
type SessionMessage struct {
	ID        int64
	Role      string
	Content   string
	CreatedAt string
}

// GetSessionMessages 获取会话的消息（最多 limit 条，按 id 升序）
func GetSessionMessages(limit int) ([]SessionMessage, error) {
	if limit <= 0 {
		limit = 200
	}
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, role, content, created_at FROM (
		SELECT id, role, content, created_at FROM chat_messages WHERE user_id = 'default'
		UNION ALL
		SELECT id, 'assistant', content, created_at FROM assistant_messages
		WHERE (user_id = 'default' OR user_id IS NULL OR user_id = '')
		  AND id NOT IN (SELECT id FROM chat_messages WHERE user_id = 'default' AND role = 'assistant')
		ORDER BY id DESC LIMIT ?
	) ORDER BY id ASC`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []SessionMessage{}
	for rows.Next() {
		var m SessionMessage
		var content sql.NullString
		if err := rows.Scan(&m.ID, &m.Role, &content, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Content = content.String
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetLogSummaryForMessages 按消息ID列表查询执行日志摘要（用于前端判断是否有步骤、是否完成）。
func GetLogSummaryForMessages(messageIDs []int64) (map[string]LogSummaryItem, error) {
	out := map[string]LogSummaryItem{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	d := db.MustGet()
	ph := strings.TrimSuffix(strings.Repeat("?,", len(messageIDs)), ",")
	args := make([]any, 0, len(messageIDs))
	for _, id := range messageIDs {
		args = append(args, id)
	}
	sr, err := d.Query(`SELECT message_id,
		COUNT(*),
		SUM(CASE WHEN event_type = 'final_text' THEN 1 ELSE 0 END),
		SUM(CASE WHEN event_type = 'done' THEN 1 ELSE 0 END),
		SUM(CASE WHEN event_type = 'stopped' THEN 1 ELSE 0 END)
		FROM execution_logs WHERE message_id IN (`+ph+`) GROUP BY message_id`, args...)
	if err != nil {
		return nil, err
	}
	defer sr.Close()
	for sr.Next() {
		var lid int64
		var cnt int
		var finalCnt, doneCnt, stoppedCnt sql.NullInt64
		if err := sr.Scan(&lid, &cnt, &finalCnt, &doneCnt, &stoppedCnt); err != nil {
			return nil, err
		}
		out[fmt.Sprintf("%d", lid)] = LogSummaryItem{
			Count:        cnt,
			HasFinalText: finalCnt.Valid && finalCnt.Int64 > 0,
			HasDone:      doneCnt.Valid && doneCnt.Int64 > 0,
			HasStopped:   stoppedCnt.Valid && stoppedCnt.Int64 > 0,
		}
	}
	return out, sr.Err()
}

// RecentHistoryEntry 最近对话历史条目（用户输入 + 助手结果）
type RecentHistoryEntry struct {
	UserContent string
	Result      string
}

// GetRecentHistory 获取最近 N 次用户输入及其结果（默认用户，兼容旧调用）。
func GetRecentHistory(limit int) []RecentHistoryEntry {
	return GetRecentHistoryByUser("default", limit)
}

// GetRecentHistoryByUser 获取指定用户最近 N 次用户输入及其结果
// （从 chat_messages + execution_logs 查询）。
// 结果按时间正序返回；无最终结果的任务回退为该任务最近 5 条执行步骤。
func GetRecentHistoryByUser(userID string, limit int) []RecentHistoryEntry {
	if limit <= 0 {
		return nil
	}
	if userID == "" {
		userID = "default"
	}
	d := db.MustGet()

	// 最近 N 条用户消息（按时间倒序）
	rows, err := d.Query(`SELECT id, content FROM chat_messages
		WHERE user_id = ? AND role = 'user' AND content != ''
		ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()

	type userMsg struct {
		ID      int64
		Content string
	}
	var users []userMsg
	for rows.Next() {
		var m userMsg
		var content sql.NullString
		if err := rows.Scan(&m.ID, &content); err != nil {
			continue
		}
		if content.Valid {
			m.Content = content.String
		}
		users = append(users, m)
	}
	rows.Close()

	if len(users) == 0 {
		return nil
	}

	// 对每条用户消息，通过 parent_id 直接查找关联的助手消息
	entries := make([]RecentHistoryEntry, 0, len(users))
	for _, u := range users {
		var assistantID int64
		// 优先使用 parent_id 关联（新数据）
		err := d.QueryRow(`SELECT id FROM chat_messages
			WHERE parent_id = ? AND role = 'assistant'
			ORDER BY id ASC LIMIT 1`, u.ID).Scan(&assistantID)
		if err != nil {
			// 回退到旧逻辑：查找紧随其后的助手消息（旧数据没有 parent_id）
			err = d.QueryRow(`SELECT id FROM chat_messages
				WHERE user_id = ? AND id > ? AND role = 'assistant'
				ORDER BY id ASC LIMIT 1`, userID, u.ID).Scan(&assistantID)
			if err != nil {
				// 找不到关联助手消息：保留该对话条目，用占位说明替代结果，
				// 保证最近 N 次对话都能带入，不因缺结果被丢弃。
				entries = append(entries, RecentHistoryEntry{
					UserContent: u.Content,
					Result:      "（该对话无最终结果，且无步骤记录）",
				})
				continue
			}
		}

		// 从 execution_logs 获取 final_text（优先，因为是真正的最终回答）
		var result string
		var content sql.NullString
		if err := d.QueryRow(`SELECT content FROM execution_logs
			WHERE user_id = ? AND message_id = ? AND event_type = 'final_text'
			ORDER BY id DESC LIMIT 1`, userID, assistantID).Scan(&content); err == nil && content.Valid {
			result = content.String
		} else {
			// 回退到 chat_messages.content
			if err := d.QueryRow(`SELECT content FROM chat_messages WHERE id = ?`, assistantID).Scan(&content); err == nil && content.Valid {
				result = content.String
			}
		}
		// 该对话没有最终结果时，改用该助手消息最近 5 个执行步骤拼接，保证最近 N 次对话都能带入。
		if result == "" {
			result = getRecentStepsForHistory(userID, assistantID, 5)
		}
		if result == "" {
			result = "（该对话无最终结果，且无步骤记录）"
		}
		entries = append(entries, RecentHistoryEntry{UserContent: u.Content, Result: result})
	}

	// 反转为时间正序
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	return entries
}

// GetRecentHistoryExcluding 获取指定用户最近 N 次用户输入及其结果，并排除指定消息。
// excludeID 为当前正在处理的用户输入自身，用于避免历史记录里混入本次输入。
// 结果按时间正序返回；无最终结果的任务回退为该任务最近 5 条执行步骤。
func GetRecentHistoryExcluding(userID string, excludeID int64, limit int) []RecentHistoryEntry {
	if limit <= 0 {
		return nil
	}
	if userID == "" {
		userID = "default"
	}
	d := db.MustGet()

	// 最近 N 条用户消息（按时间倒序）；排除当前正在处理的用户输入自身
	query := "SELECT id, content FROM chat_messages WHERE user_id = ? AND role = 'user' AND content != ''"
	args := []any{userID}
	if excludeID > 0 {
		query += " AND id <> ?"
		args = append(args, excludeID)
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := d.Query(query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	type userMsg struct {
		ID      int64
		Content string
	}
	var users []userMsg
	for rows.Next() {
		var m userMsg
		var content sql.NullString
		if err := rows.Scan(&m.ID, &content); err != nil {
			continue
		}
		if content.Valid {
			m.Content = content.String
		}
		users = append(users, m)
	}
	rows.Close()

	if len(users) == 0 {
		return nil
	}

	// 对每条用户消息，通过 parent_id 直接查找关联的助手消息
	entries := make([]RecentHistoryEntry, 0, len(users))
	for _, u := range users {
		var assistantID int64
		err := d.QueryRow("SELECT id FROM chat_messages WHERE parent_id = ? AND role = 'assistant' ORDER BY id ASC LIMIT 1", u.ID).Scan(&assistantID)
		if err != nil {
			err = d.QueryRow("SELECT id FROM chat_messages WHERE user_id = ? AND id > ? AND role = 'assistant' ORDER BY id ASC LIMIT 1", userID, u.ID).Scan(&assistantID)
			if err != nil {
				entries = append(entries, RecentHistoryEntry{
					UserContent: u.Content,
					Result:      "（该对话无最终结果，且无步骤记录）",
				})
				continue
			}
		}

		var result string
		var content sql.NullString
		if err := d.QueryRow("SELECT content FROM execution_logs WHERE user_id = ? AND message_id = ? AND event_type = 'final_text' ORDER BY id DESC LIMIT 1", userID, assistantID).Scan(&content); err == nil && content.Valid {
			result = content.String
		} else {
			if err := d.QueryRow("SELECT content FROM chat_messages WHERE id = ?", assistantID).Scan(&content); err == nil && content.Valid {
				result = content.String
			}
		}
		if result == "" {
			result = getRecentStepsForHistory(userID, assistantID, 5)
		}
		if result == "" {
			result = "（该对话无最终结果，且无步骤记录）"
		}
		entries = append(entries, RecentHistoryEntry{UserContent: u.Content, Result: result})
	}

	// 反转为时间正序
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	return entries
}

// getRecentStepsForHistory 查询指定助手消息最近 limit 个执行步骤，拼接为可读文本。
// 用于 GetRecentHistory 中「该对话没有最终结果」时的回退，返回空字符串表示无步骤。
func getRecentStepsForHistory(userID string, assistantID int64, limit int) string {
	if assistantID <= 0 || limit <= 0 {
		return ""
	}
	if userID == "" {
		userID = "default"
	}
	d := db.MustGet()
	rows, err := d.Query(`SELECT event_type, round, tool_name, tool_args, result, content, error
		FROM execution_logs
		WHERE user_id = ? AND message_id = ?
		  AND event_type IN ('action', 'observation', 'think', 'error')
		ORDER BY id DESC LIMIT ?`, userID, assistantID, limit)
	if err != nil {
		return ""
	}
	defer rows.Close()

	type stepInfo struct {
		eventType string
		round     int
		toolName  string
		toolArgs  string
		result    string
		content   string
		errMsg    string
	}
	var steps []stepInfo
	for rows.Next() {
		var s stepInfo
		var toolName, toolArgs, result, content, errMsg sql.NullString
		if scanErr := rows.Scan(&s.eventType, &s.round, &toolName, &toolArgs, &result, &content, &errMsg); scanErr != nil {
			continue
		}
		if toolName.Valid {
			s.toolName = toolName.String
		}
		if toolArgs.Valid {
			s.toolArgs = toolArgs.String
		}
		if result.Valid {
			s.result = result.String
		}
		if content.Valid {
			s.content = content.String
		}
		if errMsg.Valid {
			s.errMsg = errMsg.String
		}
		steps = append(steps, s)
	}
	if len(steps) == 0 {
		return ""
	}

	// 反转为时间正序
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}

	var b strings.Builder
	b.WriteString("（该对话无最终结果，以下为该对话最近步骤）\n")
	for i, s := range steps {
		fmt.Fprintf(&b, "%d. ", i+1)
		switch s.eventType {
		case "action":
			fmt.Fprintf(&b, "工具调用 %s", s.toolName)
			if s.toolArgs != "" {
				fmt.Fprintf(&b, " 参数: %s", s.toolArgs)
			}
			b.WriteString("\n")
		case "observation":
			fmt.Fprintf(&b, "工具结果 %s", s.toolName)
			if s.result != "" {
				fmt.Fprintf(&b, ": %s", s.result)
			}
			b.WriteString("\n")
		case "think":
			fmt.Fprintf(&b, "思考: %s\n", s.content)
		case "error":
			fmt.Fprintf(&b, "错误: %s\n", s.errMsg)
		}
	}
	return strings.TrimSpace(b.String())
}

// GetPreviousStepInfo 获取用户消息之前关联的助手消息的最新步骤信息（用于服务重启恢复）。
// 查找通过 parent_id 关联到 userMessageID 的旧助手消息（可能有多个，每次重试都创建新的），
// 获取最新的助手消息下最新的 limit 条执行步骤，格式化为可注入 LLM 的文本。
// 返回空字符串表示没有之前的步骤（首次执行）。
func GetPreviousStepInfo(userMessageID int64, limit int) string {
	if userMessageID <= 0 || limit <= 0 {
		return ""
	}
	d := db.MustGet()

	// 查找通过 parent_id 关联到该用户消息的助手消息（可能有多个，取最新一条）
	var oldAssistantID int64
	err := d.QueryRow(`SELECT id FROM chat_messages
		WHERE parent_id = ? AND role = 'assistant'
		ORDER BY id DESC LIMIT 1`, userMessageID).Scan(&oldAssistantID)
	if err != nil {
		// 没有旧的助手消息，说明是首次执行
		return ""
	}

	// 查询该旧助手消息的最新 N 条执行步骤（按 id 倒序，取最近的）
	rows, err := d.Query(`SELECT event_type, round, tool_name, tool_args, result, content, error
		FROM execution_logs
		WHERE user_id = 'default' AND message_id = ?
		  AND event_type IN ('action', 'observation', 'think', 'error')
		ORDER BY id DESC LIMIT ?`, oldAssistantID, limit)
	if err != nil {
		return ""
	}
	defer rows.Close()

	type stepInfo struct {
		eventType string
		round     int
		toolName  string
		toolArgs  string
		result    string
		content   string
		errMsg    string
	}
	var steps []stepInfo
	for rows.Next() {
		var s stepInfo
		var toolName, toolArgs, result, content, errMsg sql.NullString
		if scanErr := rows.Scan(&s.eventType, &s.round, &toolName, &toolArgs, &result, &content, &errMsg); scanErr != nil {
			continue
		}
		if toolName.Valid {
			s.toolName = toolName.String
		}
		if toolArgs.Valid {
			s.toolArgs = toolArgs.String
		}
		if result.Valid {
			s.result = result.String
		}
		if content.Valid {
			s.content = content.String
		}
		if errMsg.Valid {
			s.errMsg = errMsg.String
		}
		steps = append(steps, s)
	}
	if len(steps) == 0 {
		return ""
	}

	// 反转为时间正序
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}

	// 格式化为文本
	var b strings.Builder
	b.WriteString("\n\n## ⚠️ 服务重启恢复提示\n")
	b.WriteString("**系统在之前的执行过程中发生了重启**。以下是该用户输入之前已经执行的最后几步操作，请基于这些上下文继续执行未完成的任务（不要重复已完成的操作）：\n\n")
	for i, s := range steps {
		fmt.Fprintf(&b, "### 之前的步骤 %d（第 %d 轮）\n", i+1, s.round)
		switch s.eventType {
		case "action":
			fmt.Fprintf(&b, "- **工具调用**: %s\n", s.toolName)
			if s.toolArgs != "" {
				fmt.Fprintf(&b, "- **参数**: %s\n", s.toolArgs)
			}
		case "observation":
			fmt.Fprintf(&b, "- **工具结果**: %s", s.toolName)
			if s.result != "" {
				fmt.Fprintf(&b, "\n- **结果**: %s", s.result)
			}
			fmt.Fprintf(&b, "\n")
		case "think":
			if s.content != "" {
				fmt.Fprintf(&b, "- **思考**: %s\n", s.content)
			}
		case "error":
			fmt.Fprintf(&b, "- **错误**: %s\n", s.errMsg)
		}
		b.WriteString("\n")
	}
	b.WriteString("请继续执行之前的任务，不要重复上述已完成的操作。")
	return b.String()
}

// GetIncompleteAssistantMessage 查找某条用户消息下「未完成」的助手消息。
//
// 用途：服务重启恢复执行时，应复用宕机前那条未跑完的助手消息，继续在其下追加步骤，
// 而不是每次恢复都新建一条助手消息。否则同一条用户输入会散落 A1/A2/A3… 多条助手消息，
// 前端只绑定最新一条，导致「恢复后的步骤看不到宕机前的步骤」。
//
// 判定「未完成」：该助手消息没有任何 done / final_text / stopped 终止事件。
// 若最近一条助手消息已带终止事件（正常结束或用户主动停止），说明这轮已结束，返回 0（调用方应新建）。
//
// 返回：可复用的助手消息 ID；无则不返回 0。
func GetIncompleteAssistantMessage(userMessageID int64) int64 {
	if userMessageID <= 0 {
		return 0
	}
	d := db.MustGet()

	// 取该用户消息下最新一条助手消息（助手消息已迁移到 assistant_messages 表）
	var assistantID int64
	err := d.QueryRow(`SELECT id FROM assistant_messages
		WHERE user_message_id = ?
		ORDER BY id DESC LIMIT 1`, userMessageID).Scan(&assistantID)
	if err != nil {
		return 0
	}

	// 该助手消息是否已有终止事件
	var exists int
	err = d.QueryRow(`SELECT 1 FROM execution_logs
		WHERE user_id = 'default' AND message_id = ?
		  AND event_type IN ('done', 'final_text', 'stopped') LIMIT 1`,
		assistantID).Scan(&exists)
	if err == nil {
		// 已有终止事件，说明这轮已结束，不能复用
		return 0
	}
	if err != sql.ErrNoRows {
		return 0
	}

	// 无终止事件：这是被中断的助手消息，可复用
	return assistantID
}

// ==================== 附件管理 ====================

// CreateAttachment 创建附件
func CreateAttachment(messageID int64, fileName, fileType, mimeType string, fileSize int64, storageURL *string) (int64, error) {
	d := db.MustGet()
	var su any
	if storageURL != nil {
		su = *storageURL
	}
	res, err := d.Exec(`INSERT INTO message_attachments (message_id, file_name, file_type, mime_type, file_size, storage_url)
		VALUES (?, ?, ?, ?, ?, ?)`, messageID, fileName, fileType, mimeType, fileSize, su)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetMessageAttachments 获取消息的附件
func GetMessageAttachments(messageID int64) ([]Attachment, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, file_name, file_type, mime_type, file_size, storage_url
		FROM message_attachments WHERE message_id = ?`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Attachment{}
	for rows.Next() {
		var a Attachment
		var su sql.NullString
		if err := rows.Scan(&a.ID, &a.FileName, &a.FileType, &a.MimeType, &a.FileSize, &su); err != nil {
			return nil, err
		}
		if su.Valid {
			a.StorageURL = su.String
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ==================== 执行日志管理 ====================

// ExecutionLogParams 创建执行日志的参数
type ExecutionLogParams struct {
	MessageID   int64
	EventType   string
	Round       int
	Content     string
	ToolName    string
	ToolArgs    string
	Description string
	Result      string
	Error       string
	TotalRounds int
	StartedAt   string
	CompletedAt string

	// ===== tool_result 专用（LLM 识别后的结构化结果） =====
	// ResultStored   原始工具结果是否已落库（nil 视为 true）
	// ResultSummary  LLM 识别后的结果摘要（stored=false 时唯一可检索内容）
	// ResultKeywords 关键词（JSON 数组字符串）
	// ResultFiles    涉及文件（JSON 数组字符串）
	// ResultMeta     其它元信息（JSON 对象字符串）
	ResultStored   *bool
	ResultSummary  string
	ResultKeywords string
	ResultFiles    string
	ResultMeta     string
}

// CreateExecutionLog 创建执行日志，返回自增 ID
func CreateExecutionLog(p ExecutionLogParams) (int64, error) {
	d := db.MustGet()
	nullIfEmpty := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	var totalRounds any
	if p.TotalRounds > 0 {
		totalRounds = p.TotalRounds
	}
	// result_stored 默认 1（历史日志/普通事件都按「已存储」处理）
	resultStored := 1
	if p.ResultStored != nil {
		if *p.ResultStored {
			resultStored = 1
		} else {
			resultStored = 0
		}
	}
	res, err := d.Exec(`INSERT INTO execution_logs
		(user_id, message_id, event_type, round, content, tool_name, tool_args, description,
		 status, result, error, total_rounds, started_at, completed_at,
		 result_stored, result_summary, result_keywords, result_files, result_meta)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"default", p.MessageID, p.EventType, p.Round,
		nullIfEmpty(p.Content), nullIfEmpty(p.ToolName), nullIfEmpty(p.ToolArgs), nullIfEmpty(p.Description),
		nil, nullIfEmpty(p.Result), nullIfEmpty(p.Error), totalRounds,
		nullIfEmpty(p.StartedAt), nullIfEmpty(p.CompletedAt),
		resultStored, nullIfEmpty(p.ResultSummary), nullIfEmpty(p.ResultKeywords), nullIfEmpty(p.ResultFiles), nullIfEmpty(p.ResultMeta))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// AppendStoppedLog 写入「已停止」标记日志。
//
// 用户点击停止按钮时调用，把该轮对话持久化标记为「已停止」，
// 前端据此在用户输入列表展示「已停止」状态（而非一直停留在「运行中」）。
// 同一条消息重复停止只写一次，避免重复标记。
func AppendStoppedLog(messageID int64, round int) error {
	d := db.MustGet()
	var exists int
	err := d.QueryRow(`SELECT 1 FROM execution_logs
		WHERE user_id = 'default' AND message_id = ? AND event_type = 'stopped' LIMIT 1`,
		messageID).Scan(&exists)
	if err == nil {
		return nil // 已存在停止标记
	}
	if err != sql.ErrNoRows {
		return err
	}

	_, err = CreateExecutionLog(ExecutionLogParams{

		MessageID:   messageID,
		EventType:   "stopped",
		Round:       round,
		Content:     "用户主动停止了该轮执行",
		CompletedAt: nowISO(),
	})
	return err
}

// ResetIncompleteTasksOnBoot 服务启动时，为上次运行中断（崩溃/强制关闭）的任务写入「已停止」标记。
//
// 判定条件：助手消息有执行日志，但缺少 done / final_text / stopped 终止事件。
// 前端据此在用户输入列表展示「已停止」状态（而非空白）。
//
// 重要例外：message_queue 中仍处于 waiting / evaluating / running 的队列项，其用户消息会在
// v2 调度器（scheduler_v2.go）启动时被 recoverStuckItemsV2 重置为 waiting 并重新执行。这类任务不是「中断」，
// 若在这里补写 stopped，前端会把正在恢复执行的任务误判为「已停止」，
// 进而跳过实时订阅与步骤加载（步骤区空白）。因此必须跳过这些用户消息下的助手消息。
func ResetIncompleteTasksOnBoot() error {
	d := db.MustGet()
	now := nowISO()

	// 找出有执行日志但缺少终止事件的助手消息。
	// 通过 parent_id 反查用户消息，排除仍待恢复执行的队列项。
	rows, err := d.Query(`
		SELECT el.message_id, COALESCE(MAX(el.round), 0)
		FROM execution_logs el
		WHERE el.event_type NOT IN ('done', 'final_text', 'stopped')
		  AND el.user_id = 'default'
		GROUP BY el.message_id
		HAVING COUNT(*) > 0
		   AND NOT EXISTS (
		       SELECT 1 FROM execution_logs e2
		       WHERE e2.user_id = 'default'
		         AND e2.message_id = el.message_id
		         AND e2.event_type IN ('done', 'final_text', 'stopped')
		   )
		   AND NOT EXISTS (
		       SELECT 1
		       FROM assistant_messages am
		       JOIN chat_messages um ON um.id = am.user_message_id
		       JOIN message_queue mq ON mq.message_id = am.user_message_id
		       WHERE am.id = el.message_id
		         AND um.state IN ('waiting', 'evaluating', 'running')
		   )`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type incompleteTask struct {
		messageID int64
		round     int
	}
	var tasks []incompleteTask
	for rows.Next() {
		var t incompleteTask
		if err := rows.Scan(&t.messageID, &t.round); err != nil {
			return err
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, t := range tasks {
		_, err := CreateExecutionLog(ExecutionLogParams{

			MessageID:   t.messageID,
			EventType:   "stopped",
			Round:       t.round,
			Content:     "服务重启，任务已中断",
			CompletedAt: now,
		})
		if err != nil {
			fmt.Printf("[TaskReset] 写入 stopped 日志失败 (msg=%d): %v\n", t.messageID, err)
		}
	}

	if len(tasks) > 0 {
		fmt.Printf("[TaskReset] 已标记 %d 个中断任务为已停止\n", len(tasks))
	}
	return nil
}

// GetSessionExecutionLogs 获取会话的所有执行日志
func GetSessionExecutionLogs() ([]ExecutionLog, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, message_id, event_type, round, content, tool_name, tool_args, description,
		status, result, error, total_rounds, started_at, completed_at, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE user_id = 'default' ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ExecutionLog{}
	for rows.Next() {
		var l ExecutionLog
		var content, toolName, toolArgs, description, status, result, errText, startedAt, completedAt sql.NullString
		var totalRounds sql.NullInt64
		var resultStored sql.NullInt64
		var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
		if err := rows.Scan(&l.ID, &l.MessageID, &l.EventType, &l.Round, &content, &toolName, &toolArgs, &description,
			&status, &result, &errText, &totalRounds, &startedAt, &completedAt, &l.CreatedAt,
			&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta); err != nil {
			return nil, err
		}
		l.Content = nullStr(content)
		l.ToolName = nullStr(toolName)
		l.ToolArgs = nullStr(toolArgs)
		l.Description = nullStr(description)
		l.Status = nullStr(status)
		l.Result = nullStr(result)
		l.Error = nullStr(errText)
		if totalRounds.Valid {
			l.TotalRounds = totalRounds.Int64
		}
		l.StartedAt = nullStr(startedAt)
		l.CompletedAt = nullStr(completedAt)
		fillToolResultFields(&l, resultStored, resultSummary, resultKeywords, resultFiles, resultMeta)
		out = append(out, l)
	}
	return out, rows.Err()
}

// GetExecutionLogsByMessage 获取指定消息的执行日志明细（历史回看"查看推理过程"按需加载）
// 限制最多返回 500 条日志，避免单条消息日志过多导致内存溢出/黑屏。
func GetExecutionLogsByMessage(messageID int64) ([]ExecutionLog, error) {
	d := db.MustGet()

	// 恢复执行兼容：同一条用户输入可能因历史原因散落多条未完成的助手消息（M1/M2/M3…）。
	// 前端只绑定最新一条，若只按单条 message_id 查询，会看不到更早碎片里的步骤。
	// 这里在同一父用户消息下、且有多条助手消息时，合并返回全部助手消息的执行日志（按 id 升序），
	// 保证步骤连续展示。parent_id 缺失（旧数据）时退化为只查单条，避免误合并。
	// 行数过多时按 id 倒序返回最近 500 条（历史回看关注最新执行），避免一次性返回全部导致内存爆炸。
	const maxLogsPerMessage = 500
	var parentID int64
	_ = d.QueryRow(`SELECT COALESCE(user_message_id, 0) FROM assistant_messages WHERE id = ?`,
		messageID).Scan(&parentID)

	var rows *sql.Rows
	var err error
	if parentID > 0 {
		rows, err = d.Query(`SELECT id, message_id, event_type, round, content, tool_name, tool_args, description,
			status, result, error, total_rounds, started_at, completed_at, created_at,
			result_stored, result_summary, result_keywords, result_files, result_meta
			FROM execution_logs
			WHERE user_id = 'default' AND message_id IN (
				SELECT id FROM assistant_messages WHERE user_message_id = ?
			)
			ORDER BY id DESC LIMIT ?`, parentID, maxLogsPerMessage)
	} else {
		rows, err = d.Query(`SELECT id, message_id, event_type, round, content, tool_name, tool_args, description,
			status, result, error, total_rounds, started_at, completed_at, created_at,
			result_stored, result_summary, result_keywords, result_files, result_meta
			FROM execution_logs WHERE user_id = 'default' AND message_id = ?
			ORDER BY id DESC LIMIT ?`, messageID, maxLogsPerMessage)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ExecutionLog{}
	for rows.Next() {
		var l ExecutionLog
		var content, toolName, toolArgs, description, status, result, errText, startedAt, completedAt sql.NullString
		var totalRounds sql.NullInt64
		var resultStored sql.NullInt64
		var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
		if err := rows.Scan(&l.ID, &l.MessageID, &l.EventType, &l.Round, &content, &toolName, &toolArgs, &description,
			&status, &result, &errText, &totalRounds, &startedAt, &completedAt, &l.CreatedAt,
			&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta); err != nil {
			return nil, err
		}
		l.Content = nullStr(content)
		l.ToolName = nullStr(toolName)
		l.ToolArgs = nullStr(toolArgs)
		l.Description = nullStr(description)
		l.Status = nullStr(status)
		l.Result = nullStr(result)
		l.Error = nullStr(errText)
		if totalRounds.Valid {
			l.TotalRounds = totalRounds.Int64
		}
		l.StartedAt = nullStr(startedAt)
		l.CompletedAt = nullStr(completedAt)
		fillToolResultFields(&l, resultStored, resultSummary, resultKeywords, resultFiles, resultMeta)
		out = append(out, l)
	}

	// 查询时用 id DESC + LIMIT 只取最近 500 条；返回给前端前反转为 id 升序，
	// 保证步骤按执行先后顺序连续展示（否则会显示成倒序）。
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// fillToolResultFields 把 tool_result 专用列回填到 ExecutionLog。
// 历史日志（新增列之前写入）这些列为 NULL，此时 resultStored 保持 nil，
// 由前端按「未知」处理（不展示 storage 标记）。
func fillToolResultFields(l *ExecutionLog, stored sql.NullInt64, summary, keywords, files, meta sql.NullString) {
	if stored.Valid {
		l.ResultStored = stored.Int64 != 0
	}
	l.ResultSummary = nullStr(summary)
	l.ResultKeywords = nullStr(keywords)
	l.ResultFiles = nullStr(files)
	l.ResultMeta = nullStr(meta)
}

// GetFinalTexts 获取会话内所有消息的最终回答文本（messageId -> finalText），
// 用于补全内容为空的历史助手消息。
// 限制最多返回 1000 条，避免大量历史消息导致内存溢出。
func GetFinalTexts() (map[string]string, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT message_id, content FROM execution_logs
		WHERE user_id = 'default' AND event_type = 'final_text' AND content IS NOT NULL
		ORDER BY id DESC LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var messageID int64
		var content sql.NullString
		if err := rows.Scan(&messageID, &content); err != nil {
			return nil, err
		}
		if content.Valid && content.String != "" {
			// 同一消息可能有多条 final_text（极少见），保留最后一条
			out[fmt.Sprintf("%d", messageID)] = content.String
		}
	}
	return out, rows.Err()
}

func nullStr(ns sql.NullString) any {
	if ns.Valid {
		return ns.String
	}
	return nil
}

// SearchExecutionLogs 搜索执行日志（关键词匹配，用于 LLM 记忆检索）
type ExecutionLogHit struct {
	MessageID int64  `json:"messageId"`
	EventType string `json:"eventType"`
	Round     int    `json:"round"`
	Content   any    `json:"content"`
	ToolName  any    `json:"toolName"`
	Result    any    `json:"result"`
	CreatedAt string `json:"createdAt"`
}

// SearchExecutionLogs 按关键词搜索执行日志
func SearchExecutionLogs(keywords []string, limit int) ([]ExecutionLogHit, error) {
	if len(keywords) == 0 {
		return []ExecutionLogHit{}, nil
	}
	d := db.MustGet()

	where := ""
	args := []any{}
	for i, kw := range keywords {
		if i > 0 {
			where += " AND "
		}
		where += `(content LIKE ? OR tool_name LIKE ? OR result LIKE ? OR tool_args LIKE ?)`
		like := "%" + kw + "%"
		args = append(args, like, like, like, like)
	}
	args = append(args, limit)

	rows, err := d.Query(`SELECT message_id, event_type, round, content, tool_name, result, created_at
		FROM execution_logs WHERE `+where+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ExecutionLogHit{}
	for rows.Next() {
		var h ExecutionLogHit
		var content, toolName, result sql.NullString
		if err := rows.Scan(&h.MessageID, &h.EventType, &h.Round, &content, &toolName, &result, &h.CreatedAt); err != nil {
			return nil, err
		}
		h.Content = nullStr(content)
		h.ToolName = nullStr(toolName)
		h.Result = nullStr(result)
		out = append(out, h)
	}
	return out, rows.Err()
}

// ==================== 步骤语义检索（searchMemory scope=chat） ====================

// StepHit 步骤检索命中项
type StepHit struct {
	ID        int64  `json:"id"`
	MessageID int64  `json:"messageId"`
	EventType string `json:"eventType"`
	Round     int    `json:"round"`
	Content   string `json:"content"`
	ToolName  string `json:"toolName"`
	ToolArgs  string `json:"toolArgs"`
	Result    string `json:"result"`
	Error     string `json:"error"`
	CreatedAt string `json:"createdAt"`
	Score     int    `json:"score"`

	// ===== tool_result 专用 =====
	// ResultStored   原始工具结果是否已存储（false 时 Result 为空，仅 Summary 可检索）
	// ResultSummary  结果摘要
	// ResultKeywords 关键词（JSON 数组字符串）
	// ResultFiles    涉及文件（JSON 数组字符串）
	// ResultMeta     其它元信息（JSON 对象字符串）
	ResultStored   *bool  `json:"resultStored,omitempty"`
	ResultSummary  string `json:"resultSummary,omitempty"`
	ResultKeywords string `json:"resultKeywords,omitempty"`
	ResultFiles    string `json:"resultFiles,omitempty"`
	ResultMeta     string `json:"resultMeta,omitempty"`
}

// stopRunes 中文虚词/停用字（用于过滤无检索价值的关键词片段）
// 注意：只保留几乎不作为实词成分的纯虚词。'能'/'会'/'要'/'有'/'为'/'以'/'很'/'地'/'得'/'就'/'都'/'也'/'还'/'而'/'及'/'其'
// 等字经常出现在实词里（如"功能"/"能力"/"机会"/"需要"），若保留会把"用户登录功能"裁成"用户登录功"，故移除。
var stopRunes = map[rune]bool{
	'的': true, '了': true, '是': true, '在': true, '和': true, '与': true, '或': true,
	'等': true, '把': true, '被': true, '之': true, '我': true, '你': true,
	'他': true, '它': true, '这': true, '那': true, '个': true, '些': true, '么': true,
	'吗': true, '呢': true, '吧': true, '啊': true, '着': true, '从': true, '到': true,
	'对': true, '于': true, '并': true, '但': true, '如': true,
}

// isStopFragment 判断片段是否全为虚词（无检索价值）
func isStopFragment(s string) bool {
	if s == "" {
		return true
	}
	for _, r := range s {
		if !stopRunes[r] {
			return false
		}
	}
	return true
}

// trimStopRunes 裁剪片段首尾的虚词（"的结果" -> "结果"）
func trimStopRunes(s string) string {
	runes := []rune(s)
	start := 0
	for start < len(runes) && stopRunes[runes[start]] {
		start++
	}
	end := len(runes)
	for end > start && stopRunes[runes[end-1]] {
		end--
	}
	return string(runes[start:end])
}

// genericWords 中文高频泛词（疑问词/无检索价值的常用词），不参与检索，避免召回爆炸
var genericWords = map[string]bool{
	"结果": true, "问题": true, "内容": true, "什么": true, "如何": true, "怎么": true,
	"为什么": true, "可以": true, "需要": true, "使用": true, "进行": true, "方式": true,
	"方法": true, "一个": true, "这个": true, "那个": true, "以及": true, "或者": true,
	"但是": true, "还是": true, "其中": true, "所有": true, "全部": true, "其他": true,
	"方面": true, "相关": true, "情况": true, "时候": true, "现在": true, "已经": true,
	"没有": true, "不能": true, "可能": true, "应该": true, "必须": true, "我们": true,
	"你们": true, "他们": true, "这样": true, "那样": true, "这里": true, "那里": true,
	"之前": true, "之后": true, "上次": true, "最近": true, "太多": true, "一样": true,
	"关于": true, "对于": true, "存在": true, "表示": true, "说明": true, "显示": true,
	"要求": true, "帮助": true, "支持": true, "能否": true, "是否": true, "可以吗": true,
}

// isGenericWord 是否为无检索价值的泛词
func isGenericWord(k string) bool {
	if genericWords[k] {
		return true
	}
	// 2 字以内且全部为虚词
	if utf8.RuneCountInString(k) <= 2 && isStopFragment(k) {
		return true
	}
	return false
}

// SplitKeywords 关键词切分：英文按空格/标点，中文整段优先；仅在整段无效时才退化为 2-gram。
// 说明：早期版本无条件对所有中文片段做 2-gram 补充，导致一条自然语言 query 拆出十几个
// 高频 bigram（如「结果」「问题」），配合「任一命中即算命中」的打分，几乎能命中所有历史记录，
// 出现「召回过多且都是无关」的问题。现改为整段优先 + 泛词过滤，bigram 只在无有效整词时兜底。
func SplitKeywords(query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	// 按空白与常见中英文标点切分
	seps := []rune{' ', '\t', '\n', ',', '，', '。', '？', '！', '、', ';', '；', ':', '：',
		'(', ')', '（', '）', '[', ']', '【', '】', '"', '\'', '`', '/', '\\', '-', '_'}
	parts := strings.FieldsFunc(q, func(r rune) bool {
		for _, s := range seps {
			if r == s {
				return true
			}
		}
		return false
	})

	keywords := []string{}
	seen := map[string]bool{}
	add := func(k string) {
		if k == "" || seen[k] || isGenericWord(k) {
			return
		}
		seen[k] = true
		keywords = append(keywords, k)
	}

	for _, p := range parts {
		// 裁剪首尾虚词后再判断（"的结果" -> "结果"）
		trimmed := trimStopRunes(p)
		if utf8.RuneCountInString(trimmed) >= 2 && !isStopFragment(trimmed) {
			add(trimmed)
		}
	}
	if len(keywords) == 0 && utf8.RuneCountInString(q) >= 2 {
		add(q)
	}

	// 中文 2-gram 兜底：仅当整段切词没有产出任何有效关键词时才启用，
	// 避免「读取文件」被拆成「读取/取文/文件」这类过多短词造成召回爆炸。
	if len(keywords) == 0 {
		for _, seg := range cjkSegments(q) {
			runes := []rune(seg)
			for i := 0; i+2 <= len(runes); i++ {
				bg := string(runes[i : i+2])
				if isStopFragment(bg) || isGenericWord(bg) {
					continue
				}
				add(bg)
			}
		}
	}
	return keywords
}

// minKeywordHits 计算通过门槛所需的最少命中关键词数。
// 规则：至少命中一半关键词（向上取整）；关键词只有一个时命中 1 个即可。
func minKeywordHits(total int) int {
	if total <= 1 {
		return total
	}
	n := (total + 1) / 2
	if n < 2 {
		n = 2
	}
	return n
}

// cjkSegments 提取连续中文片段
func cjkSegments(s string) []string {
	out := []string{}
	var cur []rune
	flush := func() {
		if len(cur) >= 2 {
			out = append(out, string(cur))
		}
		cur = cur[:0]
	}
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fa5 {
			cur = append(cur, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

// SearchExecutionLogsBySession 按当前会话检索执行日志（供 searchMemory scope=chat 使用）。
// 默认按时间排序（最近的在前），有关键词命中时按相关度排序（同分按时间）。
// 支持按轮次上限过滤（roundTo）。excludeMsgID > 0 时排除指定消息的步骤。
func SearchExecutionLogsBySession(query string, limit int, roundTo int, excludeMsgID int64) ([]StepHit, error) {
	if limit <= 0 {
		limit = 8
	}
	d := db.MustGet()

	// 【OOM 修复】候选集在 SQL 层先用 LIMIT 截断，避免 execution_logs 表不断增长时整表拉进内存触发 OOM。
	candidateLimit := DefaultCandidateLimit
	if candidateLimit < limit*2 {
		candidateLimit = limit * 2
	}

	sqlStr := `SELECT id, message_id, event_type, round, content, tool_name, tool_args,
		result, error, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE user_id = 'default'`
	args := []any{}
	if roundTo > 0 {
		sqlStr += " AND round <= ?"
		args = append(args, roundTo)
	}
	if excludeMsgID > 0 {
		sqlStr += " AND (message_id IS NULL OR message_id != ?)"
		args = append(args, excludeMsgID)
	}
	sqlStr += " ORDER BY id DESC LIMIT ?"
	args = append(args, candidateLimit)

	rows, err := d.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	all := []StepHit{}
	for rows.Next() {
		var h StepHit
		var messageID sql.NullInt64
		var content, toolName, toolArgs, result, errText sql.NullString
		var resultStored sql.NullInt64
		var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
		if err := rows.Scan(&h.ID, &messageID, &h.EventType, &h.Round, &content, &toolName,
			&toolArgs, &result, &errText, &h.CreatedAt,
			&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta); err != nil {
			return nil, err
		}

		if messageID.Valid {
			h.MessageID = messageID.Int64
		}
		if content.Valid {
			h.Content = content.String
		}
		if toolName.Valid {
			h.ToolName = toolName.String
		}
		if toolArgs.Valid {
			h.ToolArgs = toolArgs.String
		}
		if result.Valid {
			h.Result = result.String
		}
		if errText.Valid {
			h.Error = errText.String
		}
		if resultStored.Valid {
			v := resultStored.Int64 != 0
			h.ResultStored = &v
		}
		if resultSummary.Valid {
			h.ResultSummary = resultSummary.String
		}
		if resultKeywords.Valid {
			h.ResultKeywords = resultKeywords.String
		}
		if resultFiles.Valid {
			h.ResultFiles = resultFiles.String
		}
		if resultMeta.Valid {
			h.ResultMeta = resultMeta.String
		}
		all = append(all, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return []StepHit{}, nil
	}

	keywords := SplitKeywords(query)
	if len(keywords) == 0 {
		// 无有效关键词（仅泛词/虚词）：不做兜底，直接返回空，避免返回一堆无关的最近步骤
		return []StepHit{}, nil
	}

	// 打分 + 覆盖率门槛
	// 注意：tool_result 步骤的原始结果始终完整落库（Result 非空）；
	// 同时把 ResultSummary / ResultKeywords / ResultFiles 纳入检索文本，摘要与关键词也能命中。
	// 关键：只有命中「足够多」的关键词（至少一半，且不少于 2 个除非仅 1 个关键词）才算命中，
	// 避免「任一关键词命中即算命中」导致大量无关记录被召回。
	requiredHits := minKeywordHits(len(keywords))
	matched := []StepHit{}
	for i := range all {
		text := strings.ToLower(all[i].Content + " " + all[i].ToolName + " " +
			all[i].ToolArgs + " " + all[i].Result + " " + all[i].Error + " " +
			all[i].ResultSummary + " " + all[i].ResultKeywords + " " + all[i].ResultFiles)
		score := 0
		hits := 0
		for _, kw := range keywords {
			if !strings.Contains(text, kw) {
				continue
			}
			hits++
			score += utf8.RuneCountInString(kw) * 2
			count := strings.Count(text, kw)
			if count > 5 {
				count = 5
			}
			score += count
		}
		all[i].Score = score
		if hits >= requiredHits {
			matched = append(matched, all[i])
		}
	}

	// 无命中也返回空（不再兜底返回最近步骤）
	if len(matched) == 0 {
		return []StepHit{}, nil
	}

	// 按分数降序（同分按 id 降序，最近的优先）
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Score != matched[j].Score {
			return matched[i].Score > matched[j].Score
		}
		return matched[i].ID > matched[j].ID
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, nil
}

// ==================== 统一对话检索（searchMemory scope=chat） ====================

// ChatMessageHit 对话消息检索命中项
type ChatMessageHit struct {
	MessageID int64  `json:"messageId"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"createdAt"`
	Score     int    `json:"score"`
}

// searchMsgs 按会话过滤查询 chat_messages，excludeMsgID > 0 时排除指定消息
func searchMsgs(keywords []string, limit int, excludeMsgID int64) []ChatMessageHit {

	d := db.MustGet()

	// 【OOM 修复】候选集在 SQL 层先用 LIMIT 截断，避免 chat_messages 表不断增长时整表拉进内存触发 OOM。
	candidateLimit := DefaultCandidateLimit
	if candidateLimit < limit*2 {
		candidateLimit = limit * 2
	}
	sqlStr := "SELECT id, role, content, created_at FROM chat_messages WHERE user_id = 'default'"
	args := []any{}
	if excludeMsgID > 0 {
		sqlStr += " AND id != ?"
		args = append(args, excludeMsgID)
	}
	sqlStr += " ORDER BY id DESC LIMIT ?"
	args = append(args, candidateLimit)

	rows, err := d.Query(sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var all []ChatMessageHit
	for rows.Next() {
		var h ChatMessageHit
		var content sql.NullString
		if err := rows.Scan(&h.MessageID, &h.Role, &content, &h.CreatedAt); err != nil {
			continue
		}
		if content.Valid {
			h.Content = content.String
		}
		all = append(all, h)
	}

	// 打分 + 覆盖率门槛（命中至少一半关键词才算命中，避免「任一命中」召回爆炸）
	requiredHits := minKeywordHits(len(keywords))
	matched := []ChatMessageHit{}
	for i := range all {
		text := strings.ToLower(all[i].Content)
		score := 0
		hits := 0
		for _, kw := range keywords {
			if !strings.Contains(text, kw) {
				continue
			}
			hits++
			score += utf8.RuneCountInString(kw) * 2
			count := strings.Count(text, kw)
			if count > 5 {
				count = 5
			}
			score += count
		}
		all[i].Score = score
		if hits >= requiredHits {
			matched = append(matched, all[i])
		}
	}

	// 无命中直接返回空：不再兜底返回「最近 3 条用户消息」，
	// 否则查不到时会把与 query 无关的最近消息当作结果返回。
	if len(matched) == 0 {
		return []ChatMessageHit{}
	}

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Score != matched[j].Score {
			return matched[i].Score > matched[j].Score
		}
		return matched[i].MessageID > matched[j].MessageID
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched
}

// GetCurrentMessageID 返回当前会话中最新的 assistant 消息 ID（即当前用户输入对应的消息）
func GetCurrentMessageID() int64 {
	d := db.MustGet()
	var id int64
	err := d.QueryRow("SELECT id FROM chat_messages WHERE user_id = 'default' AND role = 'assistant' ORDER BY id DESC LIMIT 1").Scan(&id)
	if err != nil {
		return 0
	}
	return id
}

// SearchChatUnified 统一搜索 chat_messages + execution_logs（供 searchMemory scope=chat 使用）。
// includeCurrent=false 时排除当前用户输入对应的消息和步骤，只返回历史内容。
func SearchChatUnified(query string, limit int, includeCurrent bool) ([]ChatMessageHit, []StepHit, error) {
	keywords := SplitKeywords(query)
	if len(keywords) == 0 {
		return nil, nil, nil
	}
	var excludeMsgID int64
	if !includeCurrent {
		excludeMsgID = GetCurrentMessageID()
	}
	msgs := searchMsgs(keywords, limit, excludeMsgID)
	steps, _ := SearchExecutionLogsBySession(query, limit, 0, excludeMsgID)
	return msgs, steps, nil
}

// ==================== 混合语义检索用的「全量候选」读取 ====================
//
// 说明：以下函数不做任何关键词过滤，直接读取全部候选记录，供 service 层
// 的混合语义检索（向量 + 关键词）统一打分；关键词过滤/向量召回的判定在
// service/memory_search.go 中完成。

// ==================== 混合语义检索用的「候选读取」（有上限） ====================
//
// 历史实现 ListChatMessagesAll / ListExecutionLogsAll 会把整张表读进内存并对
// 全部记录做向量化：数据量一旦上千（execution_logs 每次对话会新增几十条），
// 一次 searchMemory(scope=chat) 就要发几百次 embedding HTTP 请求，搜索卡死数分钟。
//
// 这里改为「有上限的候选集合」：
//   1) 先用关键词 SQL LIKE 预筛，命中久远内容（不受时间窗口限制）；
//   2) 命中不足 limit 时，再补最近的记录（保证最新的内容一定能被语义检索到）；
//   3) 总数严格不超过 limit，使后续向量化开销有界。

// DefaultCandidateLimit searchMemory 候选条数上限（chat 消息 / 执行步骤各自）
const DefaultCandidateLimit = 50

// escapeLike 转义 LIKE 模式中的通配符与转义符（配合 ESCAPE '\\' 使用）
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	s = strings.ReplaceAll(s, "_", "\\_")
	return s
}

// likePattern 生成 %kw% 形式的 LIKE 参数（全小写，与 LOWER(col) 匹配）
func likePattern(kw string) string {
	return "%" + escapeLike(strings.ToLower(kw)) + "%"
}

// ListChatMessagesCandidates 读取对话消息候选（有上限，避免全表 + 全量向量化）。
// keywords 非空时先做关键词 SQL 预筛（可命中久远内容），不足 limit 时用最近记录补足。
func ListChatMessagesCandidates(keywords []string, limit int, excludeMsgID int64) []ChatMessageHit {
	if limit <= 0 {
		limit = DefaultCandidateLimit
	}
	d := db.MustGet()
	baseWhere := "user_id = 'default'"
	baseArgs := []any{}
	if excludeMsgID > 0 {
		baseWhere += " AND id != ?"
		baseArgs = append(baseArgs, excludeMsgID)
	}

	out := []ChatMessageHit{}
	seen := map[int64]bool{}
	scan := func(sqlStr string, args []any, max int) {
		if max <= 0 {
			return
		}
		rows, err := d.Query(sqlStr, append(append([]any{}, args...), max)...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var h ChatMessageHit
			var content sql.NullString
			if err := rows.Scan(&h.MessageID, &h.Role, &content, &h.CreatedAt); err != nil {
				continue
			}
			if content.Valid {
				h.Content = content.String
			}
			if h.Content == "" || seen[h.MessageID] {
				continue
			}
			seen[h.MessageID] = true
			out = append(out, h)
		}
	}

	const msgCols = "SELECT id, role, content, created_at FROM chat_messages WHERE "
	if len(keywords) > 0 {
		conds := make([]string, 0, len(keywords))
		args := append([]any{}, baseArgs...)
		for _, kw := range keywords {
			conds = append(conds, "LOWER(content) LIKE ? ESCAPE '\\'")
			args = append(args, likePattern(kw))
		}
		sqlStr := msgCols + baseWhere + " AND (" + strings.Join(conds, " OR ") + ") ORDER BY id DESC LIMIT ?"
		scan(sqlStr, args, limit)
	}

	if len(out) < limit {
		sqlStr := msgCols + baseWhere + " ORDER BY id DESC LIMIT ?"
		scan(sqlStr, baseArgs, limit-len(out))
	}
	return out
}

// ListExecutionLogsCandidates 读取执行步骤候选（有上限，避免全表 + 全量向量化）。
func ListExecutionLogsCandidates(keywords []string, limit int, excludeMsgID int64) []StepHit {
	if limit <= 0 {
		limit = DefaultCandidateLimit
	}
	d := db.MustGet()
	baseWhere := "user_id = 'default'"
	baseArgs := []any{}
	if excludeMsgID > 0 {
		baseWhere += " AND (message_id IS NULL OR message_id != ?)"
		baseArgs = append(baseArgs, excludeMsgID)
	}

	out := []StepHit{}
	seen := map[int64]bool{}
	scan := func(sqlStr string, args []any, max int) {
		if max <= 0 {
			return
		}
		rows, err := d.Query(sqlStr, append(append([]any{}, args...), max)...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var h StepHit
			var messageID sql.NullInt64
			var content, toolName, toolArgs, result, errText sql.NullString
			var resultStored sql.NullInt64
			var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
			if err := rows.Scan(&h.ID, &messageID, &h.EventType, &h.Round, &content, &toolName,
				&toolArgs, &result, &errText, &h.CreatedAt,
				&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta); err != nil {
				continue
			}
			if seen[h.ID] {
				continue
			}
			seen[h.ID] = true
			if messageID.Valid {
				h.MessageID = messageID.Int64
			}
			if content.Valid {
				h.Content = content.String
			}
			if toolName.Valid {
				h.ToolName = toolName.String
			}
			if toolArgs.Valid {
				h.ToolArgs = toolArgs.String
			}
			if result.Valid {
				h.Result = result.String
			}
			if errText.Valid {
				h.Error = errText.String
			}
			if resultStored.Valid {
				v := resultStored.Int64 != 0
				h.ResultStored = &v
			}
			if resultSummary.Valid {
				h.ResultSummary = resultSummary.String
			}
			if resultKeywords.Valid {
				h.ResultKeywords = resultKeywords.String
			}
			if resultFiles.Valid {
				h.ResultFiles = resultFiles.String
			}
			if resultMeta.Valid {
				h.ResultMeta = resultMeta.String
			}
			out = append(out, h)
		}
	}

	const stepCols = `SELECT id, message_id, event_type, round, content, tool_name, tool_args,
		result, error, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE `
	if len(keywords) > 0 {
		conds := make([]string, 0, len(keywords))
		args := append([]any{}, baseArgs...)
		for _, kw := range keywords {
			p := likePattern(kw)
			conds = append(conds, "(LOWER(content) LIKE ? ESCAPE '\\' OR LOWER(tool_name) LIKE ? ESCAPE '\\' OR LOWER(result) LIKE ? ESCAPE '\\' OR LOWER(error) LIKE ? ESCAPE '\\' OR LOWER(result_summary) LIKE ? ESCAPE '\\')")
			args = append(args, p, p, p, p, p)
		}
		sqlStr := stepCols + baseWhere + " AND (" + strings.Join(conds, " OR ") + ") ORDER BY id DESC LIMIT ?"
		scan(sqlStr, args, limit)
	}

	if len(out) < limit {
		sqlStr := stepCols + baseWhere + " ORDER BY id DESC LIMIT ?"
		scan(sqlStr, baseArgs, limit-len(out))
	}
	return out
}
// ListExecutionLogsByMessageID 按 user input 消息 ID 查询该任务下的全部执行步骤（不回关键词过滤，按 id 倒序）。
// messageID 即 history-user-input 检索结果中「消息 ID」，用于 history-step 精确回查某次任务的步骤记录。
func ListExecutionLogsByMessageID(messageID int64, limit int) []StepHit {
	if messageID <= 0 {
		return []StepHit{}
	}
	if limit <= 0 {
		limit = DefaultCandidateLimit
	}
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, message_id, event_type, round, content, tool_name, tool_args,
		result, error, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE user_id = 'default' AND message_id = ? ORDER BY id DESC LIMIT ?`, messageID, limit)
	if err != nil {
		return []StepHit{}
	}
	defer rows.Close()

	out := []StepHit{}
	for rows.Next() {
		var h StepHit
		var mid sql.NullInt64
		var content, toolName, toolArgs, result, errText sql.NullString
		var resultStored sql.NullInt64
		var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
		if err := rows.Scan(&h.ID, &mid, &h.EventType, &h.Round, &content, &toolName,
			&toolArgs, &result, &errText, &h.CreatedAt,
			&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta); err != nil {
			continue
		}
		if mid.Valid {
			h.MessageID = mid.Int64
		}
		if content.Valid {
			h.Content = content.String
		}
		if toolName.Valid {
			h.ToolName = toolName.String
		}
		if toolArgs.Valid {
			h.ToolArgs = toolArgs.String
		}
		if result.Valid {
			h.Result = result.String
		}
		if errText.Valid {
			h.Error = errText.String
		}
		if resultStored.Valid {
			v := resultStored.Int64 != 0
			h.ResultStored = &v
		}
		if resultSummary.Valid {
			h.ResultSummary = resultSummary.String
		}
		if resultKeywords.Valid {
			h.ResultKeywords = resultKeywords.String
		}
		if resultFiles.Valid {
			h.ResultFiles = resultFiles.String
		}
		if resultMeta.Valid {
			h.ResultMeta = resultMeta.String
		}
		out = append(out, h)
	}
	return out
}


// ListChatMessagesAll 读取全部对话消息候选（供混合语义检索打分）。
// excludeMsgID > 0 时排除指定消息。
func ListChatMessagesAll(excludeMsgID int64) []ChatMessageHit {
	d := db.MustGet()
	sqlStr := "SELECT id, role, content, created_at FROM chat_messages WHERE user_id = 'default'"
	args := []any{}
	if excludeMsgID > 0 {
		sqlStr += " AND id != ?"
		args = append(args, excludeMsgID)
	}
	sqlStr += " ORDER BY id DESC"

	rows, err := d.Query(sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := []ChatMessageHit{}
	for rows.Next() {
		var h ChatMessageHit
		var content sql.NullString
		if err := rows.Scan(&h.MessageID, &h.Role, &content, &h.CreatedAt); err != nil {
			continue
		}
		if content.Valid {
			h.Content = content.String
		}
		if h.Content == "" {
			continue
		}
		out = append(out, h)
	}
	return out
}

// ListExecutionLogsAll 读取全部执行步骤候选（供混合语义检索打分）。
// excludeMsgID > 0 时排除指定消息的步骤。
func ListExecutionLogsAll(excludeMsgID int64) []StepHit {
	d := db.MustGet()

	sqlStr := `SELECT id, message_id, event_type, round, content, tool_name, tool_args,
		result, error, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE user_id = 'default'`
	args := []any{}
	if excludeMsgID > 0 {
		sqlStr += " AND (message_id IS NULL OR message_id != ?)"
		args = append(args, excludeMsgID)
	}
	sqlStr += " ORDER BY id DESC"

	rows, err := d.Query(sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := []StepHit{}
	for rows.Next() {
		var h StepHit
		var messageID sql.NullInt64
		var content, toolName, toolArgs, result, errText sql.NullString
		var resultStored sql.NullInt64
		var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
		if err := rows.Scan(&h.ID, &messageID, &h.EventType, &h.Round, &content, &toolName,
			&toolArgs, &result, &errText, &h.CreatedAt,
			&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta); err != nil {
			continue
		}
		if messageID.Valid {
			h.MessageID = messageID.Int64
		}
		if content.Valid {
			h.Content = content.String
		}
		if toolName.Valid {
			h.ToolName = toolName.String
		}
		if toolArgs.Valid {
			h.ToolArgs = toolArgs.String
		}
		if result.Valid {
			h.Result = result.String
		}
		if errText.Valid {
			h.Error = errText.String
		}
		if resultStored.Valid {
			v := resultStored.Int64 != 0
			h.ResultStored = &v
		}
		if resultSummary.Valid {
			h.ResultSummary = resultSummary.String
		}
		if resultKeywords.Valid {
			h.ResultKeywords = resultKeywords.String
		}
		if resultFiles.Valid {
			h.ResultFiles = resultFiles.String
		}
		if resultMeta.Valid {
			h.ResultMeta = resultMeta.String
		}
		out = append(out, h)
	}
	return out
}

// UpdateMessageProjectRemark 写入用户输入的项目归属与备注（持久化，供历史查询）。
func UpdateMessageProjectRemark(messageID int64, project, remark string) error {
	if messageID <= 0 {
		return nil
	}
	d := db.MustGet()
	_, err := d.Exec(`UPDATE chat_messages SET project = ?, remark = ? WHERE id = ?`, project, remark, messageID)
	return err
}

// GetMessageProjectRemark 读取用户输入的项目归属与备注。
func GetMessageProjectRemark(messageID int64) (project, remark string, err error) {
	if messageID <= 0 {
		return "", "", nil
	}
	d := db.MustGet()
	var p, r sql.NullString
	err = d.QueryRow(`SELECT project, remark FROM chat_messages WHERE id = ?`, messageID).Scan(&p, &r)
	if err == sql.ErrNoRows {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return p.String, r.String, nil
}

// UserTaskItem 用户消息任务条目（每个用户输入 = 一个任务）
type UserTaskItem struct {
	MessageID          int64  `json:"messageId"`
	UserContent        string `json:"userContent"`
	AssistantContent   string `json:"assistantContent"`
	AssistantMessageID int64  `json:"assistantMessageId,omitempty"` // 该用户消息对应最新一条助手消息 ID（用于加载执行步骤）
	RoundCount         int    `json:"roundCount"`
	State              string `json:"state,omitempty"` // 消息状态：waiting/evaluating/running/done/failed
	Project            string `json:"project"`
	Remark             string `json:"remark"`
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}

// ListUserTasks 返回某用户下全部「用户消息任务」。
// 每个用户输入 = 一个任务，附带其第一条 assistant 回复、执行步骤数（roundCount）、归属（project）、备注（remark）、时间。
// limit > 0 时仅返回最近 limit 条（按 id 倒序）；limit <= 0 表示不限制（如清空历史全量删除场景）。
func ListUserTasks(userID string, limit int) ([]UserTaskItem, error) {
	d := db.MustGet()
	uid := userID
	// 空串或 "*" 表示返回全部用户的任务（去 session 后按任务维度，不限定某用户）
	query := `SELECT
			m.id AS message_id,
			m.content AS user_content,
			m.created_at AS created_at,
			(SELECT a.content FROM assistant_messages a
				WHERE a.user_message_id = m.id
				ORDER BY a.id ASC LIMIT 1) AS assistant_content,
			(SELECT COUNT(*) FROM execution_logs l
				WHERE l.message_id IN (SELECT id FROM assistant_messages WHERE user_message_id = m.id)) AS round_count,
			m.state AS state,
			COALESCE(m.project, '') AS project,
			COALESCE(m.remark, '') AS remark
		FROM chat_messages m
		WHERE m.role = 'user' AND m.content != ''`
	var args []any
	if uid != "" && uid != "*" {
		query += ` AND m.user_id = ?`
		args = append(args, uid)
	}
	query += ` ORDER BY m.id DESC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []UserTaskItem{}
	for rows.Next() {
		var it UserTaskItem
		var assistantContent sql.NullString
		var roundCount sql.NullInt64
		var state sql.NullString
		if err := rows.Scan(&it.MessageID, &it.UserContent, &it.CreatedAt,
			&assistantContent, &roundCount, &state, &it.Project, &it.Remark); err != nil {
			return nil, err
		}
		if assistantContent.Valid {
			it.AssistantContent = assistantContent.String
		}
		if roundCount.Valid {
			it.RoundCount = int(roundCount.Int64)
		}
		if state.Valid {
			it.State = state.String
		}
		// 绑定最新助手消息 ID（兼容 assistant_messages 独立表 与 chat_messages(parent_id) 两种结构）
		it.AssistantMessageID = latestAssistantID(it.MessageID)
		out = append(out, it)
	}
	return out, rows.Err()
}

// latestAssistantID 返回某用户消息对应的最新一条助手消息 ID。
// 兼容两种数据结构：
//   - 新结构：助手消息存独立表 assistant_messages（user_message_id 关联）
//   - 旧结构：助手消息存 chat_messages（role='assistant' 且 parent_id=用户消息id）
func latestAssistantID(userMsgID int64) int64 {
	d := db.MustGet()
	// 尝试独立表 assistant_messages
	var amID int64
	err := d.QueryRow(`SELECT id FROM assistant_messages WHERE user_message_id = ? ORDER BY id DESC LIMIT 1`, userMsgID).Scan(&amID)
	if err == nil {
		return amID
	}
	// 回退1：chat_messages 中 role='assistant' 且 parent_id=userMsgID 的最新一条
	var cmID int64
	err = d.QueryRow(`SELECT id FROM chat_messages WHERE role = 'assistant' AND parent_id = ? ORDER BY id DESC LIMIT 1`, userMsgID).Scan(&cmID)
	if err == nil {
		return cmID
	}
	// 回退2：旧数据无 parent_id 关联，按 id 顺序找该用户消息之后最近的 assistant 消息
	// （与 GetRecentHistory 保持一致），确保历史任务也能拿到步骤锚点。
	err = d.QueryRow(`SELECT id FROM chat_messages WHERE user_id = 'default' AND role = 'assistant' AND id > ? ORDER BY id ASC LIMIT 1`, userMsgID).Scan(&cmID)
	if err == nil {
		return cmID
	}
	return 0
}

// GetTaskDetail 按任务（用户消息）ID 获取单条任务的完整详情。
// 彻底去 session 概念：按 message_id 精确定位，不依赖任何会话。
func GetTaskDetail(messageID int64) (*SessionDetail, error) {
	d := db.MustGet()
	// 1. 用户消息
	var m Message
	var content, state, project, remark, parts sql.NullString
	err := d.QueryRow(`SELECT id, role, content, content_parts, state, created_at, project, remark FROM chat_messages WHERE id = ? AND role = 'user'`, messageID).
		Scan(&m.ID, &m.Role, &content, &parts, &state, &m.CreatedAt, &project, &remark)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if content.Valid {
		m.Content = content.String
	}
	// content_parts 非空时还原为多模态内容数组（数组）
	if parts.Valid && strings.TrimSpace(parts.String) != "" {
		var arr []map[string]any
		if json.Unmarshal([]byte(parts.String), &arr) == nil {
			m.ContentParts = arr
			m.Content = arr
		}
	}
	m.State = "done"
	if state.Valid {
		m.State = state.String
	}
	if project.Valid {
		m.Project = project.String
	}
	if remark.Valid {
		m.Remark = remark.String
	}

	// 2. 该任务的全部助手消息（独立表 assistant_messages，旧库回退 chat_messages(parent_id)）
	assistantIDs := []int64{}
	assistantSiblingIDs := []int64{}
	rows, err := d.Query(`SELECT id, user_message_id FROM assistant_messages WHERE user_message_id = ? ORDER BY id ASC`, messageID)
	if err != nil {
		// 旧库无 assistant_messages 表（助手消息仍存 chat_messages，parent_id 关联）：回退查询
		rows, err = d.Query(`SELECT id, parent_id FROM chat_messages WHERE role = 'assistant' AND parent_id = ? ORDER BY id ASC`, messageID)
		if err != nil {
			return nil, err
		}
	}
	for rows.Next() {
		var id, umID int64
		if err := rows.Scan(&id, &umID); err != nil {
			rows.Close()
			return nil, err
		}
		assistantIDs = append(assistantIDs, id)
		assistantSiblingIDs = append(assistantSiblingIDs, id)
	}
	rows.Close()

	// 3. 组装会话详情（用户消息 + 助手消息），并绑定最后一条助手消息
	s := &SessionDetail{ID: fmt.Sprintf("%d", messageID), CreatedAt: m.CreatedAt, UpdatedAt: m.CreatedAt}
	atts, _ := GetMessageAttachments(m.ID)
	m.Attachments = atts
	s.Messages = []Message{m}
	if len(assistantIDs) > 0 {
		s.Messages[0].AssistantMessageID = assistantIDs[len(assistantIDs)-1]
	}

	// 4. 日志摘要：以 execution_logs 真实 message_id 为 key
	s.LogSummary = map[string]LogSummaryItem{}
	ids := append([]int64{messageID}, assistantSiblingIDs...)
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	sr, err := d.Query(`SELECT message_id,
		COUNT(*),
		SUM(CASE WHEN event_type = 'final_text' THEN 1 ELSE 0 END),
		SUM(CASE WHEN event_type = 'done' THEN 1 ELSE 0 END),
		SUM(CASE WHEN event_type = 'stopped' THEN 1 ELSE 0 END)
		FROM execution_logs WHERE message_id IN (`+ph+`) GROUP BY message_id`, args...)
	if err != nil {
		return nil, err
	}
	for sr.Next() {
		var lid int64
		var cnt int
		var finalCnt, doneCnt, stoppedCnt sql.NullInt64
		if err := sr.Scan(&lid, &cnt, &finalCnt, &doneCnt, &stoppedCnt); err != nil {
			sr.Close()
			return nil, err
		}
		s.LogSummary[fmt.Sprintf("%d", lid)] = LogSummaryItem{
			Count:        cnt,
			HasFinalText: finalCnt.Valid && finalCnt.Int64 > 0,
			HasDone:      doneCnt.Valid && doneCnt.Int64 > 0,
			HasStopped:   stoppedCnt.Valid && stoppedCnt.Int64 > 0,
		}
	}
	sr.Close()

	return s, nil
}