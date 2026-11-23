package dao

import (
	"database/sql"
	"strings"

	"github.com/AutoX/go-server/internal/db"
)

// ==================== 进程运行日志（持久化） ====================
//
// 进程输出原本只保存在 service 层的内存环形缓冲中，进程停止或服务重启后即丢失。
// 本文件把每行输出落库，供「日志管理 - 进程运行日志」页面跨时间检索。

// ProcessLogRow 进程日志行
type ProcessLogRow struct {
	ID          int64  `json:"id"`
	ProcessID   int64  `json:"processId"`
	ProcessName string `json:"processName"`
	Stream      string `json:"stream"` // stdout / stderr / system
	Line        string `json:"line"`
	CreatedAt   string `json:"createdAt"`
}

// ProcessLogQuery 进程日志查询条件
type ProcessLogQuery struct {
	ProcessID int64  // 进程 ID（0 表示不限）
	Stream    string // stdout / stderr / system（空表示不限）
	Keyword   string // 行内容模糊匹配
	StartTime string // 起始时间（ISO）
	EndTime   string // 结束时间（ISO）
	Page      int
	PageSize  int
}

func buildProcessLogWhere(q ProcessLogQuery) (string, []any) {
	conds := []string{"1=1"}
	args := []any{}

	if q.ProcessID > 0 {
		conds = append(conds, "process_id = ?")
		args = append(args, q.ProcessID)
	}
	if s := strings.TrimSpace(q.Stream); s != "" {
		conds = append(conds, "stream = ?")
		args = append(args, s)
	}
	if s := strings.TrimSpace(q.Keyword); s != "" {
		conds = append(conds, "line LIKE ?")
		args = append(args, "%"+s+"%")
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

// AppendProcessLog 写入一行进程日志
func AppendProcessLog(processID int64, processName, stream, line string) error {
	d, err := db.Get()
	if err != nil {
		return err
	}
	_, err = d.Exec(`INSERT INTO process_logs (process_id, process_name, stream, line) VALUES (?, ?, ?, ?)`,
		processID, processName, stream, line)
	return err
}

// ListProcessLogs 分页查询进程日志
func ListProcessLogs(q ProcessLogQuery) ([]ProcessLogRow, int, error) {
	d, err := db.Get()
	if err != nil {
		return nil, 0, err
	}
	where, args := buildProcessLogWhere(q)

	var total int
	if err := d.QueryRow("SELECT COUNT(*) FROM process_logs WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	page := q.Page
	if page < 1 {
		page = 1
	}
	pageSize := q.PageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	if pageSize > 1000 {
		pageSize = 1000
	}
	offset := (page - 1) * pageSize

	rows, err := d.Query(`SELECT id, process_id, process_name, stream, line, created_at
		FROM process_logs WHERE `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []ProcessLogRow{}
	for rows.Next() {
		var r ProcessLogRow
		var name, stream, line sql.NullString
		if err := rows.Scan(&r.ID, &r.ProcessID, &name, &stream, &line, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		r.ProcessName = name.String
		r.Stream = stream.String
		r.Line = line.String
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// ProcessLogProcessOption 进程下拉选项
type ProcessLogProcessOption struct {
	ProcessID   int64  `json:"processId"`
	ProcessName string `json:"processName"`
	Count       int    `json:"count"`
}

// ListProcessLogProcesses 列出有日志的进程（供筛选下拉）
func ListProcessLogProcesses() ([]ProcessLogProcessOption, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	rows, err := d.Query(`SELECT process_id, process_name, COUNT(*) AS c
		FROM process_logs GROUP BY process_id, process_name ORDER BY c DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProcessLogProcessOption{}
	for rows.Next() {
		var o ProcessLogProcessOption
		if err := rows.Scan(&o.ProcessID, &o.ProcessName, &o.Count); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ClearProcessLogs 清空指定进程（或全部）日志
func ClearProcessLogs(processID int64) error {
	d, err := db.Get()
	if err != nil {
		return err
	}
	if processID > 0 {
		_, err = d.Exec(`DELETE FROM process_logs WHERE process_id = ?`, processID)
	} else {
		_, err = d.Exec(`DELETE FROM process_logs`)
	}
	return err
}
