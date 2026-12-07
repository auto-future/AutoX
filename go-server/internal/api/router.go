// Package api 提供 HTTP 路由与请求处理。
package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/config"
)

// Router 构建完整的 HTTP 路由
func Router() http.Handler {
	mux := http.NewServeMux()

	// ── API 路由（Go 1.22+ 方法路由 + 路径参数）──
	mux.HandleFunc("GET /api/version", handleVersion)

	mux.HandleFunc("GET /api/files/tree", handleFileTree)
	mux.HandleFunc("GET /api/files/content", handleFileContentGet)
	mux.HandleFunc("PUT /api/files/content", handleFileContentPut)
	mux.HandleFunc("POST /api/files/delete", handleFileDelete)
	mux.HandleFunc("POST /api/files/copy", handleFileCopy)
	mux.HandleFunc("POST /api/files/move", handleFileMove)
	mux.HandleFunc("POST /api/files/rename", handleFileRename)
	mux.HandleFunc("POST /api/files/mkdir", handleFileMkdir)

	mux.HandleFunc("GET /api/git/info", handleGitInfo)
	mux.HandleFunc("GET /api/git/history", handleGitHistory)
	mux.HandleFunc("GET /api/git/diff", handleGitDiff)
	mux.HandleFunc("GET /api/git/status", handleGitStatus)
	mux.HandleFunc("POST /api/git/commit", handleGitCommit)
	mux.HandleFunc("POST /api/git/config", handleGitConfig)
	mux.HandleFunc("POST /api/git/remote", handleGitRemote)
	mux.HandleFunc("DELETE /api/git/remote/{name}", handleGitRemoteDelete)
	mux.HandleFunc("POST /api/git/pull", handleGitPull)
	mux.HandleFunc("POST /api/git/push", handleGitPush)
	mux.HandleFunc("POST /api/git/install", handleGitInstall)

	mux.HandleFunc("POST /api/ai/test-connection", handleTestConnection)
	mux.HandleFunc("POST /api/ai/chat/stream", handleChatStream)
	mux.HandleFunc("GET /api/ai/chat/live/{sessionId}", handleChatLive)
	mux.HandleFunc("POST /api/ai/chat/stop/{sessionId}", handleChatStop)

	mux.HandleFunc("GET /api/history", handleHistoryList)
	mux.HandleFunc("POST /api/history", handleHistorySave)
	mux.HandleFunc("DELETE /api/history", handleHistoryClear)
	mux.HandleFunc("GET /api/history/{id}", handleHistoryGet)
	mux.HandleFunc("DELETE /api/history/{id}", handleHistoryDelete)
	mux.HandleFunc("GET /api/history/{id}/logs", handleHistoryLogs)
	mux.HandleFunc("GET /api/history/{id}/final-texts", handleHistoryFinalTexts)
	mux.HandleFunc("DELETE /api/history/{id}/messages/{messageId}", handleHistoryDeleteMessage)

	mux.HandleFunc("GET /api/config/ai", handleAIConfigGet)
	mux.HandleFunc("PUT /api/config/ai", handleAIConfigPut)
	mux.HandleFunc("GET /api/config/ai/providers", handleProvidersList)
	mux.HandleFunc("POST /api/config/ai/providers", handleProvidersCreate)
	mux.HandleFunc("PUT /api/config/ai/providers/{id}", handleProviderUpdate)
	mux.HandleFunc("DELETE /api/config/ai/providers/{id}", handleProviderDelete)
	mux.HandleFunc("POST /api/config/ai/active", handleActiveProvider)
	mux.HandleFunc("POST /api/config/ai/options", handleAIOptions)
	mux.HandleFunc("GET /api/config/system", handleSystemConfigGet)
	mux.HandleFunc("PUT /api/config/system", handleSystemConfigPut)

	// Embedding 配置
	mux.HandleFunc("GET /api/config/embedding", handleEmbeddingConfigGet)
	mux.HandleFunc("PUT /api/config/embedding", handleEmbeddingConfigPut)
	mux.HandleFunc("POST /api/config/embedding/test", handleEmbeddingTest)
	mux.HandleFunc("POST /api/config/embedding/download-model", handleEmbeddingDownloadModel)
	mux.HandleFunc("GET /api/config/embedding/download-status", handleEmbeddingDownloadStatus)

	mux.HandleFunc("GET /api/mailbox/list", handleMailboxList)
	mux.HandleFunc("POST /api/mailbox/broadcast", handleMailboxBroadcast)
	mux.HandleFunc("GET /api/mailbox/{sessionID}", handleMailboxGet)
	mux.HandleFunc("POST /api/mailbox/{sessionID}/send", handleMailboxSend)

	mux.HandleFunc("GET /api/change-logs", handleChangeLogsList)
	mux.HandleFunc("DELETE /api/change-logs", handleChangeLogsClear)
	mux.HandleFunc("GET /api/change-logs/search", handleChangeLogSearch)
	mux.HandleFunc("GET /api/change-logs/stats", handleChangeLogStats)
	mux.HandleFunc("GET /api/change-logs/session/{sessionId}", handleChangeLogBySession)
	mux.HandleFunc("GET /api/change-logs/{id}", handleChangeLogGet)
	mux.HandleFunc("DELETE /api/change-logs/{id}", handleChangeLogDelete)

	mux.HandleFunc("GET /api/server", handleServersList)
	mux.HandleFunc("POST /api/server", handleServersCreate)
	mux.HandleFunc("GET /api/server/session/{sessionId}/executions", handleServerSessionExecutions)
	mux.HandleFunc("GET /api/server/{id}", handleServerGet)
	mux.HandleFunc("PUT /api/server/{id}", handleServerUpdate)
	mux.HandleFunc("DELETE /api/server/{id}", handleServerDelete)
	mux.HandleFunc("POST /api/server/{id}/test", handleServerTest)
	mux.HandleFunc("POST /api/server/{id}/execute", handleServerExecute)
	mux.HandleFunc("GET /api/server/{id}/terminal", handleServerTerminalRoute)
	mux.HandleFunc("GET /api/server/{id}/executions", handleServerExecutions)

	mux.HandleFunc("DELETE /api/tool-stats", handleToolStatsClear)
	mux.HandleFunc("GET /api/tool-stats/summary", handleToolStatsSummary)
	mux.HandleFunc("GET /api/tool-stats/calls", handleToolStatsCalls)
	mux.HandleFunc("GET /api/tool-stats/failures/{toolName}", handleToolStatsFailures)
	mux.HandleFunc("GET /api/tool-stats/session/{sessionID}", handleToolStatsSession)

	mux.HandleFunc("GET /api/processes", handleProcessesList)
	mux.HandleFunc("POST /api/processes", handleProcessesCreate)
	mux.HandleFunc("PUT /api/processes/{id}", handleProcessUpdate)
	mux.HandleFunc("DELETE /api/processes/{id}", handleProcessDelete)
	mux.HandleFunc("POST /api/processes/{id}/start", handleProcessStart)
	mux.HandleFunc("POST /api/processes/{id}/stop", handleProcessStop)
	mux.HandleFunc("GET /api/processes/{id}/logs", handleProcessLogsByID)

	// 自主智能体运行日志
	mux.HandleFunc("GET /api/execution-logs", handleExecutionLogs)
	mux.HandleFunc("GET /api/execution-logs/stats", handleExecutionLogsStats)
	mux.HandleFunc("GET /api/execution-logs/options", handleExecutionLogsOptions)
	mux.HandleFunc("GET /api/execution-logs/{id}", handleExecutionLogByID)

	// 进程运行日志
	mux.HandleFunc("GET /api/process-logs", handleProcessLogs)
	mux.HandleFunc("GET /api/process-logs/options", handleProcessLogOptions)
	mux.HandleFunc("POST /api/process-logs/clear", handleProcessLogClear)

	mux.HandleFunc("GET /api/databases", handleDatabasesList)
	mux.HandleFunc("POST /api/databases", handleDatabasesCreate)
	mux.HandleFunc("POST /api/databases/test", handleDatabaseTestNew)
	mux.HandleFunc("PUT /api/databases/{id}", handleDatabaseUpdate)
	mux.HandleFunc("DELETE /api/databases/{id}", handleDatabaseDelete)
	mux.HandleFunc("POST /api/databases/{id}/test", handleDatabaseTest)
	mux.HandleFunc("POST /api/databases/{id}/query", handleDatabaseQuery)

	// MCP Server 管理
	mux.HandleFunc("GET /api/mcp/servers", handleMcpServersList)
	mux.HandleFunc("POST /api/mcp/servers", handleMcpServersCreate)
	mux.HandleFunc("POST /api/mcp/servers/test", handleMcpTestNew)
	mux.HandleFunc("POST /api/mcp/servers/reload", handleMcpReload)
	mux.HandleFunc("PUT /api/mcp/servers/{id}", handleMcpServerUpdate)
	mux.HandleFunc("DELETE /api/mcp/servers/{id}", handleMcpServerDelete)
	mux.HandleFunc("POST /api/mcp/servers/{id}/test", handleMcpServerTestRoute)
	mux.HandleFunc("GET /api/mcp/tools", handleMcpTools)

	// 消息队列
	mux.HandleFunc("GET /api/message-queue", handleMessageQueueList)
	mux.HandleFunc("POST /api/message-queue", handleMessageQueueCreate)
	mux.HandleFunc("DELETE /api/message-queue", handleMessageQueueClear)
	mux.HandleFunc("GET /api/message-queue/events/{sessionID}", handleQueueEvents)
	mux.HandleFunc("DELETE /api/message-queue/{id}", handleMessageQueueDelete)

	// 智能体任务管理（多任务并行、LLM 评估、Token 监控）
	mux.HandleFunc("GET /api/tasks", handleTasks)
	mux.HandleFunc("GET /api/tasks/{messageID}", handleTaskGet)
	mux.HandleFunc("DELETE /api/tasks/{messageID}", handleTaskDelete)
	mux.HandleFunc("GET /api/tasks/{messageID}/live", handleTaskLive)

	// ── 静态文件 + SPA 回退 ──
	mux.HandleFunc("GET /", handleStatic)

	return withMiddleware(mux)
}

