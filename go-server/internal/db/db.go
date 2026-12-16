// Package db 提供 SQLite 数据库初始化与连接管理。
//
// 使用纯 Go 驱动 modernc.org/sqlite（无 CGO），保证 Windows / Linux 交叉编译。
package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"

	"github.com/AutoX/go-server/internal/config"
)

var (
	once sync.Once
	conn *sql.DB
	err  error
)

// Get 返回数据库单例（首次调用时初始化表结构）。
func Get() (*sql.DB, error) {
	once.Do(func() {
		conn, err = open()
	})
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

-- 对话历史会话表
CREATE TABLE IF NOT EXISTS chat_sessions (
  id         TEXT PRIMARY KEY,
  created_at TEXT DEFAULT (datetime('now')),
  updated_at TEXT DEFAULT (datetime('now'))
);

-- 对话消息主表
CREATE TABLE IF NOT EXISTS chat_messages (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
  role       TEXT NOT NULL,
  content    TEXT,
  state      TEXT NOT NULL DEFAULT 'done',
  parent_id  INTEGER REFERENCES chat_messages(id) ON DELETE SET NULL,  -- 助手消息关联的用户消息 ID
  project    TEXT,  -- 该用户输入实际所属项目/归属
  remark     TEXT,  -- 用户输入备注
  created_at TEXT DEFAULT (datetime('now'))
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
  session_id   TEXT REFERENCES chat_sessions(id) ON DELETE CASCADE,
  message_id   INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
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
  session_id       TEXT,
  message_id       INTEGER,
  execution_log_id INTEGER,
  operator         TEXT DEFAULT 'ai',
  operator_name    TEXT,
  created_at       TEXT DEFAULT (datetime('now')),
  FOREIGN KEY (session_id) REFERENCES chat_sessions(id) ON DELETE SET NULL,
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
  session_id  TEXT,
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
  session_id    TEXT,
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
  session_id  TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
  message_id  INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
  attachments TEXT NOT NULL DEFAULT '[]',
  depends_on  INTEGER REFERENCES chat_messages(id) ON DELETE SET NULL,
  evaluation  TEXT NOT NULL DEFAULT '',
  sort_order  INTEGER NOT NULL DEFAULT 0,
  created_at  TEXT DEFAULT (datetime('now')),
  updated_at  TEXT DEFAULT (datetime('now'))
);


CREATE INDEX IF NOT EXISTS idx_messages_session ON chat_messages(session_id);
CREATE INDEX IF NOT EXISTS idx_attachments_message ON message_attachments(message_id);
CREATE INDEX IF NOT EXISTS idx_exec_logs_session ON execution_logs(session_id);
CREATE INDEX IF NOT EXISTS idx_exec_logs_message ON execution_logs(message_id);
CREATE INDEX IF NOT EXISTS idx_project_processes_status ON project_processes(status);
CREATE INDEX IF NOT EXISTS idx_project_processes_name ON project_processes(name);
CREATE INDEX IF NOT EXISTS idx_db_connections_type ON db_connections(type);
CREATE INDEX IF NOT EXISTS idx_db_connections_name ON db_connections(name);

CREATE INDEX IF NOT EXISTS idx_change_logs_file ON change_logs(file_path);
CREATE INDEX IF NOT EXISTS idx_change_logs_type ON change_logs(file_type);
CREATE INDEX IF NOT EXISTS idx_change_logs_session ON change_logs(session_id);
CREATE INDEX IF NOT EXISTS idx_change_logs_created ON change_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ssh_executions_server ON ssh_executions(server_id);
CREATE INDEX IF NOT EXISTS idx_ssh_executions_session ON ssh_executions(session_id);
CREATE INDEX IF NOT EXISTS idx_tool_call_stats_tool ON tool_call_stats(tool_name);
CREATE INDEX IF NOT EXISTS idx_tool_call_stats_created ON tool_call_stats(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_mcp_servers_enabled ON mcp_servers(enabled);
CREATE INDEX IF NOT EXISTS idx_message_queue_session ON message_queue(session_id, sort_order);
`

func initTables(d *sql.DB) error {
	if _, e := d.Exec(schema); e != nil {
		return e
	}
	// 迁移（session 去除）：为所有原 session 维度的表补充 user_id 列，回填默认用户 'default'。
	// 后续业务代码全部改为 user_id 维度，session_id 仅作为历史兼容列保留（不再被引用）。
	for _, t := range []struct{ table, col string }{
		{"chat_messages", "user_id"},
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
	for _, t := range []string{"chat_messages", "execution_logs", "change_logs", "ssh_executions", "message_queue", "tool_call_stats"} {
		if _, e := d.Exec("UPDATE " + t + " SET user_id = 'default' WHERE user_id IS NULL OR user_id = ''"); e != nil {
			return e
		}
	}
	// 迁移：旧库的 execution_logs 可能缺少 description 列，补上。
	if e := ensureColumn(d, "execution_logs", "description", "TEXT"); e != nil {
		return e
	}
	// 迁移：tool_result 元信息列（LLM 识别后的结构化结果 + 原始结果存储标记）
	// result_stored:  原始工具结果是否已落库（1=已存储可检索 / 0=仅保留摘要，需重新读取）
	// result_summary: LLM 识别后的结果摘要（stored=0 时唯一可检索内容）
	// result_keywords: 关键词 JSON 数组
	// result_files:   涉及文件 JSON 数组 [{path,fileType,operation}]
	// result_meta:    其它元信息 JSON {status,hasFiles,fileTypes,operation,rawSize,truncated}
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
	d.Exec("CREATE INDEX IF NOT EXISTS idx_chat_messages_state ON chat_messages(state)")
	d.Exec("CREATE INDEX IF NOT EXISTS idx_chat_messages_parent ON chat_messages(parent_id)")
	// 迁移：chat_messages 添加 parent_id 列（助手消息关联的用户消息 ID）
	ensureColumn(d, "chat_messages", "parent_id", "INTEGER REFERENCES chat_messages(id) ON DELETE SET NULL")
	// 迁移：chat_messages 添加 project/remark 列（用户输入的评估归属与备注，持久化）
	ensureColumn(d, "chat_messages", "project", "TEXT")
	ensureColumn(d, "chat_messages", "remark", "TEXT")
	// 迁移：ai_providers 添加模型计价列（每百万 token 单价，0 表示未配置、不计费）
	ensureColumn(d, "ai_providers", "input_price", "REAL DEFAULT 0")
	ensureColumn(d, "ai_providers", "output_price", "REAL DEFAULT 0")
	// 迁移：删除已废弃的 task_records 和 token_stats 表
	d.Exec("DROP TABLE IF EXISTS token_stats")
	d.Exec("DROP TABLE IF EXISTS task_records")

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
	// 重建 message_queue 表以移除废弃列（task_id, text, state）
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
			session_id  TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
			message_id  INTEGER NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
			attachments TEXT NOT NULL DEFAULT '[]',
			depends_on  INTEGER REFERENCES chat_messages(id) ON DELETE SET NULL,
			evaluation  TEXT NOT NULL DEFAULT '',
			sort_order  INTEGER NOT NULL DEFAULT 0,
			created_at  TEXT DEFAULT (datetime('now')),
			updated_at  TEXT DEFAULT (datetime('now'))
		)`,
		`INSERT INTO message_queue_new (id, session_id, message_id, attachments, depends_on, evaluation, sort_order, created_at, updated_at)
		 SELECT id, session_id, message_id, COALESCE(attachments, '[]'), depends_on, COALESCE(evaluation, ''), sort_order, created_at, COALESCE(updated_at, datetime('now'))
		 FROM message_queue`,
		`DROP TABLE message_queue`,
		`ALTER TABLE message_queue_new RENAME TO message_queue`,
		`CREATE INDEX IF NOT EXISTS idx_message_queue_session ON message_queue(session_id, sort_order)`,
		`CREATE INDEX IF NOT EXISTS idx_message_queue_message ON message_queue(message_id)`,
		`CREATE INDEX IF NOT EXISTS idx_message_queue_depends ON message_queue(depends_on)`,
	}
	for _, s := range stmts {
		if _, e := tx.Exec(s); e != nil {
			return fmt.Errorf("rebuild message_queue: %w", e)
		}
	}
	return tx.Commit()
}