package tools

import (
	"fmt"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== execute_sql 工具 ========================

// ExecuteSqlInput 执行 SQL 的输入参数
type ExecuteSqlInput struct {
	// 数据库连接 ID
	DatabaseID int64 `json:"databaseId" jsonschema:"数据库连接 ID（通过 searchMemory scope=databases 查询可得）"`

	// 要执行的 SQL 语句（SELECT 查询 或 INSERT/UPDATE/DELETE）
	Sql string `json:"sql" jsonschema:"要执行的 SQL 语句（SELECT 查询或 INSERT/UPDATE/DELETE）。对 SELECT 及大批量 UPDATE/DELETE，正式执行前应先用 EXPLAIN 分析执行计划与性能"`

	// 本次执行的目的说明（便于日志阅读，选填）
	Description string `json:"description,omitempty" jsonschema:"本次执行的目的说明（选填，如：查询用户表总数）"`
}

func init() {
	RegisterMcpTool("databases", "execute_sql",
		"对指定的数据库连接执行 SQL 语句（支持 SELECT/INSERT/UPDATE/DELETE）。"+
			"支持的数据库类型：MySQL、PostgreSQL、达梦（DM）。"+
			"【重要】正式执行前必须先对目标 SQL 执行 EXPLAIN 分析执行计划与性能：检查是否命中索引、是否全表扫描、扫描行数与预估代价是否合理；"+
			"对大批量 UPDATE/DELETE 同样先用 EXPLAIN 或 SELECT 预览影响范围，确认无误后再正式执行。"+
			"执行前先用 searchMemory(scope: databases) 查询可用的数据库连接。",
		handleExecuteSql)
}

func handleExecuteSql(in ExecuteSqlInput) (string, error) {
	if in.DatabaseID <= 0 {
		return "缺少必填参数: databaseId（数据库连接 ID）。请先用 searchMemory scope=databases 查询可用连接。", nil
	}
	if strings.TrimSpace(in.Sql) == "" {
		return "缺少必填参数: sql（要执行的 SQL 语句）", nil
	}

	// 获取数据库连接配置
	conn, err := dao.GetDbConnection(in.DatabaseID)
	if err != nil {
		return fmt.Sprintf("获取数据库连接失败: %v", err), nil
	}
	if conn == nil {
		return fmt.Sprintf("数据库连接不存在: ID=%d。请检查 ID 是否正确。", in.DatabaseID), nil
	}

	// 执行 SQL
	result, err := service.ExecuteDbQuery(conn, in.Sql)
	if err != nil {
		return fmt.Sprintf("SQL 执行失败: %v", err), nil
	}

	// 格式化输出
	var b strings.Builder

	// 描述
	if in.Description != "" {
		b.WriteString(fmt.Sprintf("📝 %s\n\n", in.Description))
	}

	// 连接信息
	b.WriteString(fmt.Sprintf("🔗 连接: %s (%s @ %s:%d)", conn.Name, conn.Type, conn.Host, conn.Port))
	if conn.Database != "" {
		b.WriteString(fmt.Sprintf("/%s", conn.Database))
	}
	b.WriteString(fmt.Sprintf("\n⏱ 耗时: %d ms\n", result.DurationMs))

	// 区分查询/DML
	if len(result.Columns) > 0 {
		// SELECT 查询结果
		b.WriteString(fmt.Sprintf("📊 返回: %d 行 %d 列\n", result.RowCount, len(result.Columns)))

		// 格式化为 Markdown 表格
		if result.RowCount > 0 {
			b.WriteString("\n")
			b.WriteString(buildMarkdownTable(result.Columns, result.Rows))
		}
	} else {
		// DML 语句
		b.WriteString(fmt.Sprintf("✅ 影响行数: %d\n", result.AffectedRows))
	}

	return b.String(), nil
}

// buildMarkdownTable 构建 Markdown 表格
func buildMarkdownTable(columns []string, rows [][]string) string {
	var b strings.Builder

	// 表头
	b.WriteString("|")
	for _, col := range columns {
		b.WriteString(fmt.Sprintf(" %s |", col))
	}
	b.WriteString("\n")

	// 分隔行
	b.WriteString("|")
	for range columns {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")

	// 数据行
	for _, row := range rows {
		b.WriteString("|")
		for _, cell := range row {
			b.WriteString(fmt.Sprintf(" %s |", cell))
		}
		b.WriteString("\n")
	}

	return b.String()
}