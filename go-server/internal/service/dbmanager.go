package service

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/dao"

	_ "gitee.com/chunanyong/dm"
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"
)

// 查询结果最多返回的行数，超出则截断
const dbQueryRowLimit = 1000

// DbQueryResult 统一查询结果
// Columns 列名顺序；Rows 每行按列顺序的字符串值
type DbQueryResult struct {
	Columns      []string   `json:"columns"`
	Rows         [][]string `json:"rows"`
	RowCount     int        `json:"rowCount"`
	AffectedRows int64      `json:"affectedRows"`
	DurationMs   int64      `json:"durationMs"`
	Truncated    bool       `json:"truncated"`
}

// buildDSN 按数据库类型构造连接串
func buildDSN(c *dao.DbConnection) (driver, dsn string) {
	switch strings.ToLower(c.Type) {
	case "mysql":
		return "mysql", fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=true&timeout=10s",
			c.Username, c.Password, c.Host, c.Port, c.Database)
	case "postgres", "postgresql":
		return "postgres", fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=disable connect_timeout=10",
			c.Host, c.Port, c.Username, c.Password, c.Database)
	case "dm":
		return "dm", fmt.Sprintf("dm://%s:%s@%s:%d", c.Username, c.Password, c.Host, c.Port)
	}
	return "", ""
}

// openDB 打开数据库连接
func openDB(c *dao.DbConnection) (*sql.DB, error) {
	driver, dsn := buildDSN(c)
	if driver == "" {
		return nil, fmt.Errorf("不支持的数据库类型: %s", c.Type)
	}

	d, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(2)
	d.SetMaxIdleConns(1)
	d.SetConnMaxLifetime(5 * time.Minute)
	return d, nil
}

// TestDbConnection 测试连接是否可用
func TestDbConnection(c *dao.DbConnection) (int64, error) {
	d, err := openDB(c)
	if err != nil {
		return 0, err
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	if err := d.PingContext(ctx); err != nil {
		return 0, err
	}

	// 达梦需要 FROM DUAL
	probe := "SELECT 1"
	if strings.ToLower(c.Type) == "dm" {
		probe = "SELECT 1 FROM DUAL"
	}
	var v int
	if err := d.QueryRowContext(ctx, probe).Scan(&v); err != nil {
		return 0, err
	}
	return time.Since(start).Milliseconds(), nil
}

// ExecuteDbQuery 执行查询语句并返回统一结果
func ExecuteDbQuery(c *dao.DbConnection, sqlText string) (*DbQueryResult, error) {
	d, err := openDB(c)
	if err != nil {
		return nil, err
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// PostgreSQL 支持指定 schema
	if (strings.ToLower(c.Type) == "postgres" || strings.ToLower(c.Type) == "postgresql") && c.Schema != "" {
		if _, err := d.ExecContext(ctx, fmt.Sprintf("SET search_path TO %s", quoteIdent(c.Schema))); err != nil {
			return nil, fmt.Errorf("设置 schema 失败: %w", err)
		}
	}

	start := time.Now()
	rows, err := d.QueryContext(ctx, sqlText)
	if err != nil {
		// 非查询语句（INSERT/UPDATE/DELETE）走 Exec
		res, execErr := d.ExecContext(ctx, sqlText)
		if execErr != nil {
			return nil, err
		}
		affected, _ := res.RowsAffected()
		return &DbQueryResult{
			Columns:      []string{},
			Rows:         [][]string{},
			AffectedRows: affected,
			DurationMs:   time.Since(start).Milliseconds(),
		}, nil
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	result := &DbQueryResult{Columns: cols, Rows: [][]string{}}
	for rows.Next() {
		if len(result.Rows) >= dbQueryRowLimit {
			result.Truncated = true
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make([]string, len(cols))
		for i, v := range vals {
			row[i] = formatDbValue(v)
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	result.RowCount = len(result.Rows)
	result.DurationMs = time.Since(start).Milliseconds()
	return result, nil
}

// formatDbValue 把数据库值统一转为字符串
func formatDbValue(v any) string {
	switch val := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(val)
	case time.Time:
		return val.Format("2006-01-02 15:04:05")
	default:
		return fmt.Sprintf("%v", val)
	}
}

// quoteIdent 简单标识符引用（仅允许字母数字下划线，防注入）
func quoteIdent(s string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return -1
	}, s)
	return `"` + clean + `"`
}
