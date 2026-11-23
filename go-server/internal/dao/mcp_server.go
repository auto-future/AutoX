package dao

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/AutoX/go-server/internal/db"
)

// ==================== MCP Server 管理 ====================

// McpServer MCP Server 注册记录
type McpServer struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Transport   string            `json:"transport"` // "streamable" | "sse"
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers"`
	Enabled     bool              `json:"enabled"`
	Description *string           `json:"description"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
}

// McpServerParams 创建/更新 MCP Server 的参数
type McpServerParams struct {
	Name        string            `json:"name"`
	Transport   string            `json:"transport"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers"`
	Enabled     *bool             `json:"enabled"`
	Description *string           `json:"description"`
}

// CreateMcpServer 创建 MCP Server 记录
func CreateMcpServer(id string, p McpServerParams) (*McpServer, error) {
	d := db.MustGet()
	transport := p.Transport
	if transport == "" {
		transport = "streamable"
	}
	enabled := 1
	if p.Enabled != nil && !*p.Enabled {
		enabled = 0
	}
	headersJSON, _ := json.Marshal(p.Headers)
	if p.Headers == nil {
		headersJSON = []byte("{}")
	}

	_, err := d.Exec(
		`INSERT INTO mcp_servers (id, name, transport, url, headers, enabled, description)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, p.Name, transport, p.URL, string(headersJSON), enabled, p.Description,
	)
	if err != nil {
		return nil, fmt.Errorf("创建 MCP Server 失败: %w", err)
	}
	return GetMcpServer(id)
}

// ListMcpServers 获取全部 MCP Server 列表
func ListMcpServers() ([]McpServer, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, name, transport, url, headers, enabled, description, created_at, updated_at
		FROM mcp_servers ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]McpServer, 0)
	for rows.Next() {
		s, err := scanMcpServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// ListEnabledMcpServers 获取已启用的 MCP Server 列表
func ListEnabledMcpServers() ([]McpServer, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, name, transport, url, headers, enabled, description, created_at, updated_at
		FROM mcp_servers WHERE enabled = 1 ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]McpServer, 0)
	for rows.Next() {
		s, err := scanMcpServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// GetMcpServer 获取单个 MCP Server
func GetMcpServer(id string) (*McpServer, error) {
	d := db.MustGet()
	rows, err := d.Query(`SELECT id, name, transport, url, headers, enabled, description, created_at, updated_at
		FROM mcp_servers WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, nil
	}
	return scanMcpServer(rows)
}

// UpdateMcpServer 更新 MCP Server（仅更新非空字段）
func UpdateMcpServer(id string, p McpServerParams) (*McpServer, error) {
	d := db.MustGet()
	sets := []string{}
	args := []any{}

	if p.Name != "" {
		sets = append(sets, "name = ?")
		args = append(args, p.Name)
	}
	if p.Transport != "" {
		sets = append(sets, "transport = ?")
		args = append(args, p.Transport)
	}
	if p.URL != "" {
		sets = append(sets, "url = ?")
		args = append(args, p.URL)
	}
	if p.Headers != nil {
		hj, _ := json.Marshal(p.Headers)
		sets = append(sets, "headers = ?")
		args = append(args, string(hj))
	}
	if p.Enabled != nil {
		enabled := 0
		if *p.Enabled {
			enabled = 1
		}
		sets = append(sets, "enabled = ?")
		args = append(args, enabled)
	}
	if p.Description != nil {
		sets = append(sets, "description = ?")
		args = append(args, *p.Description)
	}
	if len(sets) == 0 {
		return GetMcpServer(id)
	}
	sets = append(sets, "updated_at = datetime('now')")
	args = append(args, id)
	_, err := d.Exec("UPDATE mcp_servers SET "+joinComma(sets)+" WHERE id = ?", args...)
	if err != nil {
		return nil, err
	}
	return GetMcpServer(id)
}

// DeleteMcpServer 删除 MCP Server
func DeleteMcpServer(id string) error {
	d := db.MustGet()
	_, err := d.Exec("DELETE FROM mcp_servers WHERE id = ?", id)
	return err
}

// ==================== 辅助 ====================

type scannable interface {
	Scan(dest ...any) error
}

func scanMcpServer(rows scannable) (*McpServer, error) {
	var s McpServer
	var headersStr string
	var enabled int
	var desc sql.NullString
	err := rows.Scan(&s.ID, &s.Name, &s.Transport, &s.URL, &headersStr, &enabled, &desc, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return nil, err
	}
	s.Enabled = enabled == 1
	if desc.Valid {
		s.Description = &desc.String
	}
	s.Headers = make(map[string]string)
	_ = json.Unmarshal([]byte(headersStr), &s.Headers)
	return &s, nil
}
