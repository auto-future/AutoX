// Package db 提供 SQLite 数据库初始化与连接管理。
//
// 使用纯 Go 驱动 modernc.org/sqlite（无 CGO），保证 Windows / Linux 交叉编译。
package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"

	"github.com/AutoX/go-server/internal/config"
)

var (
	mu   sync.Mutex
	conn *sql.DB
	err  error
)

// Get 返回数据库单例（首次调用时初始化表结构）。
func Get() (*sql.DB, error) {
	mu.Lock()
	defer mu.Unlock()
	if conn == nil {
		conn, err = open()
	}
	return conn, err
}

// MustGet 返回数据库单例，失败时 panic。
func MustGet() *sql.DB {
	d, e := Get()
	if e != nil {
		panic(e)
	}
	return d
}

// Reload 关闭当前数据库连接并切换到 config.DataDir 指向的新数据目录重新打开。
// 用于「数据目录」保存后立即生效（初始配置向导 / 设置页修改数据目录，无需重启）。
// 注意：调用方需确保此时无进行中的查询（首次启动配置向导阶段是安全的）。
func Reload() error {
	mu.Lock()
	defer mu.Unlock()
	if conn != nil {
		_ = conn.Close()
		conn = nil
	}
	err = nil
	d, e := open()
	if e != nil {
		err = e
		return e
	}
	conn = d
	return nil
}

func open() (*sql.DB, error) {
	path := config.DBPath()
	if e := os.MkdirAll(filepath.Dir(path), 0o755); e != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", e)
	}

	// _pragma 参数在连接建立时执行，等价于 better-sqlite3 的 pragma()
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)"
	d, e := sql.Open("sqlite", dsn)
	if e != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", e)
	}
	// SQLite 单写多读，限制连接数避免锁竞争
	d.SetMaxOpenConns(8)
	d.SetMaxIdleConns(4)

	if e := d.Ping(); e != nil {
		return nil, fmt.Errorf("连接数据库失败: %w", e)
	}
	if e := initTables(d); e != nil {
		return nil, fmt.Errorf("初始化表结构失败: %w", e)
	}
	fmt.Printf("[DB] 数据库已连接: %s\n", path)
	return d, nil
}

// Close 关闭数据库连接。
func Close() {
	if conn != nil {
		_ = conn.Close()
		conn = nil
	}
}

