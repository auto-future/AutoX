package dao

import (
	"database/sql"
	"path/filepath"
	"strings"
)

// ==================== 变更日志管理 ====================

var codeExts = map[string]bool{
	"ts": true, "js": true, "vue": true, "jsx": true, "tsx": true, "py": true,
	"go": true, "java": true, "rs": true, "rb": true, "php": true, "c": true,
	"cpp": true, "h": true, "hpp": true, "sh": true, "bash": true, "kt": true,
}
var configExts = map[string]bool{
	"json": true, "yml": true, "yaml": true, "toml": true, "ini": true,
	"conf": true, "cfg": true, "properties": true,
}
var docExts = map[string]bool{
	"md": true, "txt": true, "doc": true, "pdf": true, "html": true,
	"css": true, "scss": true, "sql": true,
}
var imageExts = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "svg": true,
	"webp": true, "bmp": true,
}

// DetectFileType 根据文件名推断文件类型
func DetectFileType(fileName string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(fileName), "."))
	switch {
	case codeExts[ext]:
		return "code"
	case configExts[ext]:
		return "config"
	case docExts[ext]:
		return "doc"
	case imageExts[ext]:
		return "image"
	}
	return "other"
}

// ChangeLogParams 创建变更记录的参数
type ChangeLogParams struct {
	FilePath       string
	FileName       string
	RelativePath   string
	ChangeType     string
	Description    string
	SessionID      string
	MessageID      *int64
	ExecutionLogID *int64
	Operator       string
	OperatorName   string
}

