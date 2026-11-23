package dao

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/AutoX/go-server/internal/db"
)

// DbConnection 数据库连接配置
// Type 取值：mysql / postgres / dm（达梦）
type DbConnection struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	Database    string `json:"database"`
	Schema      string `json:"schema"`
	Description string `json:"description"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

const dbConnColumns = `id, name, type, host, port, username, password, database, schema_name, COALESCE(description, ''), created_at, updated_at`

func scanDbConnection(row interface{ Scan(...any) error }) (*DbConnection, error) {
	var c DbConnection
	err := row.Scan(&c.ID, &c.Name, &c.Type, &c.Host, &c.Port, &c.Username, &c.Password,
		&c.Database, &c.Schema, &c.Description, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ListDbConnections 列出数据库连接，可按名称/主机/库名/描述/类型关键词检索
func ListDbConnections(keyword string) ([]DbConnection, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}

	query := `SELECT ` + dbConnColumns + ` FROM db_connections`
	args := []any{}
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + kw + "%"
		query += ` WHERE name LIKE ? OR host LIKE ? OR database LIKE ? OR COALESCE(description,'') LIKE ? OR type LIKE ?`
		args = append(args, like, like, like, like, like)
	}
	query += ` ORDER BY id DESC`

	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DbConnection{}
	for rows.Next() {
		c, err := scanDbConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// GetDbConnection 按 ID 查询
func GetDbConnection(id int64) (*DbConnection, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	row := d.QueryRow(`SELECT `+dbConnColumns+` FROM db_connections WHERE id = ?`, id)
	c, err := scanDbConnection(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return c, err
}

// GetDbConnectionByName 按名称查询
func GetDbConnectionByName(name string) (*DbConnection, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	row := d.QueryRow(`SELECT `+dbConnColumns+` FROM db_connections WHERE name = ? ORDER BY id DESC LIMIT 1`, name)
	c, err := scanDbConnection(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return c, err
}

// CreateDbConnection 新增数据库连接
func CreateDbConnection(c DbConnection) (*DbConnection, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	now := nowISO()
	res, err := d.Exec(`INSERT INTO db_connections
		(name, type, host, port, username, password, database, schema_name, description, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Name, c.Type, c.Host, c.Port, c.Username, c.Password, c.Database, c.Schema, c.Description, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return GetDbConnection(id)
}

// UpdateDbConnection 更新数据库连接
func UpdateDbConnection(id int64, c DbConnection) (*DbConnection, error) {
	d, err := db.Get()
	if err != nil {
		return nil, err
	}
	_, err = d.Exec(`UPDATE db_connections SET
		name = ?, type = ?, host = ?, port = ?, username = ?, password = ?,
		database = ?, schema_name = ?, description = ?, updated_at = ?
		WHERE id = ?`,
		c.Name, c.Type, c.Host, c.Port, c.Username, c.Password, c.Database, c.Schema, c.Description, nowISO(), id)
	if err != nil {
		return nil, err
	}
	return GetDbConnection(id)
}

// DeleteDbConnection 删除数据库连接
func DeleteDbConnection(id int64) error {
	d, err := db.Get()
	if err != nil {
		return err
	}
	res, err := d.Exec(`DELETE FROM db_connections WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("数据库连接不存在")
	}
	return nil
}