const schema = `
-- 通用配置表（key-value 存储）
CREATE TABLE IF NOT EXISTS config (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at TEXT DEFAULT (datetime('now'))
);

-- AI 提供商表
CREATE TABLE IF NOT EXISTS ai_providers (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  api_url    TEXT NOT NULL DEFAULT '',
  api_key    TEXT NOT NULL DEFAULT '',
  model      TEXT NOT NULL DEFAULT 'gpt-4o',
  input_price  REAL DEFAULT 0,
  output_price REAL DEFAULT 0,
  sort_order INTEGER DEFAULT 0,
  created_at TEXT DEFAULT (datetime('now')),
  updated_at TEXT DEFAULT (datetime('now'))
);

-- 对话消息主表
CREATE TABLE IF NOT EXISTS chat_messages (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  role       TEXT NOT NULL,
  content    TEXT,
  content_parts TEXT,  -- 多模态内容（图片等）的 JSON 数组（如 [{"type":"image_url",...}]）
  state      TEXT NOT NULL DEFAULT 'done',
  user_id    TEXT NOT NULL DEFAULT 'default',
  parent_id  INTEGER REFERENCES chat_messages(id) ON DELETE SET NULL,  -- 助手消息关联的用户消息 ID
  project    TEXT,  -- 该用户输入实际所属项目/归属
  remark     TEXT,  -- 用户输入备注
  created_at TEXT DEFAULT (datetime('now'))
);

-- 助手消息表（与用户消息分离，通过外键 user_message_id 关联 chat_messages.id）
CREATE TABLE IF NOT EXISTS assistant_messages (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  user_message_id INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
  content         TEXT,
  content_parts   TEXT,  -- 多模态内容（图片等）的 JSON 数组
  state           TEXT NOT NULL DEFAULT 'done',
  created_at      TEXT DEFAULT (datetime('now'))
);

-- 消息附件表
CREATE TABLE IF NOT EXISTS message_attachments (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  message_id  INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
  file_name   TEXT NOT NULL,
  file_type   TEXT NOT NULL,
  mime_type   TEXT NOT NULL,
  file_size   INTEGER NOT NULL,
  storage_url TEXT
);

-- 执行日志表（合并工具调用和 Agent 事件）
CREATE TABLE IF NOT EXISTS execution_logs (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  message_id   INTEGER NOT NULL,  -- 执行日志挂助手消息(assistant_messages.id), 不做跨表外键约束
  user_id      TEXT NOT NULL DEFAULT 'default',
  event_type   TEXT NOT NULL,
  round        INTEGER NOT NULL,
  content      TEXT,
  tool_name    TEXT,
  tool_args    TEXT,
  description  TEXT,
  status       TEXT,
  result       TEXT,
  error        TEXT,
  total_rounds INTEGER,
  started_at   TEXT,
  completed_at TEXT,
  created_at   TEXT DEFAULT (datetime('now'))
);

-- 变更日志主表
CREATE TABLE IF NOT EXISTS change_logs (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  file_path        TEXT NOT NULL,
  file_name        TEXT NOT NULL,
  file_type        TEXT NOT NULL,
  relative_path    TEXT NOT NULL,
  change_type      TEXT NOT NULL,
  description      TEXT NOT NULL,
  user_id          TEXT NOT NULL DEFAULT 'default',
  message_id       INTEGER,
  execution_log_id INTEGER,
  operator         TEXT DEFAULT 'ai',
  operator_name    TEXT,
  created_at       TEXT DEFAULT (datetime('now')),
  FOREIGN KEY (message_id) REFERENCES chat_messages(id) ON DELETE SET NULL
);

-- 变更日志内容表
CREATE TABLE IF NOT EXISTS change_log_contents (
  change_log_id INTEGER PRIMARY KEY,
  old_code      TEXT,
  new_code      TEXT,
  FOREIGN KEY (change_log_id) REFERENCES change_logs(id) ON DELETE CASCADE
);

-- 服务器管理表
CREATE TABLE IF NOT EXISTS servers (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  name        TEXT NOT NULL,
  host        TEXT NOT NULL,
  port        INTEGER NOT NULL DEFAULT 22,
  username    TEXT NOT NULL,
  auth_type   TEXT NOT NULL DEFAULT 'password',
  password    TEXT,
  private_key TEXT,
  passphrase  TEXT,
  description TEXT,
  created_at  TEXT DEFAULT (datetime('now')),
  updated_at  TEXT DEFAULT (datetime('now'))
);

-- SSH 执行历史表
CREATE TABLE IF NOT EXISTS ssh_executions (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  server_id   INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  user_id     TEXT NOT NULL DEFAULT 'default',
  command     TEXT NOT NULL,
  output      TEXT,
  error       TEXT,
  exit_code   INTEGER,
  executed_at TEXT DEFAULT (datetime('now'))
);

-- MCP 工具调用统计表
CREATE TABLE IF NOT EXISTS tool_call_stats (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  tool_name     TEXT NOT NULL,
  success       INTEGER NOT NULL DEFAULT 1,
  duration_ms   INTEGER,
  error_message TEXT,
  user_id       TEXT NOT NULL DEFAULT 'default',
  message_id    INTEGER,
  created_at    TEXT DEFAULT (datetime('now'))
);

-- 项目进程管理表（记录项目启动命令、工作目录与运行状态）
CREATE TABLE IF NOT EXISTS project_processes (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  name        TEXT NOT NULL,
  command     TEXT NOT NULL,
  work_dir    TEXT NOT NULL DEFAULT '',
  description TEXT,
  pid         INTEGER,
  status      TEXT NOT NULL DEFAULT 'stopped',
  started_at  TEXT,
  stopped_at  TEXT,
  created_at  TEXT DEFAULT (datetime('now')),
  updated_at  TEXT DEFAULT (datetime('now'))
);

-- 数据库连接管理表（MySQL / PostgreSQL / 达梦）
CREATE TABLE IF NOT EXISTS db_connections (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  name        TEXT NOT NULL,
  type        TEXT NOT NULL,
  host        TEXT NOT NULL,
  port        INTEGER NOT NULL,
  username    TEXT NOT NULL DEFAULT '',
  password    TEXT NOT NULL DEFAULT '',
  database    TEXT NOT NULL DEFAULT '',
  schema_name TEXT NOT NULL DEFAULT '',
  description TEXT,
  created_at  TEXT DEFAULT (datetime('now')),
  updated_at  TEXT DEFAULT (datetime('now'))
);

-- 进程运行日志表（持久化项目进程的 stdout/stderr 输出）
CREATE TABLE IF NOT EXISTS process_logs (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  process_id INTEGER NOT NULL,
  stream     TEXT NOT NULL DEFAULT 'stdout',
  line       TEXT NOT NULL,
  created_at TEXT DEFAULT (datetime('now'))
);

-- MCP Server 注册表（外部工具服务器，支持 Streamable HTTP / SSE 传输）
CREATE TABLE IF NOT EXISTS mcp_servers (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL,
  transport   TEXT NOT NULL DEFAULT 'streamable',
  url         TEXT NOT NULL,
  headers     TEXT NOT NULL DEFAULT '{}',
  enabled     INTEGER NOT NULL DEFAULT 1,
  description TEXT,
  created_at  TEXT DEFAULT (datetime('now')),
  updated_at  TEXT DEFAULT (datetime('now'))
);

-- 消息队列表（流式对话期间暂存待发送的消息，持久化到数据库以支持刷新恢复）
-- message_id 直接关联 chat_messages，同时作为任务标识
-- 用户输入文本存储在 chat_messages.content 中，通过 message_id 关联
-- depends_on 关联另一个 message_id，实现任务依赖
CREATE TABLE IF NOT EXISTS message_queue (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id     TEXT NOT NULL DEFAULT 'default',
  message_id  INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
  attachments TEXT NOT NULL DEFAULT '[]',
  depends_on  INTEGER REFERENCES chat_messages(id) ON DELETE SET NULL,
  evaluation  TEXT NOT NULL DEFAULT '',
  sort_order  INTEGER NOT NULL DEFAULT 0,
  created_at  TEXT DEFAULT (datetime('now')),
  updated_at  TEXT DEFAULT (datetime('now'))
);


CREATE INDEX IF NOT EXISTS idx_attachments_message ON message_attachments(message_id);
CREATE INDEX IF NOT EXISTS idx_exec_logs_message ON execution_logs(message_id);
CREATE INDEX IF NOT EXISTS idx_exec_logs_user ON execution_logs(user_id);
CREATE INDEX IF NOT EXISTS idx_project_processes_status ON project_processes(status);
CREATE INDEX IF NOT EXISTS idx_project_processes_name ON project_processes(name);
CREATE INDEX IF NOT EXISTS idx_db_connections_type ON db_connections(type);
CREATE INDEX IF NOT EXISTS idx_db_connections_name ON db_connections(name);

CREATE INDEX IF NOT EXISTS idx_change_logs_user ON change_logs(user_id);
CREATE INDEX IF NOT EXISTS idx_change_logs_file ON change_logs(file_path);
CREATE INDEX IF NOT EXISTS idx_change_logs_type ON change_logs(file_type);
CREATE INDEX IF NOT EXISTS idx_change_logs_created ON change_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ssh_executions_server ON ssh_executions(server_id);
CREATE INDEX IF NOT EXISTS idx_tool_call_stats_tool ON tool_call_stats(tool_name);
CREATE INDEX IF NOT EXISTS idx_tool_call_stats_created ON tool_call_stats(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_mcp_servers_enabled ON mcp_servers(enabled);

`

