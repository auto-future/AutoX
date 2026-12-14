// Package dao 提供数据库访问层，封装所有 SQL 操作。
package dao

import (
	"database/sql"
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

// ==================== 会话管理 ====================

// SessionSummary 会话列表项
type SessionSummary struct {
	ID           string `json:"id"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
	MessageCount int    `json:"messageCount"`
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

// CreateSession 创建会话
func CreateSession(sessionID string) error {
	d := db.MustGet()
	now := nowISO()
	_, err := d.Exec(`INSERT INTO chat_sessions (id, created_at, updated_at) VALUES (?, ?, ?)`,
		sessionID, now, now)
	return err
}

// EnsureSession 确保会话存在，已存在则忽略
func EnsureSession(sessionID string) {
	if sessionID == "" {
		return
	}
	d := db.MustGet()
	now := nowISO()
	_, _ = d.Exec(`INSERT OR IGNORE INTO chat_sessions (id, created_at, updated_at) VALUES (?, ?, ?)`,
		sessionID, now, now)
}

// ListSessions 获取会话列表（不含消息体）
func ListSessions() ([]SessionSummary, error) {
	d := db.MustGet()
	rows, err := d.Query(`
		SELECT s.id, s.created_at, s.updated_at, COUNT(m.id)
		FROM chat_sessions s
		LEFT JOIN chat_messages m ON m.session_id = s.id
		GROUP BY s.id
		ORDER BY s.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []SessionSummary{}
	for rows.Next() {
		var s SessionSummary
		if err := rows.Scan(&s.ID, &s.CreatedAt, &s.UpdatedAt, &s.MessageCount); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetSession 获取会话详情（含消息、附件、执行日志）。不存在返回 nil。
func GetSession(sessionID string) (*SessionDetail, error) {
	d := db.MustGet()

	var s SessionDetail
	err := d.QueryRow(`SELECT id, created_at, updated_at FROM chat_sessions WHERE id = ?`, sessionID).
		Scan(&s.ID, &s.CreatedAt, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	// 消息（按自增 id 排序，保证插入顺序）
	rows, err := d.Query(`SELECT id, role, content, state, created_at, parent_id, project, remark FROM chat_messages WHERE session_id = ? ORDER BY id ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	s.Messages = []Message{}
	for rows.Next() {
		var m Message
		var content sql.NullString
		var state sql.NullString
		var parentID sql.NullInt64
		var project, remark sql.NullString
		if err := rows.Scan(&m.ID, &m.Role, &content, &state, &m.CreatedAt, &parentID, &project, &remark); err != nil {
			rows.Close()
			return nil, err
		}
		if content.Valid {
			m.Content = content.String
		}
		if state.Valid {
			m.State = state.String
		} else {
			m.State = "done" // 默认状态
		}
		if parentID.Valid {
			m.ParentID = parentID.Int64
		}
		if project.Valid {
			m.Project = project.String
		}
		if remark.Valid {
			m.Remark = remark.String
		}
		s.Messages = append(s.Messages, m)
	}
	rows.Close()

	// 为每条用户消息绑定真实助手消息 ID。
	// 先按 parent_id 精确关联；旧数据没有 parent_id 时，回退到紧随其后的 assistant。
	parentToAssistant := map[int64][]int64{}
	for _, m := range s.Messages {
		if m.Role == "assistant" && m.ParentID > 0 {
			parentToAssistant[m.ParentID] = append(parentToAssistant[m.ParentID], m.ID)
		}
	}
	for i := range s.Messages {
		if s.Messages[i].Role != "user" {
			continue
		}
		if ids := parentToAssistant[s.Messages[i].ID]; len(ids) > 0 {
			// 同一条用户输入可能被重试并产生多个助手消息，步骤区域应看最新一次执行。
			s.Messages[i].AssistantMessageID = ids[len(ids)-1]
			continue
		}
		for j := i + 1; j < len(s.Messages); j++ {
			if s.Messages[j].Role == "assistant" {
				s.Messages[i].AssistantMessageID = s.Messages[j].ID
				break
			}
		}
	}

	// 附件
	for i := range s.Messages {
		atts, err := GetMessageAttachments(s.Messages[i].ID)
		if err != nil {
			return nil, err
		}
		s.Messages[i].Attachments = atts
	}

	// 执行日志摘要：只返回每条消息的日志条数与是否含最终回答标记。
	// 明细由 GetExecutionLogsByMessage() 按消息按需拉取，避免全量返回导致接口超时。
	summaryRows, err := d.Query(`SELECT message_id, COUNT(*) AS cnt,
		SUM(CASE WHEN event_type = 'final_text' THEN 1 ELSE 0 END) AS final_cnt,
		SUM(CASE WHEN event_type = 'done' THEN 1 ELSE 0 END) AS done_cnt,
		SUM(CASE WHEN event_type = 'stopped' THEN 1 ELSE 0 END) AS stopped_cnt
		FROM execution_logs WHERE session_id = ? AND message_id IS NOT NULL
		GROUP BY message_id`, sessionID)
	if err != nil {
		return nil, err
	}
	s.LogSummary = map[string]LogSummaryItem{}
	for summaryRows.Next() {
		var messageID int64
		var cnt int
		var finalCnt, doneCnt, stoppedCnt sql.NullInt64
		if err := summaryRows.Scan(&messageID, &cnt, &finalCnt, &doneCnt, &stoppedCnt); err != nil {
			summaryRows.Close()
			return nil, err
		}
		s.LogSummary[fmt.Sprintf("%d", messageID)] = LogSummaryItem{
			Count:        cnt,
			HasFinalText: finalCnt.Valid && finalCnt.Int64 > 0,
			HasDone:      doneCnt.Valid && doneCnt.Int64 > 0,
			HasStopped:   stoppedCnt.Valid && stoppedCnt.Int64 > 0,
		}
	}
	summaryRows.Close()

	// 二次校正：同一条用户输入可能被重试多次而产生多个助手消息。
	// 默认绑定的是最新一条，但最新一条可能只是被中断的「已停止」记录，
	// 而真正成功执行（done / final_text）的是更早的一条。
	// 此时应改绑到「有完成标志的最后一条」，保证步骤区展示的是完整执行过程。
	hasFinished := func(msgID int64) bool {
		it, ok := s.LogSummary[fmt.Sprintf("%d", msgID)]
		return ok && (it.HasDone || it.HasFinalText)
	}
	for i := range s.Messages {
		if s.Messages[i].Role != "user" {
			continue
		}
		ids := parentToAssistant[s.Messages[i].ID]
		if len(ids) <= 1 {
			continue
		}
		if hasFinished(s.Messages[i].AssistantMessageID) {
			continue
		}
		for k := len(ids) - 1; k >= 0; k-- {
			if hasFinished(ids[k]) {
				s.Messages[i].AssistantMessageID = ids[k]
				break
			}
		}
	}
	return &s, nil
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
func DeleteMessagePair(sessionID string, userMessageID int64) ([]int64, error) {
	d := db.MustGet()

	// 校验该消息属于此会话且是用户消息
	var role string
	err := d.QueryRow(`SELECT role FROM chat_messages WHERE id = ? AND session_id = ?`,
		userMessageID, sessionID).Scan(&role)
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
		WHERE session_id = ? AND id > ? AND role = 'assistant'
		ORDER BY id ASC LIMIT 1`, sessionID, userMessageID).Scan(&assistantID)
	if err == nil {
		ids = append(ids, assistantID)
	} else if err != sql.ErrNoRows {
		return nil, err
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+1)
	args = append(args, sessionID)
	for _, id := range ids {
		args = append(args, id)
	}

	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// 执行日志
	if _, err := tx.Exec(`DELETE FROM execution_logs WHERE session_id = ? AND message_id IN (`+placeholders+`)`, args...); err != nil {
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
	if _, err := tx.Exec(`DELETE FROM chat_messages WHERE session_id = ? AND id IN (`+placeholders+`)`, args...); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

// DeleteSession 删除会话（级联删除消息与日志）
func DeleteSession(sessionID string) error {
	d := db.MustGet()
	_, err := d.Exec(`DELETE FROM chat_sessions WHERE id = ?`, sessionID)
	return err
}

// ClearAllSessions 清空所有会话
func ClearAllSessions() error {
	d := db.MustGet()
	_, err := d.Exec(`DELETE FROM chat_sessions`)
	return err
}

// ==================== 消息管理 ====================

// CreateMessage 创建消息，返回自增 ID
func CreateMessage(sessionID, role string, content *string) (int64, error) {
	return CreateMessageWithParent(sessionID, role, content, 0)
}

// CreateMessageWithParent 创建消息并关联父消息（助手消息关联用户消息 ID）
func CreateMessageWithParent(sessionID, role string, content *string, parentID int64) (int64, error) {
	d := db.MustGet()
	var c any
	if content != nil {
		c = *content
	}
	var res sql.Result
	var err error
	if parentID > 0 {
		res, err = d.Exec(`INSERT INTO chat_messages (session_id, role, content, state, parent_id) VALUES (?, ?, ?, 'done', ?)`,
			sessionID, role, c, parentID)
	} else {
		res, err = d.Exec(`INSERT INTO chat_messages (session_id, role, content, state) VALUES (?, ?, ?, 'done')`,
			sessionID, role, c)
	}
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetLatestMessage 获取会话中指定角色的最新消息
func GetLatestMessage(sessionID, role string) (*SessionMessage, error) {
	d := db.MustGet()
	var m SessionMessage
	var content sql.NullString
	err := d.QueryRow(`SELECT id, role, content, created_at FROM chat_messages 
		WHERE session_id = ? AND role = ? ORDER BY id DESC LIMIT 1`,
		sessionID, role).Scan(&m.ID, &m.Role, &content, &m.CreatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	m.Content = content.String
	return &m, nil
}

// UpdateMessageContent 更新消息内容
func UpdateMessageContent(messageID int64, content string) error {
	d := db.MustGet()
	_, err := d.Exec(`UPDATE chat_messages SET content = ? WHERE id = ?`, content, messageID)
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

// GetSessionMessages 获取会话的所有消息
func GetSessionMessages(sessionID string) ([]SessionMessage, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, role, content, created_at FROM chat_messages WHERE session_id = ? ORDER BY id ASC`, sessionID)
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

// RecentHistoryEntry 最近对话历史条目（用户输入 + 助手结果）
type RecentHistoryEntry struct {
	UserContent string
	Result      string
}

// GetRecentHistory 获取最近 N 次用户输入及其结果（从 chat_messages + execution_logs 查询）
func GetRecentHistory(sessionID string, limit int) []RecentHistoryEntry {
	if sessionID == "" || limit <= 0 {
		return nil
	}
	d := db.MustGet()

	// 最近 N 条用户消息（按时间倒序）
	rows, err := d.Query(`SELECT id, content FROM chat_messages
		WHERE session_id = ? AND role = 'user' AND content != ''
		ORDER BY id DESC LIMIT ?`, sessionID, limit)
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
				WHERE session_id = ? AND id > ? AND role = 'assistant'
				ORDER BY id ASC LIMIT 1`, sessionID, u.ID).Scan(&assistantID)
			if err != nil {
				continue
			}
		}

		// 从 execution_logs 获取 final_text（优先，因为是真正的最终回答）
		var result string
		var content sql.NullString
		if err := d.QueryRow(`SELECT content FROM execution_logs
			WHERE session_id = ? AND message_id = ? AND event_type = 'final_text'
			ORDER BY id DESC LIMIT 1`, sessionID, assistantID).Scan(&content); err == nil && content.Valid {
			result = content.String
		} else {
			// 回退到 chat_messages.content
			if err := d.QueryRow(`SELECT content FROM chat_messages WHERE id = ?`, assistantID).Scan(&content); err == nil && content.Valid {
				result = content.String
			}
		}
		if result == "" {
			continue
		}
		entries = append(entries, RecentHistoryEntry{UserContent: u.Content, Result: result})
	}

	// 反转为时间正序
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	return entries
}

// GetPreviousStepInfo 获取用户消息之前关联的助手消息的最新步骤信息（用于服务重启恢复）。
// 查找通过 parent_id 关联到 userMessageID 的旧助手消息（可能有多个，每次重试都创建新的），
// 获取最新的助手消息下最新的 limit 条执行步骤，格式化为可注入 LLM 的文本。
// 返回空字符串表示没有之前的步骤（首次执行）。
func GetPreviousStepInfo(sessionID string, userMessageID int64, limit int) string {
	if sessionID == "" || userMessageID <= 0 || limit <= 0 {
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
		WHERE session_id = ? AND message_id = ?
		  AND event_type IN ('action', 'observation', 'think', 'error')
		ORDER BY id DESC LIMIT ?`, sessionID, oldAssistantID, limit)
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
func GetIncompleteAssistantMessage(sessionID string, userMessageID int64) int64 {
	if sessionID == "" || userMessageID <= 0 {
		return 0
	}
	d := db.MustGet()

	// 取该用户消息下最新一条助手消息
	var assistantID int64
	err := d.QueryRow(`SELECT id FROM chat_messages
		WHERE session_id = ? AND parent_id = ? AND role = 'assistant'
		ORDER BY id DESC LIMIT 1`, sessionID, userMessageID).Scan(&assistantID)
	if err != nil {
		return 0
	}

	// 该助手消息是否已有终止事件
	var exists int
	err = d.QueryRow(`SELECT 1 FROM execution_logs
		WHERE session_id = ? AND message_id = ?
		  AND event_type IN ('done', 'final_text', 'stopped') LIMIT 1`,
		sessionID, assistantID).Scan(&exists)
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
	SessionID   string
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
		(session_id, message_id, event_type, round, content, tool_name, tool_args, description,
		 status, result, error, total_rounds, started_at, completed_at,
		 result_stored, result_summary, result_keywords, result_files, result_meta)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.SessionID, p.MessageID, p.EventType, p.Round,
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
func AppendStoppedLog(sessionID string, messageID int64, round int) error {
	d := db.MustGet()
	var exists int
	err := d.QueryRow(`SELECT 1 FROM execution_logs
		WHERE session_id = ? AND message_id = ? AND event_type = 'stopped' LIMIT 1`,
		sessionID, messageID).Scan(&exists)
	if err == nil {
		return nil // 已存在停止标记
	}
	if err != sql.ErrNoRows {
		return err
	}

	_, err = CreateExecutionLog(ExecutionLogParams{
		SessionID:   sessionID,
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
		SELECT el.session_id, el.message_id, COALESCE(MAX(el.round), 0)
		FROM execution_logs el
		WHERE el.event_type NOT IN ('done', 'final_text', 'stopped')
		GROUP BY el.session_id, el.message_id
		HAVING COUNT(*) > 0
		   AND NOT EXISTS (
		       SELECT 1 FROM execution_logs e2
		       WHERE e2.session_id = el.session_id
		         AND e2.message_id = el.message_id
		         AND e2.event_type IN ('done', 'final_text', 'stopped')
		   )
		   AND NOT EXISTS (
		       SELECT 1
		       FROM chat_messages am
		       JOIN message_queue mq ON mq.message_id = am.parent_id
		       JOIN chat_messages um ON um.id = mq.message_id
		       WHERE am.id = el.message_id
		         AND am.role = 'assistant'
		         AND um.state IN ('waiting', 'evaluating', 'running')
		   )`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type incompleteTask struct {
		sessionID string
		messageID int64
		round     int
	}
	var tasks []incompleteTask
	for rows.Next() {
		var t incompleteTask
		if err := rows.Scan(&t.sessionID, &t.messageID, &t.round); err != nil {
			return err
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, t := range tasks {
		_, err := CreateExecutionLog(ExecutionLogParams{
			SessionID:   t.sessionID,
			MessageID:   t.messageID,
			EventType:   "stopped",
			Round:       t.round,
			Content:     "服务重启，任务已中断",
			CompletedAt: now,
		})
		if err != nil {
			fmt.Printf("[TaskReset] 写入 stopped 日志失败 (session=%s, msg=%d): %v\n", t.sessionID, t.messageID, err)
		}
	}

	if len(tasks) > 0 {
		fmt.Printf("[TaskReset] 已标记 %d 个中断任务为已停止\n", len(tasks))
	}
	return nil
}

// GetSessionExecutionLogs 获取会话的所有执行日志
func GetSessionExecutionLogs(sessionID string) ([]ExecutionLog, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, message_id, event_type, round, content, tool_name, tool_args, description,
		status, result, error, total_rounds, started_at, completed_at, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE session_id = ? ORDER BY id ASC`, sessionID)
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
func GetExecutionLogsByMessage(sessionID string, messageID int64) ([]ExecutionLog, error) {
	d := db.MustGet()

	// 恢复执行兼容：同一条用户输入可能因历史原因散落多条未完成的助手消息（M1/M2/M3…）。
	// 前端只绑定最新一条，若只按单条 message_id 查询，会看不到更早碎片里的步骤。
	// 这里在同一父用户消息下、且有多条助手消息时，合并返回全部助手消息的执行日志（按 id 升序），
	// 保证步骤连续展示。parent_id 缺失（旧数据）时退化为只查单条，避免误合并。
	var parentID int64
	_ = d.QueryRow(`SELECT COALESCE(parent_id, 0) FROM chat_messages WHERE id = ? AND session_id = ? AND role = 'assistant'`,
		messageID, sessionID).Scan(&parentID)

	var rows *sql.Rows
	var err error
	if parentID > 0 {
		rows, err = d.Query(`SELECT id, message_id, event_type, round, content, tool_name, tool_args, description,
			status, result, error, total_rounds, started_at, completed_at, created_at,
			result_stored, result_summary, result_keywords, result_files, result_meta
			FROM execution_logs
			WHERE session_id = ? AND message_id IN (
				SELECT id FROM chat_messages WHERE session_id = ? AND role = 'assistant' AND parent_id = ?
			) ORDER BY id ASC`, sessionID, sessionID, parentID)
	} else {
		rows, err = d.Query(`SELECT id, message_id, event_type, round, content, tool_name, tool_args, description,
			status, result, error, total_rounds, started_at, completed_at, created_at,
			result_stored, result_summary, result_keywords, result_files, result_meta
			FROM execution_logs WHERE session_id = ? AND message_id = ? ORDER BY id ASC`, sessionID, messageID)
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
func GetFinalTexts(sessionID string) (map[string]string, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT message_id, content FROM execution_logs
		WHERE session_id = ? AND event_type = 'final_text' AND content IS NOT NULL
		ORDER BY id ASC`, sessionID)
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
	SessionID string `json:"sessionId"`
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

	rows, err := d.Query(`SELECT session_id, message_id, event_type, round, content, tool_name, result, created_at
		FROM execution_logs WHERE `+where+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ExecutionLogHit{}
	for rows.Next() {
		var h ExecutionLogHit
		var content, toolName, result sql.NullString
		if err := rows.Scan(&h.SessionID, &h.MessageID, &h.EventType, &h.Round, &content, &toolName, &result, &h.CreatedAt); err != nil {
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
	SessionID string `json:"sessionId"`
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
var stopRunes = map[rune]bool{
	'的': true, '了': true, '是': true, '在': true, '和': true, '与': true, '或': true,
	'等': true, '把': true, '被': true, '就': true, '都': true, '也': true, '还': true,
	'而': true, '及': true, '其': true, '之': true, '有': true, '我': true, '你': true,
	'他': true, '它': true, '这': true, '那': true, '个': true, '些': true, '么': true,
	'吗': true, '呢': true, '吧': true, '啊': true, '着': true, '过': true, '得': true,
	'地': true, '很': true, '会': true, '能': true, '要': true, '从': true, '到': true,
	'对': true, '为': true, '以': true, '于': true, '并': true, '但': true, '如': true,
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

// SplitKeywords 关键词切分：英文按空格/标点，中文补充 2-gram（导出供其他包复用）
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
		if k == "" || seen[k] {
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

	// 中文 bigram 补充（"读取文件" -> "读取"/"取文"/"文件"），跳过纯虚词组合
	for _, seg := range cjkSegments(q) {
		runes := []rune(seg)
		for i := 0; i+2 <= len(runes); i++ {
			bg := string(runes[i : i+2])
			if isStopFragment(bg) {
				continue
			}
			add(bg)
		}
	}
	return keywords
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
func SearchExecutionLogsBySession(query, sessionID string, limit int, roundTo int, excludeMsgID int64) ([]StepHit, error) {
	if sessionID == "" {
		return []StepHit{}, nil
	}
	if limit <= 0 {
		limit = 8
	}
	d := db.MustGet()

	sqlStr := `SELECT id, session_id, message_id, event_type, round, content, tool_name, tool_args,
		result, error, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE session_id = ?`
	args := []any{sessionID}
	if roundTo > 0 {
		sqlStr += " AND round <= ?"
		args = append(args, roundTo)
	}
	if excludeMsgID > 0 {
		sqlStr += " AND (message_id IS NULL OR message_id != ?)"
		args = append(args, excludeMsgID)
	}
	sqlStr += " ORDER BY id DESC"

	rows, err := d.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	all := []StepHit{}
	for rows.Next() {
		var h StepHit
		var messageID sql.NullInt64
		var sessionIDCol, content, toolName, toolArgs, result, errText sql.NullString
		var resultStored sql.NullInt64
		var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
		if err := rows.Scan(&h.ID, &sessionIDCol, &messageID, &h.EventType, &h.Round, &content, &toolName,
			&toolArgs, &result, &errText, &h.CreatedAt,
			&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta); err != nil {
			return nil, err
		}
		if sessionIDCol.Valid {
			h.SessionID = sessionIDCol.String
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
		// 无有效关键词：返回最近的步骤（已按 id DESC 查询）
		if len(all) > limit {
			all = all[:limit]
		}
		return all, nil
	}

	// 打分
	// 注意：tool_result 步骤的原始结果始终完整落库（Result 非空）；
	// 同时把 ResultSummary / ResultKeywords / ResultFiles 纳入检索文本，摘要与关键词也能命中，提高召回率。
	for i := range all {
		text := strings.ToLower(all[i].Content + " " + all[i].ToolName + " " +
			all[i].ToolArgs + " " + all[i].Result + " " + all[i].Error + " " +
			all[i].ResultSummary + " " + all[i].ResultKeywords + " " + all[i].ResultFiles)
		score := 0
		for _, kw := range keywords {
			if !strings.Contains(text, kw) {
				continue
			}
			score += utf8.RuneCountInString(kw) * 2
			count := strings.Count(text, kw)
			if count > 5 {
				count = 5
			}
			score += count
		}
		all[i].Score = score
	}

	matched := []StepHit{}
	for _, h := range all {
		if h.Score > 0 {
			matched = append(matched, h)
		}
	}

	// 无关键词命中时：未指定 roundTo 则返回最近的步骤（便于 LLM 了解上下文）；
	// 指定了 roundTo 说明是精确检索，无命中就返回空，避免误导
	if len(matched) == 0 {
		if roundTo > 0 {
			return []StepHit{}, nil
		}
		// 无命中时返回最近的步骤（已按 id DESC 查询）
		if len(all) > limit {
			all = all[:limit]
		}
		return all, nil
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
	SessionID string `json:"sessionId"`
	MessageID int64  `json:"messageId"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"createdAt"`
	Score     int    `json:"score"`
}

// searchMsgs 按会话过滤查询 chat_messages，excludeMsgID > 0 时排除指定消息
func searchMsgs(keywords []string, sessionID string, limit int, excludeMsgID int64) []ChatMessageHit {
	if sessionID == "" {
		return nil
	}

	d := db.MustGet()
	sqlStr := "SELECT id, session_id, role, content, created_at FROM chat_messages WHERE session_id = ?"
	args := []any{sessionID}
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

	var all []ChatMessageHit
	for rows.Next() {
		var h ChatMessageHit
		var content sql.NullString
		if err := rows.Scan(&h.MessageID, &h.SessionID, &h.Role, &content, &h.CreatedAt); err != nil {
			continue
		}
		if content.Valid {
			h.Content = content.String
		}
		all = append(all, h)
	}

	// 打分
	for i := range all {
		text := strings.ToLower(all[i].Content)
		score := 0
		for _, kw := range keywords {
			if !strings.Contains(text, kw) {
				continue
			}
			score += utf8.RuneCountInString(kw) * 2
			count := strings.Count(text, kw)
			if count > 5 {
				count = 5
			}
			score += count
		}
		all[i].Score = score
	}

	// 过滤无命中
	matched := []ChatMessageHit{}
	for _, h := range all {
		if h.Score > 0 {
			matched = append(matched, h)
		}
	}
	if len(matched) == 0 {
		// 无匹配时返回最近的 3 条用户消息作为上下文
		recent := []ChatMessageHit{}
		for _, h := range all {
			if h.Role == "user" {
				recent = append(recent, h)
				if len(recent) >= 3 {
					break
				}
			}
		}
		return recent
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
func GetCurrentMessageID(sessionID string) int64 {
	if sessionID == "" {
		return 0
	}
	d := db.MustGet()
	var id int64
	err := d.QueryRow("SELECT id FROM chat_messages WHERE session_id = ? AND role = 'assistant' ORDER BY id DESC LIMIT 1", sessionID).Scan(&id)
	if err != nil {
		return 0
	}
	return id
}

// SearchChatUnified 统一搜索 chat_messages + execution_logs（供 searchMemory scope=chat 使用）。
// includeCurrent=false 时排除当前用户输入对应的消息和步骤，只返回历史内容。
func SearchChatUnified(query, sessionID string, limit int, includeCurrent bool) ([]ChatMessageHit, []StepHit, error) {
	keywords := SplitKeywords(query)
	if len(keywords) == 0 {
		return nil, nil, nil
	}
	var excludeMsgID int64
	if !includeCurrent {
		excludeMsgID = GetCurrentMessageID(sessionID)
	}
	msgs := searchMsgs(keywords, sessionID, limit, excludeMsgID)
	steps, _ := SearchExecutionLogsBySession(query, sessionID, limit, 0, excludeMsgID)
	return msgs, steps, nil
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

// SearchAcrossSessions 跨会话检索「其他用户输入」的历史（供 searchMemory cross_session=true / scope=history 使用）。
// 与 SearchChatUnified 的区别：
//   - 检索的是除 excludeSessionID 之外的所有会话，用于复用历史经验；
//   - 消息侧只取 role='user'（用户输入），不返回其他会话的助手回复，减少噪声；
//   - 步骤侧取 execution_logs 中其他会话的记录（think/action/observation/tool_result 等）。
// excludeSessionID 为空时，不排除任何会话。
func SearchAcrossSessions(query, excludeSessionID string, limit int) ([]ChatMessageHit, []StepHit, error) {
	keywords := SplitKeywords(query)
	if len(keywords) == 0 {
		return nil, nil, nil
	}
	msgs := searchUserMsgsAcrossSessions(keywords, excludeSessionID, limit)
	steps := searchStepsAcrossSessions(keywords, excludeSessionID, limit)
	return msgs, steps, nil
}

// searchUserMsgsAcrossSessions 跨会话检索 role='user' 的消息，按关键词打分排序。
func searchUserMsgsAcrossSessions(keywords []string, excludeSessionID string, limit int) []ChatMessageHit {
	if len(keywords) == 0 {
		return nil
	}
	d := db.MustGet()

	sqlStr := "SELECT id, session_id, role, content, created_at FROM chat_messages WHERE role = 'user' AND content != ''"
	args := []any{}
	if excludeSessionID != "" {
		sqlStr += " AND session_id != ?"
		args = append(args, excludeSessionID)
	}
	sqlStr += " AND ("
	for i, kw := range keywords {
		if i > 0 {
			sqlStr += " OR "
		}
		sqlStr += "content LIKE ?"
		args = append(args, "%"+kw+"%")
	}
	sqlStr += ") ORDER BY id DESC LIMIT ?"
	args = append(args, limitFactor(limit))

	rows, err := d.Query(sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	all := []ChatMessageHit{}
	for rows.Next() {
		var h ChatMessageHit
		var content sql.NullString
		if err := rows.Scan(&h.MessageID, &h.SessionID, &h.Role, &content, &h.CreatedAt); err != nil {
			continue
		}
		if content.Valid {
			h.Content = content.String
		}
		all = append(all, h)
	}

	for i := range all {
		all[i].Score = scoreText(all[i].Content, keywords)
	}
	matched := []ChatMessageHit{}
	for _, h := range all {
		if h.Score > 0 {
			matched = append(matched, h)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Score != matched[j].Score {
			return matched[i].Score > matched[j].Score
		}
		return matched[i].MessageID > matched[j].MessageID
	})
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched
}

// searchStepsAcrossSessions 跨会话检索 execution_logs（其他会话的执行步骤历史）。
func searchStepsAcrossSessions(keywords []string, excludeSessionID string, limit int) []StepHit {
	if len(keywords) == 0 {
		return nil
	}
	d := db.MustGet()

	sqlStr := `SELECT id, session_id, message_id, event_type, round, content, tool_name, tool_args,
		result, error, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE 1 = 1`
	args := []any{}
	if excludeSessionID != "" {
		sqlStr += " AND (session_id IS NULL OR session_id != ?)"
		args = append(args, excludeSessionID)
	}
	sqlStr += " AND ("
	for i, kw := range keywords {
		if i > 0 {
			sqlStr += " OR "
		}
		sqlStr += "(content LIKE ? OR tool_name LIKE ? OR result LIKE ? OR tool_args LIKE ?)"
		like := "%" + kw + "%"
		args = append(args, like, like, like, like)
	}
	sqlStr += ") ORDER BY id DESC LIMIT ?"
	args = append(args, limitFactor(limit))

	rows, err := d.Query(sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	all := []StepHit{}
	for rows.Next() {
		var h StepHit
		var messageID sql.NullInt64
		var sessionIDCol, content, toolName, toolArgs, result, errText sql.NullString
		var resultStored sql.NullInt64
		var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
		if err := rows.Scan(&h.ID, &sessionIDCol, &messageID, &h.EventType, &h.Round, &content, &toolName,
			&toolArgs, &result, &errText, &h.CreatedAt,
			&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta); err != nil {
			continue
		}
		if sessionIDCol.Valid {
			h.SessionID = sessionIDCol.String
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

	for i := range all {
		text := all[i].Content + " " + all[i].ToolName + " " + all[i].ToolArgs + " " + all[i].Result + " " + all[i].ResultSummary
		all[i].Score = scoreText(text, keywords)
	}
	matched := []StepHit{}
	for _, h := range all {
		if h.Score > 0 {
			matched = append(matched, h)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Score != matched[j].Score {
			return matched[i].Score > matched[j].Score
		}
		return matched[i].ID > matched[j].ID
	})
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched
}

// limitFactor SQL 预取条数（多取一些供关键词打分后截断）。
func limitFactor(limit int) int {
	if limit <= 0 {
		return 50
	}
	return limit * 4
}

// scoreText 按关键词命中情况给文本打分（与 searchMsgs 的规则保持一致）。
func scoreText(text string, keywords []string) int {
	lower := strings.ToLower(text)
	score := 0
	for _, kw := range keywords {
		if !strings.Contains(lower, kw) {
			continue
		}
		score += utf8.RuneCountInString(kw) * 2
		count := strings.Count(lower, kw)
		if count > 5 {
			count = 5
		}
		score += count
	}
	return score
}