// ======================== 中间件 ========================

func withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// CORS
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)

		ms := time.Since(start).Milliseconds()
		color := "\x1b[32m"
		if sw.status >= 400 {
			color = "\x1b[31m"
		} else if sw.status >= 300 {
			color = "\x1b[33m"
		}
		log.Printf("  %s %s %s%d\x1b[0m %dms", r.Method, r.URL.Path, color, sw.status, ms)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	// 未显式调用 WriteHeader 时，隐式状态码为 200
	if !w.wroteHeader {
		w.wroteHeader = true
	}
	return w.ResponseWriter.Write(b)
}

// Flush 转发到底层 ResponseWriter 的 Flush。
// 【关键】若不实现该方法，SSE 流式接口中的 w.(http.Flusher) 断言会失败，
// 导致 /api/ai/chat/stream 直接返回「服务器不支持流式响应」。
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap 供 http.ResponseController 逐层解包使用（Go 1.20+）。
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Hijack 实现 http.Hijacker，使 WebSocket 升级（gorilla/websocket）能够
// 穿透中间件包装器获取底层 TCP 连接。
func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := w.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, fmt.Errorf("underlying ResponseWriter does not support Hijack")
}

// ======================== 静态文件 ========================

func handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	// 1) 磁盘上的前端产物优先（开发 / 服务端部署场景）
	if config.FrontendDistExists() {
		serveFromDisk(w, r)
		return
	}

	// 2) 回退到内嵌资源（桌面版单 exe 场景）
	if config.HasEmbeddedFrontend() {
		serveFromEmbedded(w, r)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"message": "前端未构建。请执行 cd frontend && npm run build，或将 dist 目录放到 " + config.FrontendDist(),
	})
}