func initTables(d *sql.DB) error {
	if _, e := d.Exec(schema); e != nil {
		return e
	}
	// 迁移（去 session）：为所有原 session 维度的表补充 user_id 列，回填默认用户 'default'。
	for _, t := range []struct{ table, col string }{
		{"chat_messages", "user_id"},
		{"assistant_messages", "user_id"},
		{"execution_logs", "user_id"},
		{"change_logs", "user_id"},
		{"ssh_executions", "user_id"},
		{"message_queue", "user_id"},
		{"tool_call_stats", "user_id"},
	} {
		if e := ensureColumn(d, t.table, t.col, "TEXT NOT NULL DEFAULT 'default'"); e != nil {
			return e
		}
	}
	// 为兼容旧数据，把已有行的 user_id 回填为 'default'（旧库只有单一用户）。
	for _, t := range []string{"chat_messages", "assistant_messages", "execution_logs", "change_logs", "ssh_executions", "message_queue", "tool_call_stats"} {
		if _, e := d.Exec("UPDATE " + t + " SET user_id = 'default' WHERE user_id IS NULL OR user_id = ''"); e != nil {
			return e
		}
	}
	// 迁移（彻底移除 session 概念）：删除旧库残留的 session_id 列、chat_sessions 表及相关索引。
	if e := dropSessionColumns(d); e != nil {
		return e
	}
	// 迁移：execution_logs.message_id 原外键指向 chat_messages，但助手消息已拆到 assistant_messages 表，
	// 外键会导致写入 assistant id 失败，需重建去除该外键约束。
	if e := rebuildExecutionLogsRemoveFK(d); e != nil {
		return e
	}
	// 迁移：旧库的 execution_logs 可能缺少 description 列，补上。
	if e := ensureColumn(d, "execution_logs", "description", "TEXT"); e != nil {
		return e
	}
	// 迁移：tool_result 元信息列（LLM 识别后的结构化结果 + 原始结果存储标记）
	for _, c := range []struct{ name, typ string }{
		{"result_stored", "INTEGER DEFAULT 1"},
		{"result_summary", "TEXT"},
		{"result_keywords", "TEXT"},
		{"result_files", "TEXT"},
		{"result_meta", "TEXT"},
	} {
		if e := ensureColumn(d, "execution_logs", c.name, c.typ); e != nil {
			return e
		}
	}
	// 迁移：旧库的 process_logs 可能缺少 process_name 列，补上。
	if e := ensureColumn(d, "process_logs", "process_name", "TEXT"); e != nil {
		return e
	}
	// 迁移：旧版 project_processes 表的 id 列可能是 TEXT 类型（proc_xxx 格式），
	// 需要重建为 INTEGER PRIMARY KEY AUTOINCREMENT。
	if e := migrateProjectProcessesID(d); e != nil {
		return e
	}
	// 迁移：旧版 db_connections 表可能 id 为 TEXT 或缺少 schema_name 列，重建。
	if e := migrateDbConnections(d); e != nil {
		return e
	}
	// 迁移：旧版 message_queue 表可能缺少 state/task_id/depends_on/message_id/updated_at 列
	if e := migrateMessageQueue(d); e != nil {
		return e
	}
	// 迁移后创建依赖新列的索引（不能在 schema 中创建，因为旧库可能缺少这些列）
	d.Exec("CREATE INDEX IF NOT EXISTS idx_message_queue_message ON message_queue(message_id)")
	d.Exec("CREATE INDEX IF NOT EXISTS idx_message_queue_depends ON message_queue(depends_on)")
	d.Exec("CREATE INDEX IF NOT EXISTS idx_message_queue_user ON message_queue(user_id, sort_order)")
	d.Exec("CREATE INDEX IF NOT EXISTS idx_chat_messages_state ON chat_messages(state)")
	d.Exec("CREATE INDEX IF NOT EXISTS idx_chat_messages_parent ON chat_messages(parent_id)")
	d.Exec("CREATE INDEX IF NOT EXISTS idx_chat_messages_user ON chat_messages(user_id)")
	d.Exec("CREATE INDEX IF NOT EXISTS idx_assistant_messages_user ON assistant_messages(user_message_id)")
	// 迁移：将旧版 chat_messages 中的 assistant 消息迁移到独立表 assistant_messages
	if e := migrateAssistantMessages(d); e != nil {
		return e
	}
	// 迁移：chat_messages 添加 parent_id 列（助手消息关联的用户消息 ID）
	ensureColumn(d, "chat_messages", "parent_id", "INTEGER REFERENCES chat_messages(id) ON DELETE SET NULL")
	// 迁移：chat_messages 添加 project/remark 列（用户输入的评估归属与备注，持久化）
	ensureColumn(d, "chat_messages", "project", "TEXT")
	ensureColumn(d, "chat_messages", "remark", "TEXT")
	// 迁移：chat_messages / assistant_messages 添加 content_parts 列（多模态内容，如图片 data URL）
	ensureColumn(d, "chat_messages", "content_parts", "TEXT")
	ensureColumn(d, "assistant_messages", "content_parts", "TEXT")
	// 迁移：ai_providers 添加模型计价列（每百万 token 单价，0 表示未配置、不计费）
	ensureColumn(d, "ai_providers", "input_price", "REAL DEFAULT 0")
	ensureColumn(d, "ai_providers", "output_price", "REAL DEFAULT 0")
	// 迁移：删除已废弃的 task_records 和 token_stats 表
	d.Exec("DROP TABLE IF EXISTS token_stats")
	d.Exec("DROP TABLE IF EXISTS task_records")
	// 项目管理系统表（项目管理工具集）
	if e := initProjectTables(d); e != nil {
		return e
	}

	return nil
}

