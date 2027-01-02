// Package service 提供 MCP 客户端连接池管理。
// 使用官方 github.com/modelcontextprotocol/go-sdk 连接外部 MCP Server，
// 实现工具发现与远程调用。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== MCP 客户端连接池 ========================

// mcpSessionEntry 单个 MCP Server 的连接条目
type mcpSessionEntry struct {
	server  dao.McpServer
	client  *mcp.Client
	session *mcp.ClientSession
	tools   []*mcp.Tool // 缓存该 server 提供的工具列表
}

// McpPool 管理到所有已注册 MCP Server 的连接
type McpPool struct {
	mu       sync.RWMutex
	sessions map[string]*mcpSessionEntry // serverID → entry

	// 本地内置工具清单（由 tools 包在启动时注入）。
	// 用于工具发现降级：本地 MCP Server 不可用时，工具列表依然完整。
	localTools []McpToolInfo

	// 工具语义向量缓存（懒加载，工具列表变更时失效）
	embeddingMu    sync.Mutex
	toolEmbeddings []ToolEmbedding // 主模型缓存（name+description）
	toolsSignature string          // 工具列表指纹，变更时失效
}

var mcpPool = &McpPool{
	sessions: make(map[string]*mcpSessionEntry),
}

// McpGetPool 返回全局 MCP 连接池单例
func McpGetPool() *McpPool { return mcpPool }

// RegisterLocalSession 注册本地 MCP Server 的 session（内置工具）。
// groupID 为分组标识（如 "filesystem", "shell"），serverID 为 "builtin-{group}"。
func (p *McpPool) RegisterLocalSession(session *mcp.ClientSession, groupID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	toolsResult, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		return fmt.Errorf("获取本地工具列表失败: %w", err)
	}

	p.mu.Lock()
	serverID := "builtin-" + groupID
	p.sessions[serverID] = &mcpSessionEntry{
		server: dao.McpServer{
			ID:        serverID,
			Name:      groupID,
			Transport: "memory",
			URL:       "local",
			Enabled:   true,
		},
		session: session,
		tools:   toolsResult.Tools,
	}
	p.mu.Unlock()
	p.invalidateToolEmbeddings()
	log.Printf("[MCP] 注册本地 Server [%s]: %d 个工具", groupID, len(toolsResult.Tools))
	return nil
}

// Reload 从数据库加载所有已启用的 MCP Server，建立/刷新连接。
// RegisterLocalTools 注入本地内置工具清单（启动时由 tools 包提供）。
//
// 该清单不依赖任何 MCP 连接，用于「工具发现降级」：当本地 MCP Server
// 启动失败或通信异常时，ListAllTools 仍能返回完整的内置工具列表。
func (p *McpPool) RegisterLocalTools(tools []McpToolInfo) {
	p.mu.Lock()
	p.localTools = tools
	p.mu.Unlock()
	p.invalidateToolEmbeddings()
	log.Printf("[MCP] 已注入本地工具清单: %d 个（不依赖 MCP 连接）", len(tools))
}
// 已在连接池中的 server 如配置无变化则复用，否则重连。
func (p *McpPool) Reload() error {
	servers, err := dao.ListEnabledMcpServers()
	if err != nil {
		return fmt.Errorf("读取 MCP Server 列表失败: %w", err)
	}

	activeIDs := make(map[string]bool)
	for _, s := range servers {
		activeIDs[s.ID] = true
	}

	p.mu.Lock()
	changed := false

	// 关闭已禁用/已删除的 server 连接（保留 builtin-* 本地 Server）
	for id, entry := range p.sessions {
		if strings.HasPrefix(id, "builtin-") {
			continue // 本地内置 Server 不参与清理
		}
		if !activeIDs[id] {
			log.Printf("[MCP] 关闭已移除的 Server: %s (%s)", entry.server.Name, id)
			_ = entry.session.Close()
			delete(p.sessions, id)
			changed = true
		}
	}

	// 连接新增的 server
	for _, s := range servers {
		if _, exists := p.sessions[s.ID]; exists {
			continue // 已连接，复用
		}
		entry, cerr := connectToServer(s)
		if cerr != nil {
			log.Printf("[MCP] 连接 Server %s (%s) 失败: %v", s.Name, s.URL, cerr)
			continue
		}
		p.sessions[s.ID] = entry
		changed = true
		log.Printf("[MCP] 已连接 Server: %s (%s), %d 个工具", s.Name, s.URL, len(entry.tools))
	}
	p.mu.Unlock()

	if changed {
		p.invalidateToolEmbeddings()
	}
	return nil
}