// serveFromDisk 从磁盘目录提供静态文件，未命中时回退 index.html（SPA 路由）。
func serveFromDisk(w http.ResponseWriter, r *http.Request) {
	dist := config.FrontendDist()
	cleanPath := strings.TrimPrefix(filepath.Clean(r.URL.Path), string(filepath.Separator))
	if cleanPath == "" || cleanPath == "." {
		cleanPath = "index.html"
	}
	full := filepath.Join(dist, cleanPath)

	// 防止路径穿越
	if !strings.HasPrefix(full, dist) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}

	if info, err := os.Stat(full); err == nil && !info.IsDir() {
		http.ServeFile(w, r, full)
		return
	}

	// SPA 回退
	http.ServeFile(w, r, filepath.Join(dist, "index.html"))
}

// serveFromEmbedded 从内嵌 FS 提供静态文件，未命中时回退 index.html（SPA 路由）。
func serveFromEmbedded(w http.ResponseWriter, r *http.Request) {
	efs := config.EmbeddedFS
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}

	if info, err := fs.Stat(efs, name); err == nil && !info.IsDir() {
		serveEmbeddedFile(w, r, name, info)
		return
	}

	// SPA 回退
	info, err := fs.Stat(efs, "index.html")
	if err != nil {
		writeError(w, http.StatusNotFound, "index.html not found in embedded assets")
		return
	}
	serveEmbeddedFile(w, r, "index.html", info)
}

func serveEmbeddedFile(w http.ResponseWriter, r *http.Request, name string, info fs.FileInfo) {
	f, err := config.EmbeddedFS.Open(name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "open embedded asset failed: "+err.Error())
		return
	}
	defer f.Close()

	// 静态资源带 hash 文件名，可长缓存；index.html 不缓存
	if name == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}

	// embed.FS 返回的文件实现了 io.ReadSeeker，可直接交给 ServeContent（支持 Range 请求）
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, name, info.ModTime(), rs)
		return
	}

	// 兜底：手动设置 Content-Type 后整体写出
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

// ======================== 响应辅助 ========================

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("[API] 序列化响应失败: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func writeOK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, data)
}

// readJSON 解析请求体 JSON
func readJSON(r *http.Request, target any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 32*1024*1024))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, target)
}

// queryStr 读取查询参数
func queryStr(r *http.Request, key string) string {
	return r.URL.Query().Get(key)
}

// queryInt 读取整型查询参数
func queryInt(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	var n int
	if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
		return def
	}
	return n
}