// dropSessionColumns 彻底移除旧库中残留的 session 概念：
// 删除 chat_sessions 表及各业务表的 session_id 列、相关索引。
// 需先删除依赖 session_id 的索引/外键，再 DROP COLUMN（SQLite 3.35+ 支持）。
func dropSessionColumns(d *sql.DB) error {
	// 1. 删除所有 session_id 相关索引
	for _, idx := range []string{
		"idx_messages_session",
		"idx_exec_logs_session",
		"idx_change_logs_session",
		"idx_ssh_executions_session",
		"idx_message_queue_session",
		"idx_assistant_messages_session",
	} {
		d.Exec("DROP INDEX IF EXISTS " + idx)
	}
	// 2. 删除各业务表的 session_id 列（需逐表处理，DROP COLUMN 有外键/索引约束时先清理）
	for _, t := range []string{
		"chat_messages",
		"assistant_messages",
		"execution_logs",
		"change_logs",
		"ssh_executions",
		"tool_call_stats",
		"message_queue",
	} {
		if e := dropColumnIfExists(d, t, "session_id"); e != nil {
			return e
		}
	}
	// 3. 删除不再使用的 chat_sessions 表
	if _, e := d.Exec("DROP TABLE IF EXISTS chat_sessions"); e != nil {
		return e
	}
	return nil
}