// ConnectOne 连接单个 MCP Server（注册/编辑后即时生效）
func (p *McpPool) ConnectOne(s dao.McpServer) error {
	p.mu.Lock()
	// 关闭旧连接
	if old, exists := p.sessions[s.ID]; exists {
		_ = old.session.Close()
		delete(p.sessions, s.ID)
	}
	if !s.Enabled {
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()

	entry, err := connectToServer(s)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.sessions[s.ID] = entry
	p.mu.Unlock()
	p.invalidateToolEmbeddings()
	log.Printf("[MCP] 已连接 Server: %s (%s), %d 个工具", s.Name, s.URL, len(entry.tools))
	return nil
}

// Disconnect 断开指定 Server 的连接
func (p *McpPool) Disconnect(id string) {
	p.mu.Lock()
	_, ok := p.sessions[id]
	if ok {
		_ = p.sessions[id].session.Close()
		delete(p.sessions, id)
	}
	p.mu.Unlock()
	if ok {
		p.invalidateToolEmbeddings()
		log.Printf("[MCP] 已断开 Server: %s", id)
	}
}

// CallTool 在所有已连接的 MCP Server 中查找并调用指定工具。
// 返回 (结果内容消息, serverName, error)。
//
// 结果按内容消息返回（ToolOutput）：文本与 image 内容都保留，
// 由上层按内容类型组装 message，不再在此处把图片压成一句占位文本。
func (p *McpPool) CallTool(ctx context.Context, toolName string, args map[string]any) (ToolOutput, string, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	for _, entry := range p.sessions {
		if !p.hasTool(entry, toolName) {
			continue
		}
		result, err := entry.session.CallTool(ctx, &mcp.CallToolParams{
			Name:      toolName,
			Arguments: args,
		})
		if err != nil {
			return ToolOutput{}, entry.server.Name, fmt.Errorf("MCP 调用失败 [%s]: %w", entry.server.Name, err)
		}
		return mcpResultToOutput(result), entry.server.Name, nil
	}
	return ToolOutput{}, "", fmt.Errorf("未找到工具 %q（已连接 %d 个 MCP Server）", toolName, len(p.sessions))
}

// FindToolServer 查找拥有指定工具的 Server，返回 serverName（用于工具发现）
func (p *McpPool) FindToolServer(toolName string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, entry := range p.sessions {
		if p.hasTool(entry, toolName) {
			return entry.server.Name
		}
	}
	return ""
}

// ToolEmbedding 工具语义向量缓存项
type ToolEmbedding struct {
	Tool      McpToolInfo
	Embedding []float64
}

// invalidateToolEmbeddings 清除工具向量缓存（工具列表变更后调用）
func (p *McpPool) invalidateToolEmbeddings() {
	p.embeddingMu.Lock()
	defer p.embeddingMu.Unlock()
	p.toolEmbeddings = nil
	p.toolsSignature = ""
}

// GetToolEmbeddings 获取工具向量缓存（name+description）
func (p *McpPool) GetToolEmbeddings() []ToolEmbedding {
	return p.getOrBuildEmbeddings()
}

// getOrBuildEmbeddings 懒加载构建缓存
func (p *McpPool) getOrBuildEmbeddings() []ToolEmbedding {
	p.embeddingMu.Lock()
	defer p.embeddingMu.Unlock()

	// 读取工具列表
	p.mu.RLock()
	allTools := p.listAllToolsLocked()
	p.mu.RUnlock()
	sig := toolsFingerprint(allTools)

	// 缓存未失效
	if sig == p.toolsSignature && len(p.toolEmbeddings) > 0 {
		return p.toolEmbeddings
	}

	// 构建向量化文本（name + description）
	texts := make([]string, len(allTools))
	for i, t := range allTools {
		texts[i] = t.Name + ": " + t.Description
	}

	vecs := GetEmbeddingEngine().EmbedBatch(texts)

	result := make([]ToolEmbedding, 0, len(allTools))
	for i, t := range allTools {
		var emb []float64
		if i < len(vecs) {
			emb = vecs[i]
		}
		result = append(result, ToolEmbedding{Tool: t, Embedding: emb})
	}
	p.toolEmbeddings = result
	p.toolsSignature = sig
	return result
}

// listAllToolsLocked 内部方法（调用者需持有 mu.RLock 或 mu.Lock）。
//
// 结果 = MCP 连接池中的工具 + 本地注入的内置工具清单（按 name 去重，MCP 优先）。
// 这样即使本地 MCP Server 不可用，内置工具依然能被工具发现检索到。
func (p *McpPool) listAllToolsLocked() []McpToolInfo {
	out := make([]McpToolInfo, 0, len(p.localTools)+8)
	seen := make(map[string]bool, len(p.localTools)+8)

	for _, entry := range p.sessions {
		for _, t := range entry.tools {
			desc := ""
			if t.Description != "" {
				desc = t.Description
			}
			out = append(out, McpToolInfo{
				Name:        t.Name,
				Description: desc,
				ServerName:  entry.server.Name,
				ServerID:    entry.server.ID,
				InputSchema: schemaToMap(t.InputSchema),
			})
			seen[t.Name] = true
		}
	}

	// 补充 MCP 侧未提供的内置工具（降级路径）
	for _, t := range p.localTools {
		if seen[t.Name] {
			continue
		}
		out = append(out, t)
		seen[t.Name] = true
	}
	return out
}

// toolsFingerprint 生成工具列表指纹（用于缓存失效判断）
func toolsFingerprint(tools []McpToolInfo) string {
	var b strings.Builder
	for _, t := range tools {
		b.WriteString(t.Name)
		b.WriteByte('|')
	}
	return b.String()
}

// ListAllTools 列出所有已连接 MCP Server 的工具
func (p *McpPool) ListAllTools() []McpToolInfo {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.listAllToolsLocked()
}

// TestConnection 测试连接到指定 MCP Server（不保存到连接池）
func TestConnection(transport, url string, headers map[string]string) ([]string, error) {
	s := dao.McpServer{
		Transport: transport,
		URL:       url,
		Headers:   headers,
		Enabled:   true,
	}
	entry, err := connectToServer(s)
	if err != nil {
		return nil, err
	}
	defer func() { _ = entry.session.Close() }()

	names := make([]string, len(entry.tools))
	for i, t := range entry.tools {
		names[i] = t.Name
	}
	return names, nil
}

// McpToolInfo MCP 工具信息（用于前端展示）
type McpToolInfo struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	ServerName  string         `json:"serverName"`
	ServerID    string         `json:"serverId"`
	InputSchema map[string]any `json:"inputSchema,omitempty"` // JSON Schema 原始定义
}

