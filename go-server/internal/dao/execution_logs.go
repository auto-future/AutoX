package dao

import (
	"database/sql"
	"strings"

	"github.com/AutoX/go-server/internal/db"
)

// ==================== 自主智能体运行日志（全局查看） ====================
//
// 与 session.go 中的 GetExecutionLogsByMessage 不同，本文件提供「跨会话」的
// 全局日志查询能力，供「运行日志」页面集中排查问题使用。

// ExecutionLogRow 全局日志列表行（附带会话/消息上下文）
type ExecutionLogRow struct {
	ID          int64  `json:"id"`
	SessionID   string `json:"sessionId"`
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

	// ===== tool_result 专用（历史回放时前端据此渲染结构化卡片）=====
	ResultStored   any `json:"resultStored"`   // 原始结果是否已存储（false 时无法检索，需重新读取）
	ResultSummary  any `json:"resultSummary"`  // 结果摘要
	ResultKeywords any `json:"resultKeywords"` // 关键词（JSON 数组字符串）
	ResultFiles    any `json:"resultFiles"`    // 涉及文件（JSON 数组字符串）
	ResultMeta     any `json:"resultMeta"`     // 其它元信息（JSON 对象字符串）
}

// ExecutionLogQuery 全局日志查询条件
type ExecutionLogQuery struct {
	SessionID string // 会话 ID（精确匹配）
	MessageID int64  // 消息 ID（精确匹配，0 表示不限）
	EventType string // 事件类型（精确匹配）
	ToolName  string // 工具名（模糊匹配）
	Keyword   string // 关键词（content/result/error/tool_args 模糊匹配）
	Status    string // 状态（精确匹配）
	OnlyError bool   // 只看有错误的日志
	StartTime string // 起始时间（ISO）
	EndTime   string // 结束时间（ISO）
	Order     string // 排序：desc（默认）/ asc
	Page      int    // 页码，从 1 开始
	PageSize  int    // 每页条数
}

// buildExecutionLogWhere 构建 WHERE 子句与参数
func buildExecutionLogWhere(q ExecutionLogQuery) (string, []any) {
	conds := []string{"1=1"}
	args := []any{}

	if s := strings.TrimSpace(q.SessionID); s != "" {
		conds = append(conds, "session_id = ?")
		args = append(args, s)
	}
	if q.MessageID > 0 {
		conds = append(conds, "message_id = ?")
		args = append(args, q.MessageID)
	}
	if s := strings.TrimSpace(q.EventType); s != "" {
		conds = append(conds, "event_type = ?")
		args = append(args, s)
	}
	if s := strings.TrimSpace(q.ToolName); s != "" {
		conds = append(conds, "tool_name LIKE ?")
		args = append(args, "%"+s+"%")
	}
	if s := strings.TrimSpace(q.Status); s != "" {
		conds = append(conds, "status = ?")
		args = append(args, s)
	}
	if s := strings.TrimSpace(q.Keyword); s != "" {
		conds = append(conds, "(content LIKE ? OR result LIKE ? OR error LIKE ? OR tool_args LIKE ? OR description LIKE ?)")
		like := "%" + s + "%"
		args = append(args, like, like, like, like, like)
	}
	if q.OnlyError {
		conds = append(conds, "error IS NOT NULL AND error != ''")
	}
	if s := strings.TrimSpace(q.StartTime); s != "" {
		conds = append(conds, "created_at >= ?")
		args = append(args, s)
	}
	if s := strings.TrimSpace(q.EndTime); s != "" {
		conds = append(conds, "created_at <= ?")
		args = append(args, s)
	}
	return strings.Join(conds, " AND "), args
}