// dropColumnIfExists 若表中存在指定列则 ALTER TABLE DROP COLUMN。
func dropColumnIfExists(d *sql.DB, table, column string) error {
	rows, e := d.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if e != nil {
		return nil // 表不存在，忽略
	}
	defer rows.Close()
	exists := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if e := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); e != nil {
			return e
		}
		if name == column {
			exists = true
		}
	}
	if !exists {
		return nil
	}
	// 注意：change_logs/chat_messages 的 session_id 有外键约束，DROP COLUMN 前 SQLite 要求外键引用不存在。
	// 由于 chat_sessions 表随后会被 DROP，先 DROP 外键约束不现实（SQLite 不支持 DROP CONSTRAINT），
	// 但对已有外键的列 DROP COLUMN 会报错，因此这里用重建表的方式兼容。
	// 此处逐表处理：先尝试 DROP COLUMN，失败则走重建路径。
	_, e = d.Exec(fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", table, column))
	if e == nil {
		fmt.Printf("[DB] ✓ 已删除 %s.%s 列\n", table, column)
		return nil
	}
	// DROP COLUMN 受外键/索引限制失败，改用重建表（复制无 session_id 的数据）。
	fmt.Printf("[DB] %s.%s 受约束，改用重建表迁移: %v\n", table, column, e)
	return rebuildTableWithoutColumn(d, table, column)
}

// rebuildTableWithoutColumn 重建表以移除指定列（保留其余列的数据）。
func rebuildTableWithoutColumn(d *sql.DB, table, dropCol string) error {
	rows, e := d.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if e != nil {
		return e
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if e := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); e != nil {
			return e
		}
		if name != dropCol {
			cols = append(cols, name)
		}
	}
	if len(cols) == 0 {
		return nil
	}
	colList := strings.Join(cols, ", ")
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	stmts := []string{
		fmt.Sprintf("CREATE TABLE %s_new AS SELECT %s FROM %s", table, colList, table),
		fmt.Sprintf("DROP TABLE %s", table),
		fmt.Sprintf("ALTER TABLE %s_new RENAME TO %s", table, table),
	}
	for _, s := range stmts {
		if _, e := tx.Exec(s); e != nil {
			return fmt.Errorf("rebuild %s: %w", table, e)
		}
	}
	if e := tx.Commit(); e != nil {
		return e
	}
	fmt.Printf("[DB] ✓ 已重建 %s 表并移除 %s 列\n", table, dropCol)
	return nil
}

// migrateAssistantMessages 将旧版 chat_messages 中 role='assistant' 的消息迁移到独立表 assistant_messages。
// 迁移完成后保留 chat_messages 中的原记录（兼容旧数据），新代码全部读写 assistant_messages。
func migrateAssistantMessages(d *sql.DB) error {
	// 检查 assistant_messages 是否已有数据（避免重复迁移）
	var cnt int
	if e := d.QueryRow("SELECT COUNT(*) FROM assistant_messages").Scan(&cnt); e != nil {
		return e
	}
	if cnt > 0 {
		return nil // 已迁移过
	}

	// 检查 chat_messages 中是否存在 assistant 消息需要迁移
	var assistantCnt int
	if e := d.QueryRow("SELECT COUNT(*) FROM chat_messages WHERE role = 'assistant'").Scan(&assistantCnt); e != nil {
		return e
	}
	if assistantCnt == 0 {
		return nil // 没有需要迁移的数据
	}

	// 将 chat_messages 中 role='assistant' 的消息迁移到 assistant_messages
	// parent_id 即为对应的用户消息 ID（只迁移有 parent_id 的，无 parent_id 的无法确定归属则跳过）
	_, e := d.Exec(`INSERT INTO assistant_messages (id, user_message_id, content, state, created_at, user_id)
		SELECT id, parent_id, content, state, created_at, COALESCE(user_id, 'default')
		FROM chat_messages
		WHERE role = 'assistant' AND parent_id IS NOT NULL AND parent_id > 0`)
	if e != nil {
		return e
	}

	fmt.Printf("[DB] ✓ 已迁移 %d 条 assistant 消息到 assistant_messages 表\n", assistantCnt)
	return nil
}

