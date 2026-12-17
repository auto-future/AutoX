package dao

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/db"
)

// TestMain 统一初始化测试数据目录（db 包使用 sync.Once，连接只建一次，
// 因此所有测试必须共用同一个数据目录）
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "acm-dao-test-*")
	if err != nil {
		fmt.Printf("创建临时目录失败: %v\n", err)
		os.Exit(1)
	}

	os.Setenv("ACM_DATA_DIR", dir)
	config.Init()

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// resetLogs 清空会话与执行日志，保证测试间互不影响
func resetLogs(t *testing.T) {
	t.Helper()
	d, _ := db.Get()
	// 去 session：直接清空消息/队列/日志表，保证测试间互不影响
	_, _ = d.Exec(`DELETE FROM message_queue`)
	_, _ = d.Exec(`DELETE FROM tool_call_stats`)
	_, _ = d.Exec(`DELETE FROM execution_logs`)
	_, _ = d.Exec(`DELETE FROM message_attachments`)
	_, _ = d.Exec(`DELETE FROM assistant_messages`)
	_, _ = d.Exec(`DELETE FROM chat_messages`)
}

// seedLogs 写入若干执行日志
func seedLogs(t *testing.T) {
	t.Helper()
	// execution_logs.message_id 有外键约束，必须先创建真实消息
	msgContent := "测试消息"
	msgID, err := CreateMessage("sess-test", "user", &msgContent)
	if err != nil {
		t.Fatalf("创建消息失败: %v", err)
	}
	logs := []ExecutionLogParams{
		{MessageID: msgID, EventType: "think", Round: 1, Content: "我要先读取 chat.go 文件了解结构"},
		{MessageID: msgID, EventType: "action", Round: 1, ToolName: "executeTool", ToolArgs: `{"mcp_tool_name":"read_file","mcp_inputs":{"path":"internal/service/chat.go"}}`},
		{MessageID: msgID, EventType: "observation", Round: 1, ToolName: "executeTool", Result: "package service func agentLoop"},
		{MessageID: msgID, EventType: "think", Round: 2, Content: "现在执行命令编译项目"},
		{MessageID: msgID, EventType: "action", Round: 2, ToolName: "executeTool", ToolArgs: `{"mcp_tool_name":"execute_command","mcp_inputs":{"command":"go build ./..."}}`},
		{MessageID: msgID, EventType: "observation", Round: 2, ToolName: "executeTool", Result: "编译成功，无错误输出"},
		{MessageID: msgID, EventType: "think", Round: 3, Content: "搜索数据库相关的代码"},
		{MessageID: msgID, EventType: "observation", Round: 3, ToolName: "searchMemory", Result: "找到 3 条相关代码 dao/session.go 中的 SearchExecutionLogs"},
	}
	for _, l := range logs {
		if _, err := CreateExecutionLog(l); err != nil {
			t.Fatalf("写入执行日志失败: %v", err)
		}
	}
}

// TestSearchExecutionLogsBySession 验证按会话语义检索步骤
func TestSearchExecutionLogsBySession(t *testing.T) {
	resetLogs(t)
	seedLogs(t)

	// 1. 中文查询命中
	hits, err := SearchExecutionLogsBySession("读取 chat.go", 8, 0, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("中文查询「读取 chat.go」应命中至少 1 条")
	}
	if hits[0].Score <= 0 {
		t.Errorf("命中项分数应 > 0，实际 %d", hits[0].Score)
	}
	t.Logf("中文查询命中 %d 条，Top1: [%s] 第%d轮 score=%d", len(hits), hits[0].EventType, hits[0].Round, hits[0].Score)

	// 2. 英文/命令查询命中
	hits2, err := SearchExecutionLogsBySession("go build", 8, 0, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(hits2) == 0 {
		t.Fatal("查询「go build」应命中至少 1 条")
	}
	t.Logf("命令查询命中 %d 条，Top1: [%s] 第%d轮", len(hits2), hits2[0].EventType, hits2[0].Round)

	// 3. roundTo 过滤
	hits3, err := SearchExecutionLogsBySession("读取", 8, 1, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	for _, h := range hits3 {
		if h.Round > 1 {
			t.Errorf("roundTo=1 时不应返回第 %d 轮的步骤", h.Round)
		}
	}
	t.Logf("roundTo=1 命中 %d 条（全部 <= 第1轮）", len(hits3))

	// 4. 去 session 后按用户维度检索：传入其他会话 ID 仍可命中（同属 default 用户）
	hits4, err := SearchExecutionLogsBySession("读取 chat.go", 8, 0, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(hits4) == 0 {
		t.Errorf("去 session 后按用户维度检索，其他会话 ID 下仍应命中本用户步骤")
	}

	// 5. 去 session 后统一检索：此函数不再接受 sessionID 参数
	_ = hits4
}

// TestSplitKeywords 验证关键词切分（含中文 bigram）
func TestSplitKeywords(t *testing.T) {
	cases := []string{"读取 chat.go 的结果", "之前执行过的命令", "go build ./..."}
	for _, q := range cases {
		got := SplitKeywords(q)
		if len(got) == 0 {
			t.Errorf("查询 %q 切分结果为空", q)
			continue
		}
		t.Logf("查询 %q -> %v", q, got)
	}

	// 中文 bigram 验证
	kws := SplitKeywords("读取文件")
	found := false
	for _, k := range kws {
		if k == "读取" || k == "文件" {
			found = true
		}
	}
	if !found {
		t.Errorf("中文 bigram 切分失败，得到 %v", kws)
	}
}

// TestSearchExecutionLogsBySessionNoMatch 无命中时返回最近步骤
func TestSearchExecutionLogsBySessionNoMatch(t *testing.T) {
	resetLogs(t)
	seedLogs(t)

	// 无关键词命中且未指定 roundTo -> 返回最近步骤
	hits, err := SearchExecutionLogsBySession("zzzz不存在的关键词zzzz", 3, 0, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(hits) != 3 {
		t.Errorf("无命中时应返回最近 3 条，实际 %d 条", len(hits))
	}
	if len(hits) > 1 && hits[0].ID < hits[1].ID {
		t.Errorf("无命中时应按最近优先（id 降序），实际 %d, %d", hits[0].ID, hits[1].ID)
	}

	// 无命中且指定 roundTo -> 返回空（精确检索）
	hits2, err := SearchExecutionLogsBySession("zzzz不存在的关键词zzzz", 3, 2, 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(hits2) != 0 {
		t.Errorf("指定 roundTo 且无命中时应返回空，实际 %d 条", len(hits2))
	}
}

// TestDBPath 确保测试数据目录生效
func TestDBPath(t *testing.T) {
	want := filepath.Join(config.DataDir, "app.db")
	if got := config.DBPath(); got != want {
		t.Errorf("DBPath = %q, want %q", got, want)
	}
}