// ListExecutionLogs 分页查询全局执行日志，返回当前页数据与总数
func ListExecutionLogs(q ExecutionLogQuery) ([]ExecutionLogRow, int, error) {
	d, err := db.Get()
	if err != nil {
		return nil, 0, err
	}

	where, args := buildExecutionLogWhere(q)

	// 总数
	var total int
	if err := d.QueryRow("SELECT COUNT(*) FROM execution_logs WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	page := q.Page
	if page < 1 {
		page = 1
	}
	pageSize := q.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 500 {
		pageSize = 500
	}
	offset := (page - 1) * pageSize

	order := "DESC"
	if strings.EqualFold(strings.TrimSpace(q.Order), "asc") {
		order = "ASC"
	}

	sqlStr := `SELECT id, session_id, message_id, event_type, round, content, tool_name, tool_args,
		description, status, result, error, total_rounds, started_at, completed_at, created_at
		FROM execution_logs WHERE ` + where + ` ORDER BY id ` + order + ` LIMIT ? OFFSET ?`
	queryArgs := append(append([]any{}, args...), pageSize, offset)

	rows, err := d.Query(sqlStr, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []ExecutionLogRow{}
	for rows.Next() {
		var r ExecutionLogRow
		var content, toolName, toolArgs, description, status, result, errText, startedAt, completedAt sql.NullString
		var totalRounds sql.NullInt64
		if err := rows.Scan(&r.ID, &r.SessionID, &r.MessageID, &r.EventType, &r.Round,
			&content, &toolName, &toolArgs, &description, &status, &result, &errText,
			&totalRounds, &startedAt, &completedAt, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		r.Content = nullStr(content)
		r.ToolName = nullStr(toolName)
		r.ToolArgs = nullStr(toolArgs)
		r.Description = nullStr(description)
		r.Status = nullStr(status)
		r.Result = nullStr(result)
		r.Error = nullStr(errText)
		if totalRounds.Valid {
			r.TotalRounds = totalRounds.Int64
		}
		r.StartedAt = nullStr(startedAt)
		r.CompletedAt = nullStr(completedAt)
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// ExecutionLogStats 日志统计
type ExecutionLogStats struct {
	Total      int            `json:"total"`
	ErrorCount int            `json:"errorCount"`
	ByEvent    map[string]int `json:"byEvent"`
	ByTool     map[string]int `json:"byTool"`
}

// GetExecutionLogStats 统计全局日志（受相同筛选条件约束）
func GetExecutionLogStats(q ExecutionLogQuery) (*ExecutionLogStats, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	where, args := buildExecutionLogWhere(q)

	stats := &ExecutionLogStats{ByEvent: map[string]int{}, ByTool: map[string]int{}}

	// 总数与错误数
	var errCount sql.NullInt64
	if err := d.QueryRow("SELECT COUNT(*), SUM(CASE WHEN error IS NOT NULL AND error != '' THEN 1 ELSE 0 END) FROM execution_logs WHERE "+where, args...).
		Scan(&stats.Total, &errCount); err != nil {
		return nil, err
	}
	if errCount.Valid {
		stats.ErrorCount = int(errCount.Int64)
	}

	// 按事件类型分组
	evRows, err := d.Query("SELECT event_type, COUNT(*) FROM execution_logs WHERE "+where+" GROUP BY event_type", args...)
	if err != nil {
		return nil, err
	}
	for evRows.Next() {
		var et string
		var c int
		if err := evRows.Scan(&et, &c); err != nil {
			evRows.Close()
			return nil, err
		}
		stats.ByEvent[et] = c
	}
	evRows.Close()

	// 按工具名分组（仅统计有工具名的日志）
	toolWhere := where + " AND tool_name IS NOT NULL AND tool_name != ''"
	tRows, err := d.Query("SELECT tool_name, COUNT(*) FROM execution_logs WHERE "+toolWhere+" GROUP BY tool_name ORDER BY COUNT(*) DESC LIMIT 20", args...)
	if err != nil {
		return nil, err
	}
	for tRows.Next() {
		var tn string
		var c int
		if err := tRows.Scan(&tn, &c); err != nil {
			tRows.Close()
			return nil, err
		}
		stats.ByTool[tn] = c
	}
	tRows.Close()

	return stats, nil
}

// ListExecutionLogSessions 列出有日志的会话（供筛选下拉）
type ExecutionLogSession struct {
	SessionID string `json:"sessionId"`
	Count     int    `json:"count"`
	LastAt    string `json:"lastAt"`
}

func ListExecutionLogSessions(limit int) ([]ExecutionLogSession, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.Query(`SELECT session_id, COUNT(*) AS c, MAX(created_at) AS last_at
		FROM execution_logs GROUP BY session_id ORDER BY last_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ExecutionLogSession{}
	for rows.Next() {
		var s ExecutionLogSession
		var lastAt sql.NullString
		if err := rows.Scan(&s.SessionID, &s.Count, &lastAt); err != nil {
			return nil, err
		}
		if lastAt.Valid {
			s.LastAt = lastAt.String
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListExecutionLogEventTypes 列出所有事件类型（供筛选下拉）
func ListExecutionLogEventTypes() ([]string, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	rows, err := d.Query(`SELECT DISTINCT event_type FROM execution_logs WHERE event_type != '' ORDER BY event_type`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var et string
		if err := rows.Scan(&et); err != nil {
			return nil, err
		}
		out = append(out, et)
	}
	return out, rows.Err()
}

// ListExecutionLogToolNames 列出所有工具名（供筛选下拉）
func ListExecutionLogToolNames() ([]string, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	rows, err := d.Query(`SELECT DISTINCT tool_name FROM execution_logs
		WHERE tool_name IS NOT NULL AND tool_name != '' ORDER BY tool_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var tn string
		if err := rows.Scan(&tn); err != nil {
			return nil, err
		}
		out = append(out, tn)
	}
	return out, rows.Err()
}

// ExecutionLogOptions 筛选下拉选项集合
type ExecutionLogOptions struct {
	Sessions   []ExecutionLogSession `json:"sessions"`
	EventTypes []string              `json:"eventTypes"`
	ToolNames  []string              `json:"toolNames"`
}

// GetExecutionLogOptions 聚合返回筛选下拉选项（会话 / 事件类型 / 工具名）
func GetExecutionLogOptions() (*ExecutionLogOptions, error) {
	sessions, err := ListExecutionLogSessions(100)
	if err != nil {
		return nil, err
	}
	eventTypes, err := ListExecutionLogEventTypes()
	if err != nil {
		return nil, err
	}
	toolNames, err := ListExecutionLogToolNames()
	if err != nil {
		return nil, err
	}
	return &ExecutionLogOptions{
		Sessions:   sessions,
		EventTypes: eventTypes,
		ToolNames:  toolNames,
	}, nil
}

// GetExecutionLogByID 按 ID 获取单条日志（详情查看）
func GetExecutionLogByID(id int64) (*ExecutionLogRow, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	row := d.QueryRow(`SELECT id, session_id, message_id, event_type, round, content, tool_name, tool_args,
		description, status, result, error, total_rounds, started_at, completed_at, created_at,
		result_stored, result_summary, result_keywords, result_files, result_meta
		FROM execution_logs WHERE id = ?`, id)

	var r ExecutionLogRow
	var content, toolName, toolArgs, description, status, result, errText, startedAt, completedAt sql.NullString
	var totalRounds, resultStored sql.NullInt64
	var resultSummary, resultKeywords, resultFiles, resultMeta sql.NullString
	err = row.Scan(&r.ID, &r.SessionID, &r.MessageID, &r.EventType, &r.Round,
		&content, &toolName, &toolArgs, &description, &status, &result, &errText,
		&totalRounds, &startedAt, &completedAt, &r.CreatedAt,
		&resultStored, &resultSummary, &resultKeywords, &resultFiles, &resultMeta)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Content = nullStr(content)
	r.ToolName = nullStr(toolName)
	r.ToolArgs = nullStr(toolArgs)
	r.Description = nullStr(description)
	r.Status = nullStr(status)
	r.Result = nullStr(result)
	r.Error = nullStr(errText)
	if totalRounds.Valid {
		r.TotalRounds = totalRounds.Int64
	}
	r.StartedAt = nullStr(startedAt)
	r.CompletedAt = nullStr(completedAt)

	// tool_result 专用列：历史日志（新增列之前写入）为 NULL，此时保持 nil，
	// 前端据 resultStored == nil 判定「非 tool_result 步骤」，不渲染结构化卡片。
	if resultStored.Valid {
		r.ResultStored = resultStored.Int64 != 0
	}
	r.ResultSummary = nullStr(resultSummary)
	r.ResultKeywords = nullStr(resultKeywords)
	r.ResultFiles = nullStr(resultFiles)
	r.ResultMeta = nullStr(resultMeta)
	return &r, nil
}