// migrateProjectProcessesID 检测 project_processes.id 是否为 TEXT 类型，
// 如果是则重建表（保留数据），使其匹配 INTEGER PRIMARY KEY AUTOINCREMENT。
func migrateProjectProcessesID(d *sql.DB) error {
	rows, e := d.Query("PRAGMA table_info(project_processes)")
	if e != nil {
		return nil // 表不存在，无需迁移
	}
	defer rows.Close()

	idType := ""
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if e := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); e != nil {
			return e
		}
		if name == "id" {
			idType = ctype
		}
	}
	if e := rows.Err(); e != nil {
		return e
	}

	// id 列已经是 INTEGER，无需迁移
	if idType != "TEXT" {
		return nil
	}

	// 重建表：旧 TEXT id → 新 INTEGER AUTOINCREMENT
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()

	stmts := []string{
		`CREATE TABLE project_processes_new (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			name        TEXT NOT NULL,
			command     TEXT NOT NULL,
			work_dir    TEXT NOT NULL DEFAULT '',
			description TEXT,
			pid         INTEGER,
			status      TEXT NOT NULL DEFAULT 'stopped',
			started_at  TEXT,
			stopped_at  TEXT,
			created_at  TEXT DEFAULT (datetime('now')),
			updated_at  TEXT DEFAULT (datetime('now'))
		)`,
		`INSERT INTO project_processes_new (name, command, work_dir, description, pid, status, started_at, stopped_at, created_at, updated_at)
			SELECT name, command, work_dir, description, pid, status, started_at, stopped_at, created_at, updated_at FROM project_processes`,
		`DROP TABLE project_processes`,
		`ALTER TABLE project_processes_new RENAME TO project_processes`,
		`CREATE INDEX IF NOT EXISTS idx_project_processes_status ON project_processes(status)`,
		`CREATE INDEX IF NOT EXISTS idx_project_processes_name ON project_processes(name)`,
	}
	for _, s := range stmts {
		if _, e := tx.Exec(s); e != nil {
			return fmt.Errorf("migrate project_processes: %w", e)
		}
	}
	return tx.Commit()
}

// migrateDbConnections 检测 db_connections 表是否需要迁移（id 为 TEXT 或缺少 schema_name 列），
// 如果需要则重建表（保留数据）。
func migrateDbConnections(d *sql.DB) error {
	rows, e := d.Query("PRAGMA table_info(db_connections)")
	if e != nil {
		return nil // 表不存在
	}
	defer rows.Close()

	idType := ""
	hasSchemaName := false
	hasSchema := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if e := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); e != nil {
			return e
		}
		if name == "id" {
			idType = ctype
		}
		if name == "schema_name" {
			hasSchemaName = true
		}
		if name == "schema" {
			hasSchema = true
		}
	}
	if e := rows.Err(); e != nil {
		return e
	}

	// 已是正确 schema，无需迁移
	if idType == "INTEGER" && hasSchemaName {
		return nil
	}

	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()

	stmts := []string{
		`CREATE TABLE db_connections_new (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			name        TEXT NOT NULL,
			type        TEXT NOT NULL,
			host        TEXT NOT NULL,
			port        INTEGER NOT NULL,
			username    TEXT NOT NULL DEFAULT '',
			password    TEXT NOT NULL DEFAULT '',
			database    TEXT NOT NULL DEFAULT '',
			schema_name TEXT NOT NULL DEFAULT '',
			description TEXT,
			created_at  TEXT DEFAULT (datetime('now')),
			updated_at  TEXT DEFAULT (datetime('now'))
		)`,
	}

	// 构造 INSERT 语句：旧表有 schema 列则映射到 schema_name，否则用默认值
	if hasSchema {
		stmts = append(stmts, `INSERT INTO db_connections_new (name, type, host, port, username, password, database, schema_name, description, created_at, updated_at)
			SELECT name, type, host, port, username, password, database, COALESCE(schema, ''), COALESCE(description, ''), created_at, updated_at FROM db_connections`)
	} else if hasSchemaName {
		stmts = append(stmts, `INSERT INTO db_connections_new (name, type, host, port, username, password, database, schema_name, description, created_at, updated_at)
			SELECT name, type, host, port, username, password, database, COALESCE(schema_name, ''), COALESCE(description, ''), created_at, updated_at FROM db_connections`)
	} else {
		stmts = append(stmts, `INSERT INTO db_connections_new (name, type, host, port, username, password, database, description, created_at, updated_at)
			SELECT name, type, host, port, username, password, database, COALESCE(description, ''), created_at, updated_at FROM db_connections`)
	}

	stmts = append(stmts,
		`DROP TABLE db_connections`,
		`ALTER TABLE db_connections_new RENAME TO db_connections`,
		`CREATE INDEX IF NOT EXISTS idx_db_connections_type ON db_connections(type)`,
		`CREATE INDEX IF NOT EXISTS idx_db_connections_name ON db_connections(name)`,
	)

	for _, s := range stmts {
		if _, e := tx.Exec(s); e != nil {
			return fmt.Errorf("migrate db_connections: %w", e)
		}
	}
	return tx.Commit()
}

