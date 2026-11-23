package dao

import (
	"database/sql"
	"strings"
)

// ==================== MCP 工具调用统计 ====================

// RecordToolCallParams 记录工具调用的参数
type RecordToolCallParams struct {
	ToolName     string
	Success      bool
	DurationMs   int64
	ErrorMessage string
	SessionID    string
	MessageID    *int64
}

// RecordToolCall 记录一次工具调用
func RecordToolCall(p RecordToolCallParams) (int64, error) {
	d := dbGet()
	success := 0
	if p.Success {
		success = 1
	}
	nullIfEmpty := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	errMsg := p.ErrorMessage
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	res, err := d.Exec(`INSERT INTO tool_call_stats (tool_name, success, duration_ms, error_message, session_id, message_id)
		VALUES (?, ?, ?, ?, ?, ?)`,
		p.ToolName, success, p.DurationMs, nullIfEmpty(errMsg), nullIfEmpty(p.SessionID), p.MessageID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ToolStatSummary 工具统计摘要
type ToolStatSummary struct {
	ToolName     string  `json:"toolName"`
	TotalCalls   int     `json:"totalCalls"`
	SuccessCount int     `json:"successCount"`
	FailCount    int     `json:"failCount"`
	SuccessRate  float64 `json:"successRate"`
	AvgDuration  float64 `json:"avgDurationMs"`
	LastCalledAt string  `json:"lastCalledAt"`
}

// GetToolStatsSummary 按工具聚合统计
func GetToolStatsSummary(startTime, endTime string) ([]ToolStatSummary, error) {
	d := dbGet()
	conds := []string{}
	args := []any{}
	if startTime != "" {
		conds = append(conds, "created_at >= ?")
		args = append(args, startTime)
	}
	if endTime != "" {
		conds = append(conds, "created_at < ?")
		args = append(args, endTime)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	rows, err := d.Query(`SELECT tool_name,
		COUNT(*),
		SUM(CASE WHEN success = 1 THEN 1 ELSE 0 END),
		SUM(CASE WHEN success = 0 THEN 1 ELSE 0 END),
		ROUND(1.0 * SUM(CASE WHEN success = 1 THEN 1 ELSE 0 END) / COUNT(*), 4),
		ROUND(AVG(duration_ms), 1),
		MAX(created_at)
		FROM tool_call_stats `+where+` GROUP BY tool_name ORDER BY COUNT(*) DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ToolStatSummary{}
	for rows.Next() {
		var s ToolStatSummary
		var rate, avg sql.NullFloat64
		var last sql.NullString
		if err := rows.Scan(&s.ToolName, &s.TotalCalls, &s.SuccessCount, &s.FailCount, &rate, &avg, &last); err != nil {
			return nil, err
		}
		if rate.Valid {
			s.SuccessRate = rate.Float64
		}
		if avg.Valid {
			s.AvgDuration = avg.Float64
		}
		if last.Valid {
			s.LastCalledAt = last.String
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ToolCallRecord 工具调用明细
type ToolCallRecord struct {
	ID           int64  `json:"id"`
	ToolName     string `json:"toolName"`
	Success      bool   `json:"success"`
	DurationMs   any    `json:"durationMs"`
	ErrorMessage any    `json:"errorMessage"`
	SessionID    any    `json:"sessionId"`
	MessageID    any    `json:"messageId"`
	CreatedAt    string `json:"createdAt"`
}

// GetRecentToolCalls 查询最近的工具调用记录
func GetRecentToolCalls(toolName string, success *bool, limit int) ([]ToolCallRecord, error) {
	d := dbGet()
	conds := []string{}
	args := []any{}
	if toolName != "" {
		conds = append(conds, "tool_name = ?")
		args = append(args, toolName)
	}
	if success != nil {
		conds = append(conds, "success = ?")
		if *success {
			args = append(args, 1)
		} else {
			args = append(args, 0)
		}
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	if limit <= 0 {
		limit = 100
	}
	args = append(args, limit)

	rows, err := d.Query(`SELECT id, tool_name, success, duration_ms, error_message, session_id, message_id, created_at
		FROM tool_call_stats `+where+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ToolCallRecord{}
	for rows.Next() {
		var r ToolCallRecord
		var successInt int
		var duration sql.NullInt64
		var errMsg, sessionID sql.NullString
		var messageID sql.NullInt64
		if err := rows.Scan(&r.ID, &r.ToolName, &successInt, &duration, &errMsg, &sessionID, &messageID, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Success = successInt == 1
		if duration.Valid {
			r.DurationMs = duration.Int64
		}
		r.ErrorMessage = nullStr(errMsg)
		r.SessionID = nullStr(sessionID)
		if messageID.Valid {
			r.MessageID = messageID.Int64
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ToolFailure 工具失败记录
type ToolFailure struct {
	ID           int64  `json:"id"`
	ErrorMessage any    `json:"errorMessage"`
	DurationMs   any    `json:"durationMs"`
	SessionID    any    `json:"sessionId"`
	CreatedAt    string `json:"createdAt"`
}

// GetToolFailures 查询某工具的失败记录
func GetToolFailures(toolName string, limit int) ([]ToolFailure, error) {
	d := dbGet()
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.Query(`SELECT id, error_message, duration_ms, session_id, created_at
		FROM tool_call_stats WHERE tool_name = ? AND success = 0 ORDER BY id DESC LIMIT ?`, toolName, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ToolFailure{}
	for rows.Next() {
		var f ToolFailure
		var errMsg, sessionID sql.NullString
		var duration sql.NullInt64
		if err := rows.Scan(&f.ID, &errMsg, &duration, &sessionID, &f.CreatedAt); err != nil {
			return nil, err
		}
		f.ErrorMessage = nullStr(errMsg)
		f.SessionID = nullStr(sessionID)
		if duration.Valid {
			f.DurationMs = duration.Int64
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SessionToolStats 会话维度的工具统计
type SessionToolStats struct {
	SessionID    string            `json:"sessionId"`
	MessageID    *int64            `json:"messageId,omitempty"`
	TotalCalls   int               `json:"totalCalls"`
	SuccessCount int               `json:"successCount"`
	FailCount    int               `json:"failCount"`
	SuccessRate  float64           `json:"successRate"`
	AvgDuration  float64           `json:"avgDurationMs"`
	Tools        []ToolStatSummary `json:"tools"`
	RecentCalls  []ToolCallRecord  `json:"recentCalls"`
}

// GetToolStatsBySession 查询指定会话的工具调用统计
func GetToolStatsBySession(sessionID string, messageID *int64) (*SessionToolStats, error) {
	d := dbGet()
	conds := []string{"session_id = ?"}
	args := []any{sessionID}
	if messageID != nil {
		conds = append(conds, "message_id = ?")
		args = append(args, *messageID)
	}
	where := "WHERE " + strings.Join(conds, " AND ")

	rows, err := d.Query(`SELECT tool_name, COUNT(*),
		SUM(CASE WHEN success = 1 THEN 1 ELSE 0 END),
		SUM(CASE WHEN success = 0 THEN 1 ELSE 0 END),
		ROUND(1.0 * SUM(CASE WHEN success = 1 THEN 1 ELSE 0 END) / COUNT(*), 4),
		ROUND(AVG(duration_ms), 1)
		FROM tool_call_stats `+where+` GROUP BY tool_name ORDER BY COUNT(*) DESC`, args...)
	if err != nil {
		return nil, err
	}
	tools := []ToolStatSummary{}
	for rows.Next() {
		var s ToolStatSummary
		var rate, avg sql.NullFloat64
		if err := rows.Scan(&s.ToolName, &s.TotalCalls, &s.SuccessCount, &s.FailCount, &rate, &avg); err != nil {
			rows.Close()
			return nil, err
		}
		if rate.Valid {
			s.SuccessRate = rate.Float64
		}
		if avg.Valid {
			s.AvgDuration = avg.Float64
		}
		tools = append(tools, s)
	}
	rows.Close()

	total, success, fail := 0, 0, 0
	weighted := 0.0
	for _, t := range tools {
		total += t.TotalCalls
		success += t.SuccessCount
		fail += t.FailCount
		weighted += t.AvgDuration * float64(t.TotalCalls)
	}
	avgDuration := 0.0
	if total > 0 {
		avgDuration = float64(int(weighted/float64(total)*10+0.5)) / 10
	}
	rate := 0.0
	if total > 0 {
		rate = float64(int(float64(success)/float64(total)*10000+0.5)) / 100
	}

	// 最近调用记录
	recentArgs := append([]any{}, args...)
	recentArgs = append(recentArgs, 50)
	recentRows, err := d.Query(`SELECT id, tool_name, success, duration_ms, error_message, session_id, message_id, created_at
		FROM tool_call_stats `+where+` ORDER BY id DESC LIMIT ?`, recentArgs...)
	if err != nil {
		return nil, err
	}
	recent := []ToolCallRecord{}
	for recentRows.Next() {
		var r ToolCallRecord
		var successInt int
		var duration sql.NullInt64
		var errMsg, sid sql.NullString
		var mid sql.NullInt64
		if err := recentRows.Scan(&r.ID, &r.ToolName, &successInt, &duration, &errMsg, &sid, &mid, &r.CreatedAt); err != nil {
			recentRows.Close()
			return nil, err
		}
		r.Success = successInt == 1
		if duration.Valid {
			r.DurationMs = duration.Int64
		}
		r.ErrorMessage = nullStr(errMsg)
		r.SessionID = nullStr(sid)
		if mid.Valid {
			r.MessageID = mid.Int64
		}
		recent = append(recent, r)
	}
	recentRows.Close()

	return &SessionToolStats{
		SessionID:    sessionID,
		MessageID:    messageID,
		TotalCalls:   total,
		SuccessCount: success,
		FailCount:    fail,
		SuccessRate:  rate,
		AvgDuration:  avgDuration,
		Tools:        tools,
		RecentCalls:  recent,
	}, nil
}

// ClearToolCallStats 清空工具统计数据，返回删除条数
func ClearToolCallStats() (int64, error) {
	d := dbGet()
	res, err := d.Exec(`DELETE FROM tool_call_stats`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
