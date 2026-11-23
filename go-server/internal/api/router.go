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

	// ── API 路由 ──
	mux.HandleFunc("/api/version", handleVersion)

	mux.HandleFunc("/api/files/tree", handleFileTree)
	mux.HandleFunc("/api/files/content", handleFileContent)

	mux.HandleFunc("/api/git/info", handleGitInfo)
	mux.HandleFunc("/api/git/history", handleGitHistory)
	mux.HandleFunc("/api/git/diff", handleGitDiff)
	mux.HandleFunc("/api/git/status", handleGitStatus)
	mux.HandleFunc("/api/git/commit", handleGitCommit)
	mux.HandleFunc("/api/git/config", handleGitConfig)
	mux.HandleFunc("/api/git/remote", handleGitRemote)
	mux.HandleFunc("/api/git/remote/", handleGitRemoteDelete)
	mux.HandleFunc("/api/git/pull", handleGitPull)
	mux.HandleFunc("/api/git/push", handleGitPush)
	mux.HandleFunc("/api/git/install", handleGitInstall)

	mux.HandleFunc("/api/ai/test-connection", handleTestConnection)
	mux.HandleFunc("/api/ai/chat/stream", handleChatStream)
	mux.HandleFunc("/api/ai/chat/live/", handleChatLive)
	mux.HandleFunc("/api/ai/chat/stop/", handleChatStop)

	mux.HandleFunc("/api/history", handleHistory)
	mux.HandleFunc("/api/history/", handleHistoryByID)

	mux.HandleFunc("/api/config/ai", handleAIConfig)
	mux.HandleFunc("/api/config/ai/providers", handleProviders)
	mux.HandleFunc("/api/config/ai/providers/", handleProviderByID)
	mux.HandleFunc("/api/config/ai/active", handleActiveProvider)
	mux.HandleFunc("/api/config/ai/options", handleAIOptions)
	mux.HandleFunc("/api/config/system", handleSystemConfig)

	// Embedding 配置
	mux.HandleFunc("/api/config/embedding", handleEmbeddingConfig)
	mux.HandleFunc("/api/config/embedding/test", handleEmbeddingTest)
	mux.HandleFunc("/api/config/embedding/download-model", handleEmbeddingDownloadModel)
	mux.HandleFunc("/api/config/embedding/download-status", handleEmbeddingDownloadStatus)

	mux.HandleFunc("/api/mailbox/list", handleMailboxList)
	mux.HandleFunc("/api/mailbox/broadcast", handleMailboxBroadcast)
	mux.HandleFunc("/api/mailbox/", handleMailboxBySession)

	mux.HandleFunc("/api/change-logs", handleChangeLogs)
	mux.HandleFunc("/api/change-logs/search", handleChangeLogSearch)
	mux.HandleFunc("/api/change-logs/stats", handleChangeLogStats)
	mux.HandleFunc("/api/change-logs/session/", handleChangeLogBySession)
	mux.HandleFunc("/api/change-logs/", handleChangeLogByID)

	mux.HandleFunc("/api/server", handleServers)
	mux.HandleFunc("/api/server/", handleServerByID)

	mux.HandleFunc("/api/tool-stats", handleToolStats)
	mux.HandleFunc("/api/tool-stats/summary", handleToolStatsSummary)
	mux.HandleFunc("/api/tool-stats/calls", handleToolStatsCalls)
	mux.HandleFunc("/api/tool-stats/failures/", handleToolStatsFailures)
	mux.HandleFunc("/api/tool-stats/session/", handleToolStatsSession)

	mux.HandleFunc("/api/processes", handleProcesses)
	mux.HandleFunc("/api/processes/", handleProcessByID)

	// 自主智能体运行日志
	mux.HandleFunc("/api/execution-logs", handleExecutionLogs)
	mux.HandleFunc("/api/execution-logs/stats", handleExecutionLogsStats)
	mux.HandleFunc("/api/execution-logs/options", handleExecutionLogsOptions)
	mux.HandleFunc("/api/execution-logs/", handleExecutionLogByID)

	// 进程运行日志
	mux.HandleFunc("/api/process-logs", handleProcessLogs)
	mux.HandleFunc("/api/process-logs/options", handleProcessLogOptions)
	mux.HandleFunc("/api/process-logs/clear", handleProcessLogClear)

	mux.HandleFunc("/api/databases", handleDatabases)
	mux.HandleFunc("/api/databases/", handleDatabaseByID)

	// MCP Server 管理
	mux.HandleFunc("/api/mcp/servers", handleMcpServers)
	mux.HandleFunc("/api/mcp/servers/test", handleMcpTestNew)
	mux.HandleFunc("/api/mcp/servers/reload", handleMcpReload)
	mux.HandleFunc("/api/mcp/servers/", handleMcpServerByID)
	mux.HandleFunc("/api/mcp/tools", handleMcpTools)

	// 消息队列
	mux.HandleFunc("/api/message-queue", handleMessageQueue)
	mux.HandleFunc("/api/message-queue/", handleMessageQueueItem)

	// 智能体任务管理（多任务并行、LLM 评估、Token 监控）
	mux.HandleFunc("/api/tasks", handleTasks)
	mux.HandleFunc("/api/tasks/", handleTaskRoutes)

	// ── 静态文件 + SPA 回退 ──
	mux.HandleFunc("/", handleStatic)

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

// pathTail 提取路径末尾段（用于 /api/xxx/{id}）
func pathTail(r *http.Request, prefix string) string {
	p := strings.TrimPrefix(r.URL.Path, prefix)
	return strings.Trim(p, "/")
}