// ensureColumn 检查表中是否存在某列，不存在则 ALTER TABLE ADD COLUMN。
func ensureColumn(d *sql.DB, table, column, colType string) error {
	rows, e := d.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if e != nil {
		return e
	}
	defer rows.Close()

	exists := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if e := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); e != nil {
			return e
		}
		if name == column {
			exists = true
		}
	}
	if e := rows.Err(); e != nil {
		return e
	}
	if exists {
		return nil
	}
	_, e = d.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, colType))
	return e
}

// migrateMessageQueue 迁移旧版 message_queue 表，补充缺失的列，删除废弃列
func migrateMessageQueue(d *sql.DB) error {
	// 补充缺失列
	cols := []struct{ name, typ string }{
		{"message_id", "INTEGER"},
		{"depends_on", "INTEGER"},
		{"evaluation", "TEXT NOT NULL DEFAULT ''"},
		{"updated_at", "TEXT DEFAULT (datetime('now'))"},
	}
	for _, c := range cols {
		if e := ensureColumn(d, "message_queue", c.name, c.typ); e != nil {
			return fmt.Errorf("migrate message_queue column %s: %w", c.name, e)
		}
	}
	// 将 message_queue.state 迁移到 chat_messages.state
	migrateStateToChatMessages(d)
	// 重建 message_queue 表以移除废弃列（task_id, text, state, session_id）
	return rebuildMessageQueueTable(d)
}

// migrateStateToChatMessages 将 message_queue 表的 state 数据同步到 chat_messages 表
func migrateStateToChatMessages(d *sql.DB) {
	// 确保 chat_messages 有 state 列
	ensureColumn(d, "chat_messages", "state", "TEXT NOT NULL DEFAULT 'done'")
	// 修正旧数据: completed → done
	d.Exec(`UPDATE chat_messages SET state = 'done' WHERE state = 'completed'`)
	// 检查 message_queue 是否有 state 列
	rows, e := d.Query("PRAGMA table_info(message_queue)")
	if e != nil {
		return
	}
	defer rows.Close()
	hasState := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk)
		if name == "state" {
			hasState = true
		}
	}
	if !hasState {
		return
	}
	// 将 message_queue 中每条记录的 state 同步到对应的 chat_messages
	d.Exec(`UPDATE chat_messages SET state = (
		SELECT mq.state FROM message_queue mq WHERE mq.message_id = chat_messages.id
	) WHERE id IN (SELECT message_id FROM message_queue WHERE message_id > 0)`)
}

// rebuildMessageQueueTable 重建 message_queue 表以移除废弃列
func rebuildMessageQueueTable(d *sql.DB) error {
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()

	// 先清理无效的外键引用，避免重建时 FOREIGN KEY 约束失败
	cleanStmts := []string{
		// 删除 message_id 无效的记录（无法关联到 chat_messages 的队列项无意义）
		`DELETE FROM message_queue WHERE message_id IS NULL OR message_id = 0 OR message_id NOT IN (SELECT id FROM chat_messages)`,
		// 将 depends_on 中无效的值设为 NULL
		`UPDATE message_queue SET depends_on = NULL WHERE depends_on IS NOT NULL AND depends_on NOT IN (SELECT id FROM chat_messages)`,
	}
	for _, s := range cleanStmts {
		if _, e := tx.Exec(s); e != nil {
			return fmt.Errorf("clean message_queue before rebuild: %w", e)
		}
	}

	stmts := []string{
		`CREATE TABLE message_queue_new (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id     TEXT NOT NULL DEFAULT 'default',
			message_id  INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
			attachments TEXT NOT NULL DEFAULT '[]',
			depends_on  INTEGER REFERENCES chat_messages(id) ON DELETE SET NULL,
			evaluation  TEXT NOT NULL DEFAULT '',
			sort_order  INTEGER NOT NULL DEFAULT 0,
			created_at  TEXT DEFAULT (datetime('now')),
			updated_at  TEXT DEFAULT (datetime('now'))
		)`,
		`INSERT INTO message_queue_new (id, user_id, message_id, attachments, depends_on, evaluation, sort_order, created_at, updated_at)
		 SELECT id, COALESCE(user_id, 'default'), message_id, COALESCE(attachments, '[]'), depends_on, COALESCE(evaluation, ''), sort_order, created_at, COALESCE(updated_at, datetime('now'))
		 FROM message_queue`,
		`DROP TABLE message_queue`,
		`ALTER TABLE message_queue_new RENAME TO message_queue`,
		`CREATE INDEX IF NOT EXISTS idx_message_queue_message ON message_queue(message_id)`,
		`CREATE INDEX IF NOT EXISTS idx_message_queue_depends ON message_queue(depends_on)`,
		`CREATE INDEX IF NOT EXISTS idx_message_queue_user ON message_queue(user_id, sort_order)`,
	}
	for _, s := range stmts {
		if _, e := tx.Exec(s); e != nil {
			return fmt.Errorf("rebuild message_queue: %w", e)
		}
	}
	return tx.Commit()
}