// ======================== 内部辅助 ========================

// connectToServer 连接到单个 MCP Server，发现工具并缓存
func connectToServer(s dao.McpServer) (*mcpSessionEntry, error) {
	client := mcp.NewClient(
		&mcp.Implementation{Name: "AutoX", Version: "3.0.0"},
		nil,
	)

	transport := buildTransport(s.Transport, s.URL, s.Headers)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("连接失败: %w", err)
	}

	// 发现工具
	toolsResult, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("获取工具列表失败: %w", err)
	}

	return &mcpSessionEntry{
		server:  s,
		client:  client,
		session: session,
		tools:   toolsResult.Tools,
	}, nil
}

// buildTransport 根据传输类型构建 Transport
func buildTransport(transport, url string, headers map[string]string) mcp.Transport {
	httpClient := buildHTTPClient(headers)

	switch transport {
	case "sse":
		return &mcp.SSEClientTransport{
			Endpoint:   url,
			HTTPClient: httpClient,
		}
	default: // "streamable"
		return &mcp.StreamableClientTransport{
			Endpoint:             url,
			HTTPClient:           httpClient,
			DisableStandaloneSSE: true,
		}
	}
}

// buildHTTPClient 构建带自定义 Header 的 HTTP Client
func buildHTTPClient(headers map[string]string) *http.Client {
	if len(headers) == 0 {
		return http.DefaultClient
	}
	return &http.Client{
		Transport: &headerRoundTripper{
			headers: headers,
			base:    http.DefaultTransport,
		},
		Timeout: 60 * time.Second,
	}
}