// CreateChangeLog 创建变更记录，返回自增 ID
func CreateChangeLog(p ChangeLogParams) (int64, error) {
	d := dbGet()
	fileType := DetectFileType(p.FileName)
	op := p.Operator
	if op == "" {
		op = "ai"
	}
	nullIfEmpty := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	res, err := d.Exec(`INSERT INTO change_logs
		(file_path, file_name, file_type, relative_path,
		 change_type, description, session_id, message_id, execution_log_id, operator, operator_name)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.FilePath, p.FileName, fileType, p.RelativePath,
		p.ChangeType, p.Description,
		nullIfEmpty(p.SessionID), p.MessageID, p.ExecutionLogID,
		op, nullIfEmpty(p.OperatorName))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SaveChangeLogContent 保存变更的代码内容（分离存储，超长截断）
func SaveChangeLogContent(changeLogID int64, oldCode, newCode *string) error {
	d := dbGet()
	truncate := func(code *string) any {
		if code == nil || *code == "" {
			return nil
		}
		const maxLen = 10000
		if len(*code) <= maxLen {
			return *code
		}
		return (*code)[:maxLen] + "\n\n... [已截断]"
	}
	_, err := d.Exec(`INSERT INTO change_log_contents (change_log_id, old_code, new_code) VALUES (?, ?, ?)`,
		changeLogID, truncate(oldCode), truncate(newCode))
	return err
}

// ChangeLogItem 变更列表项（不含代码内容）
type ChangeLogItem struct {
	ID           int64  `json:"id"`
	FileName     string `json:"fileName"`
	FileType     string `json:"fileType"`
	RelativePath string `json:"relativePath"`
	ChangeType   string `json:"changeType"`
	Description  string `json:"description"`
	SessionID    any    `json:"sessionId"`
	MessageID    any    `json:"messageId"`
	Operator     string `json:"operator"`
	OperatorName any    `json:"operatorName"`
	CreatedAt    string `json:"createdAt"`
}

// ChangeLogQuery 变更列表查询条件
type ChangeLogQuery struct {
	FileType   string
	ChangeType string
	SessionID  string
	StartTime  string
	EndTime    string
	Limit      int
	Offset     int
}

// ListChangeLogs 获取变更列表
func ListChangeLogs(q ChangeLogQuery) ([]ChangeLogItem, error) {
	d := dbGet()
	conds := []string{}
	args := []any{}
	if q.FileType != "" {
		conds = append(conds, "file_type = ?")
		args = append(args, q.FileType)
	}
	if q.ChangeType != "" {
		conds = append(conds, "change_type = ?")
		args = append(args, q.ChangeType)
	}
	if q.SessionID != "" {
		conds = append(conds, "session_id = ?")
		args = append(args, q.SessionID)
	}
	if q.StartTime != "" {
		conds = append(conds, "created_at >= ?")
		args = append(args, q.StartTime)
	}
	if q.EndTime != "" {
		conds = append(conds, "created_at < ?")
		args = append(args, q.EndTime)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	args = append(args, limit, q.Offset)

	rows, err := d.Query(`SELECT id, file_name, file_type, relative_path,
		change_type, description, session_id, message_id, operator, operator_name, created_at
		FROM change_logs `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ChangeLogItem{}
	for rows.Next() {
		var it ChangeLogItem
		var sessionID, operatorName sql.NullString
		var messageID sql.NullInt64
		if err := rows.Scan(&it.ID, &it.FileName, &it.FileType, &it.RelativePath,
			&it.ChangeType, &it.Description,
			&sessionID, &messageID, &it.Operator, &operatorName, &it.CreatedAt); err != nil {
			return nil, err
		}
		it.SessionID = nullStr(sessionID)
		it.OperatorName = nullStr(operatorName)
		if messageID.Valid {
			it.MessageID = messageID.Int64
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ChangeLogDetail 变更详情（含代码内容）
type ChangeLogDetail struct {
	ID             int64  `json:"id"`
	FilePath       string `json:"filePath"`
	FileName       string `json:"fileName"`
	FileType       string `json:"fileType"`
	RelativePath   string `json:"relativePath"`
	ChangeType     string `json:"changeType"`
	Description    string `json:"description"`
	SessionID      any    `json:"sessionId"`
	MessageID      any    `json:"messageId"`
	ExecutionLogID any    `json:"executionLogId"`
	CreatedAt      string `json:"createdAt"`
	OldCode        any    `json:"oldCode"`
	NewCode        any    `json:"newCode"`
}

// GetChangeLogDetail 获取变更详情
func GetChangeLogDetail(id int64) (*ChangeLogDetail, error) {
	d := dbGet()
	var it ChangeLogDetail
	var sessionID, oldCode, newCode sql.NullString
	var messageID, executionLogID sql.NullInt64
	err := d.QueryRow(`SELECT cl.id, cl.file_path, cl.file_name, cl.file_type, cl.relative_path,
		cl.change_type, cl.description,
		cl.session_id, cl.message_id, cl.execution_log_id, cl.created_at,
		clc.old_code, clc.new_code
		FROM change_logs cl
		LEFT JOIN change_log_contents clc ON cl.id = clc.change_log_id
		WHERE cl.id = ?`, id).Scan(&it.ID, &it.FilePath, &it.FileName, &it.FileType, &it.RelativePath,
		&it.ChangeType, &it.Description,
		&sessionID, &messageID, &executionLogID, &it.CreatedAt, &oldCode, &newCode)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	it.SessionID = nullStr(sessionID)
	it.OldCode = nullStr(oldCode)
	it.NewCode = nullStr(newCode)
	if messageID.Valid {
		it.MessageID = messageID.Int64
	}
	if executionLogID.Valid {
		it.ExecutionLogID = executionLogID.Int64
	}
	return &it, nil
}

// ChangeLogSearchHit 变更搜索结果
type ChangeLogSearchHit struct {
	ID           int64  `json:"id"`
	FileName     string `json:"fileName"`
	FileType     string `json:"fileType"`
	RelativePath string `json:"relativePath"`
	ChangeType   string `json:"changeType"`
	Description  string `json:"description"`
	CreatedAt    string `json:"createdAt"`
}

// SearchChangeLogs 搜索变更记录（关键词 AND 匹配）
func SearchChangeLogs(keywords []string, limit int) ([]ChangeLogSearchHit, error) {
	if len(keywords) == 0 {
		return []ChangeLogSearchHit{}, nil
	}
	d := dbGet()
	conds := []string{}
	args := []any{}
	for _, kw := range keywords {
		conds = append(conds, `(description LIKE ? OR file_name LIKE ? OR relative_path LIKE ?)`)
		like := "%" + kw + "%"
		args = append(args, like, like, like)
	}
	where := strings.Join(conds, " AND ")
	if limit <= 0 {
		limit = 10
	}
	args = append(args, limit)

	rows, err := d.Query(`SELECT id, file_name, file_type, relative_path,
		change_type, description, created_at
		FROM change_logs WHERE `+where+` ORDER BY created_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ChangeLogSearchHit{}
	for rows.Next() {
		var it ChangeLogSearchHit
		if err := rows.Scan(&it.ID, &it.FileName, &it.FileType, &it.RelativePath,
			&it.ChangeType, &it.Description, &it.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// DeleteChangeLog 删除变更记录
func DeleteChangeLog(id int64) error {
	d := dbGet()
	_, err := d.Exec(`DELETE FROM change_logs WHERE id = ?`, id)
	return err
}

// ClearAllChangeLogs 清空所有变更记录
func ClearAllChangeLogs() error {
	d := dbGet()
	_, err := d.Exec(`DELETE FROM change_logs`)
	return err
}

// ChangeTypeCount 变更类型统计
type ChangeTypeCount struct {
	ChangeType string `json:"changeType"`
	Count      int    `json:"count"`
}

// CountChangeLogs 按变更类型统计
func CountChangeLogs(startTime, endTime string) ([]ChangeTypeCount, error) {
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
	rows, err := d.Query(`SELECT change_type, COUNT(*) FROM change_logs `+where+` GROUP BY change_type`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ChangeTypeCount{}
	for rows.Next() {
		var c ChangeTypeCount
		if err := rows.Scan(&c.ChangeType, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