// rebuildExecutionLogsRemoveFK 检测 execution_logs.message_id 是否残留指向 chat_messages 的外键，
// 若存在则重建表去除该外键（助手消息已迁移到 assistant_messages，跨表外键会导致写入失败）。
func rebuildExecutionLogsRemoveFK(d *sql.DB) error {
	var sqlText string
	if e := d.QueryRow("SELECT sql FROM sqlite_master WHERE type='table' AND name='execution_logs'").Scan(&sqlText); e != nil {
		return nil // 表不存在（全新库由 schema 建），忽略
	}
	if !strings.Contains(sqlText, "REFERENCES chat_messages(id) ON DELETE CASCADE") {
		return nil // 无该外键，无需重建
	}
	fmt.Println("[DB] execution_logs.message_id 外键指向 chat_messages，重建表去除外键约束")
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	stmts := []string{
		`CREATE TABLE execution_logs_new (
		  id           INTEGER PRIMARY KEY AUTOINCREMENT,
		  message_id   INTEGER NOT NULL,
		  user_id      TEXT NOT NULL DEFAULT 'default',
		  event_type   TEXT NOT NULL,
		  round        INTEGER NOT NULL,
		  content      TEXT,
		  tool_name    TEXT,
		  tool_args    TEXT,
		  description  TEXT,
		  status       TEXT,
		  result       TEXT,
		  error        TEXT,
		  total_rounds INTEGER,
		  started_at   TEXT,
		  completed_at TEXT,
		  created_at   TEXT DEFAULT (datetime('now')),
		  result_stored    INTEGER DEFAULT 1,
		  result_summary   TEXT,
		  result_keywords  TEXT,
		  result_files     TEXT,
		  result_meta      TEXT
		)`,
		`INSERT INTO execution_logs_new (id, message_id, user_id, event_type, round, content, tool_name, tool_args, description, status, result, error, total_rounds, started_at, completed_at, created_at, result_stored, result_summary, result_keywords, result_files, result_meta)
		 SELECT id, message_id, user_id, event_type, round, content, tool_name, tool_args, description, status, result, error, total_rounds, started_at, completed_at, created_at, result_stored, result_summary, result_keywords, result_files, result_meta FROM execution_logs`,
		`DROP TABLE execution_logs`,
		`ALTER TABLE execution_logs_new RENAME TO execution_logs`,
		`CREATE INDEX IF NOT EXISTS idx_exec_logs_message ON execution_logs(message_id)`,
		`CREATE INDEX IF NOT EXISTS idx_exec_logs_user ON execution_logs(user_id)`,
	}
	for _, s := range stmts {
		if _, e := tx.Exec(s); e != nil {
			return fmt.Errorf("rebuild execution_logs: %w", e)
		}
	}
	if e := tx.Commit(); e != nil {
		return e
	}
	fmt.Println("[DB] ✓ 已重建 execution_logs 表并移除 message_id 外键约束")
	return nil
}

// initProjectTables creates project management tables (project_info / project_changes).
func initProjectTables(d *sql.DB) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS project_info (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT NOT NULL,
  code         TEXT NOT NULL DEFAULT '',
  path         TEXT,
  repo_url     TEXT,
  owner        TEXT,
  tech_stack   TEXT,
  status       TEXT NOT NULL DEFAULT 'active',
  description  TEXT,
  tags         TEXT,
  user_id      TEXT NOT NULL DEFAULT 'default',
  created_at   TEXT DEFAULT (datetime('now')),
  updated_at   TEXT DEFAULT (datetime('now'))
);
CREATE TABLE IF NOT EXISTS project_changes (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id    INTEGER NOT NULL REFERENCES project_info(id) ON DELETE CASCADE,
  change_type   TEXT NOT NULL DEFAULT 'feature',
  title         TEXT NOT NULL,
  description   TEXT,
  author        TEXT,
  impact        TEXT,
  version       TEXT,
  related_files TEXT,
  tags          TEXT,
  user_id       TEXT NOT NULL DEFAULT 'default',
  created_at    TEXT DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_project_info_name ON project_info(name);
CREATE INDEX IF NOT EXISTS idx_project_info_code ON project_info(code);
CREATE INDEX IF NOT EXISTS idx_project_info_status ON project_info(status);
CREATE INDEX IF NOT EXISTS idx_project_changes_project ON project_changes(project_id);
CREATE INDEX IF NOT EXISTS idx_project_changes_type ON project_changes(change_type);
CREATE INDEX IF NOT EXISTS idx_project_changes_created ON project_changes(created_at DESC);
`
	_, err := d.Exec(ddl)
	return err
}