// headerRoundTripper 在每次请求中注入自定义 Header
type headerRoundTripper struct {
	headers map[string]string
	base    http.RoundTripper
}

func (t *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	return t.base.RoundTrip(req)
}

// hasTool 判断 entry 是否提供指定工具
func (p *McpPool) hasTool(entry *mcpSessionEntry, toolName string) bool {
	for _, t := range entry.tools {
		if t.Name == toolName {
			return true
		}
	}
	return false
}

// mcpResultToText 将 MCP CallToolResult 转为可读文本（兼容旧调用，不含图片数据）
func mcpResultToText(result *mcp.CallToolResult) string {
	return mcpResultToOutput(result).TextSummary()
}

// mcpResultToOutput 将 MCP CallToolResult 转为 ToolOutput（保留 text 与 image 内容消息）
func mcpResultToOutput(result *mcp.CallToolResult) ToolOutput {
	if result == nil {
		return TextOutput("(无结果)")
	}
	contents := make([]ToolContent, 0, len(result.Content)+1)
	if result.IsError {
		contents = append(contents, ToolContent{Type: ToolContentText, Text: "MCP 工具错误:"})
	}
	for _, c := range result.Content {
		if tc, ok := mcpContentToToolContent(c); ok {
			contents = append(contents, tc)
		}
	}
	if len(contents) == 0 {
		return TextOutput("(空结果)")
	}
	if result.IsError {
		// 错误场景下把所有内容文本化（图片不展开）
		return TextOutput(ToolOutput{Contents: contents}.TextSummary())
	}
	return ToolOutput{Contents: contents}
}

// mcpContentToToolContent 把 MCP 内容块转为 ToolContent。
// image 内容保留 base64 与 MIME，供上层按内容类型组装 message。
func mcpContentToToolContent(c mcp.Content) (ToolContent, bool) {
	switch v := c.(type) {
	case *mcp.TextContent:
		return ToolContent{Type: ToolContentText, Text: v.Text}, true
	case *mcp.ImageContent:
		mime := v.MIMEType
		if mime == "" {
			mime = "image/png"
		}
		return ToolContent{Type: ToolContentImage, Data: string(v.Data), MimeType: mime}, true
	default:
		txt := mcpContentToText(c)
		if strings.TrimSpace(txt) == "" {
			return ToolContent{}, false
		}
		return ToolContent{Type: ToolContentText, Text: txt}, true
	}
}

// mcpContentToText 把 MCP 返回的任意内容块转为可读文本。
//
// MCP 协议允许工具返回多种 content（text / image / audio / resource 等），
// 统一在此处转换，避免非文本内容被丢弃或只显示类型名。
func mcpContentToText(c mcp.Content) string {
	switch v := c.(type) {
	case *mcp.TextContent:
		return v.Text
	case *mcp.ImageContent:
		mime := v.MIMEType
		if mime == "" {
			mime = "image/png"
		}
		return fmt.Sprintf("[图片内容 MIME=%s base64长度=%d字节]", mime, len(v.Data))
	case *mcp.AudioContent:
		mime := v.MIMEType
		if mime == "" {
			mime = "audio/wav"
		}
		return fmt.Sprintf("[音频内容 MIME=%s base64长度=%d字节]", mime, len(v.Data))
	case *mcp.ResourceLink:
		return fmt.Sprintf("[资源链接 %s] %s", v.URI, v.Name)
	case *mcp.EmbeddedResource:
		if v.Resource != nil {
			return fmt.Sprintf("[内嵌资源 %s]", v.Resource.URI)
		}
		return "[内嵌资源]"
	default:
		return fmt.Sprintf("[%T content]", c)
	}
}

// schemaToMap 将 mcp.Tool.InputSchema (any 类型) 转为 map[string]any。
// 客户端收到的 InputSchema 通常是 map[string]any，但也可能是 json.RawMessage 等类型。
func schemaToMap(schema any) map[string]any {
	if schema == nil {
		return nil
	}
	if m, ok := schema.(map[string]any); ok {
		return m
	}
	// 其他类型尝试 JSON 转换
	data, err := json.Marshal(schema)
	if err != nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	return m
}