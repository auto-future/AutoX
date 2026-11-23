package dao

import (
	"database/sql"

	"github.com/AutoX/go-server/internal/db"
)

// dbGet 返回数据库连接（内部辅助）
func dbGet() *sql.DB { return db.MustGet() }

// ==================== 服务器管理 ====================

// Server 服务器记录（含敏感字段，仅内部使用）
type Server struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	AuthType    string `json:"authType"`
	Password    any    `json:"password,omitempty"`
	PrivateKey  any    `json:"privateKey,omitempty"`
	Passphrase  any    `json:"passphrase,omitempty"`
	Description any    `json:"description"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// ServerParams 创建/更新服务器的参数
type ServerParams struct {
	Name        string
	Host        string
	Port        int
	Username    string
	AuthType    string
	Password    string
	PrivateKey  string
	Passphrase  string
	Description string
}

// CreateServer 创建服务器，返回自增 ID
func CreateServer(p ServerParams) (int64, error) {
	d := dbGet()
	nullIfEmpty := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	port := p.Port
	if port == 0 {
		port = 22
	}
	authType := p.AuthType
	if authType == "" {
		authType = "password"
	}
	res, err := d.Exec(`INSERT INTO servers (name, host, port, username, auth_type, password, private_key, passphrase, description)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.Host, port, p.Username, authType,
		nullIfEmpty(p.Password), nullIfEmpty(p.PrivateKey), nullIfEmpty(p.Passphrase), nullIfEmpty(p.Description))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListServers 获取服务器列表（不含敏感字段）
func ListServers() ([]Server, error) {
	d := dbGet()
	rows, err := d.Query(`SELECT id, name, host, port, username, auth_type, description, created_at, updated_at
		FROM servers ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Server{}
	for rows.Next() {
		var s Server
		var desc sql.NullString
		if err := rows.Scan(&s.ID, &s.Name, &s.Host, &s.Port, &s.Username, &s.AuthType, &desc, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.Description = nullStr(desc)
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetServer 获取服务器详情（含敏感字段）
func GetServer(id int64) (*Server, error) {
	d := dbGet()
	var s Server
	var password, privateKey, passphrase, desc sql.NullString
	err := d.QueryRow(`SELECT id, name, host, port, username, auth_type, password, private_key, passphrase,
		description, created_at, updated_at FROM servers WHERE id = ?`, id).
		Scan(&s.ID, &s.Name, &s.Host, &s.Port, &s.Username, &s.AuthType,
			&password, &privateKey, &passphrase, &desc, &s.CreatedAt, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Password = nullStr(password)
	s.PrivateKey = nullStr(privateKey)
	s.Passphrase = nullStr(passphrase)
	s.Description = nullStr(desc)
	return &s, nil
}

// UpdateServer 更新服务器（仅更新非空字段）
func UpdateServer(id int64, p ServerParams) error {
	d := dbGet()
	sets := []string{}
	args := []any{}
	if p.Name != "" {
		sets = append(sets, "name = ?")
		args = append(args, p.Name)
	}
	if p.Host != "" {
		sets = append(sets, "host = ?")
		args = append(args, p.Host)
	}
	if p.Port != 0 {
		sets = append(sets, "port = ?")
		args = append(args, p.Port)
	}
	if p.Username != "" {
		sets = append(sets, "username = ?")
		args = append(args, p.Username)
	}
	if p.AuthType != "" {
		sets = append(sets, "auth_type = ?")
		args = append(args, p.AuthType)
	}
	if p.Password != "" {
		sets = append(sets, "password = ?")
		args = append(args, p.Password)
	}
	if p.PrivateKey != "" {
		sets = append(sets, "private_key = ?")
		args = append(args, p.PrivateKey)
	}
	if p.Passphrase != "" {
		sets = append(sets, "passphrase = ?")
		args = append(args, p.Passphrase)
	}
	if p.Description != "" {
		sets = append(sets, "description = ?")
		args = append(args, p.Description)
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "updated_at = datetime('now')")
	args = append(args, id)
	_, err := d.Exec(`UPDATE servers SET `+joinComma(sets)+` WHERE id = ?`, args...)
	return err
}

// DeleteServer 删除服务器
func DeleteServer(id int64) error {
	d := dbGet()
	_, err := d.Exec(`DELETE FROM servers WHERE id = ?`, id)
	return err
}

// ==================== SSH 执行历史 ====================

// SSHExecution SSH 执行记录
type SSHExecution struct {
	ID         int64  `json:"id"`
	ServerID   int64  `json:"serverId"`
	SessionID  any    `json:"sessionId"`
	Command    string `json:"command"`
	Output     any    `json:"output"`
	Error      any    `json:"error"`
	ExitCode   any    `json:"exitCode"`
	ExecutedAt string `json:"executedAt"`
}

// CreateSSHExecution 创建 SSH 执行记录
func CreateSSHExecution(serverID int64, sessionID, command, output, errText string, exitCode int) (int64, error) {
	d := dbGet()
	nullIfEmpty := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	res, err := d.Exec(`INSERT INTO ssh_executions (server_id, session_id, command, output, error, exit_code)
		VALUES (?, ?, ?, ?, ?, ?)`,
		serverID, nullIfEmpty(sessionID), command, nullIfEmpty(output), nullIfEmpty(errText), exitCode)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetServerExecutions 获取服务器的执行历史
func GetServerExecutions(serverID int64, limit int) ([]SSHExecution, error) {
	if limit <= 0 {
		limit = 50
	}
	return querySSHExecutions(`SELECT id, server_id, session_id, command, output, error, exit_code, executed_at
		FROM ssh_executions WHERE server_id = ? ORDER BY executed_at DESC LIMIT ?`, serverID, limit)
}

// GetSessionSSHExecutions 获取会话的执行历史
func GetSessionSSHExecutions(sessionID string) ([]SSHExecution, error) {
	return querySSHExecutions(`SELECT id, server_id, session_id, command, output, error, exit_code, executed_at
		FROM ssh_executions WHERE session_id = ? ORDER BY executed_at DESC`, sessionID)
}

func querySSHExecutions(query string, args ...any) ([]SSHExecution, error) {
	d := dbGet()
	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []SSHExecution{}
	for rows.Next() {
		var e SSHExecution
		var sessionID, output, errText sql.NullString
		var exitCode sql.NullInt64
		if err := rows.Scan(&e.ID, &e.ServerID, &sessionID, &e.Command, &output, &errText, &exitCode, &e.ExecutedAt); err != nil {
			return nil, err
		}
		e.SessionID = nullStr(sessionID)
		e.Output = nullStr(output)
		e.Error = nullStr(errText)
		if exitCode.Valid {
			e.ExitCode = exitCode.Int64
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func joinComma(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}
