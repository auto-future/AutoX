package dao

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/AutoX/go-server/internal/db"
)

// ProjectProcess 项目进程配置与运行状态
type ProjectProcess struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Command     string  `json:"command"`
	WorkDir     string  `json:"workDir"`
	Description string  `json:"description"`
	PID         *int    `json:"pid"`
	Status      string  `json:"status"`
	StartedAt   *string `json:"startedAt"`
	StoppedAt   *string `json:"stoppedAt"`
	CreatedAt   string  `json:"createdAt"`
	UpdatedAt   string  `json:"updatedAt"`
}

const processColumns = `id, name, command, work_dir, COALESCE(description, ''), pid, status, started_at, stopped_at, created_at, updated_at`

func scanProcess(row interface{ Scan(...any) error }) (*ProjectProcess, error) {
	var p ProjectProcess
	var pid sql.NullInt64
	var startedAt, stoppedAt sql.NullString
	err := row.Scan(&p.ID, &p.Name, &p.Command, &p.WorkDir, &p.Description,
		&pid, &p.Status, &startedAt, &stoppedAt, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if pid.Valid {
		v := int(pid.Int64)
		p.PID = &v
	}
	if startedAt.Valid {
		p.StartedAt = &startedAt.String
	}
	if stoppedAt.Valid {
		p.StoppedAt = &stoppedAt.String
	}
	return &p, nil
}

// ListProjectProcesses 列出全部项目进程，可按名称/命令/工作目录关键词过滤
func ListProjectProcesses(keyword string) ([]ProjectProcess, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}

	query := `SELECT ` + processColumns + ` FROM project_processes`
	args := []any{}
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + kw + "%"
		query += ` WHERE name LIKE ? OR command LIKE ? OR work_dir LIKE ? OR COALESCE(description,'') LIKE ?`
		args = append(args, like, like, like, like)
	}
	query += ` ORDER BY id DESC`

	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProjectProcess{}
	for rows.Next() {
		p, err := scanProcess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// GetProjectProcess 按 ID 查询
func GetProjectProcess(id int64) (*ProjectProcess, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	row := d.QueryRow(`SELECT `+processColumns+` FROM project_processes WHERE id = ?`, id)
	p, err := scanProcess(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return p, err
}

// GetProjectProcessByName 按名称查询
func GetProjectProcessByName(name string) (*ProjectProcess, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	row := d.QueryRow(`SELECT `+processColumns+` FROM project_processes WHERE name = ? ORDER BY id DESC LIMIT 1`, name)
	p, err := scanProcess(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return p, err
}

// CreateProjectProcess 新增项目进程配置
func CreateProjectProcess(name, command, workDir, description string) (*ProjectProcess, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	now := nowISO()
	res, err := d.Exec(`INSERT INTO project_processes
		(name, command, work_dir, description, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'stopped', ?, ?)`,
		name, command, workDir, description, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return GetProjectProcess(id)
}

// UpdateProjectProcess 更新项目进程配置（指针为 nil 表示不修改）
func UpdateProjectProcess(id int64, name, command, workDir, description *string) (*ProjectProcess, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	_, err = d.Exec(`UPDATE project_processes SET
		name = COALESCE(?, name),
		command = COALESCE(?, command),
		work_dir = COALESCE(?, work_dir),
		description = COALESCE(?, description),
		updated_at = ?
		WHERE id = ?`,
		name, command, workDir, description, nowISO(), id)
	if err != nil {
		return nil, err
	}
	return GetProjectProcess(id)
}

// SetProjectProcessStatus 更新运行状态与 PID
func SetProjectProcessStatus(id int64, status string, pid *int) error {
	d, err := db.Get()
	if err != nil {
		return err
	}
	now := nowISO()
	if status == "running" {
		_, err = d.Exec(`UPDATE project_processes SET status = ?, pid = ?, started_at = ?, stopped_at = NULL, updated_at = ? WHERE id = ?`,
			status, pid, now, now, id)
	} else {
		_, err = d.Exec(`UPDATE project_processes SET status = ?, pid = NULL, stopped_at = ?, updated_at = ? WHERE id = ?`,
			status, now, now, id)
	}
	return err
}

// DeleteProjectProcess 删除项目进程配置
func DeleteProjectProcess(id int64) error {
	d, err := db.Get()
	if err != nil {
		return err
	}
	res, err := d.Exec(`DELETE FROM project_processes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("项目进程不存在")
	}
	return nil
}

// ResetAllProjectProcessStatus 服务启动时把残留的 running 状态重置为 stopped。
func ResetAllProjectProcessStatus() error {
	d, err := db.Get()
	if err != nil {
		return err
	}
	_, err = d.Exec(`UPDATE project_processes SET status = 'stopped', pid = NULL, updated_at = ? WHERE status = 'running'`, nowISO())
	return err
}

// GetRunningProcesses 查询所有状态为 running 的进程（用于服务重启时恢复）。
func GetRunningProcesses() ([]ProjectProcess, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	rows, err := d.Query(`SELECT ` + processColumns + ` FROM project_processes WHERE status = 'running' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProjectProcess{}
	for rows.Next() {
		p, err := scanProcess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}
