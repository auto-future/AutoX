// Package tools 提供本地 MCP Server 框架与自动注册机制。
//
// 架构：
//   - 本文件提供通用注册框架（RegisterMcpTool / RegisterPathTool）
//   - 各域文件在 init() 中自注册工具，按 group 分组
//   - InitBuiltinMcpServers() 为每个 group 创建独立 MCP Server
//   - 自主智能体直接接入核心 Server（shell/filesystem），其余通过 executeTool 调用
//
// Input struct 约定：
//
//	jsonschema tag → property description
//	json tag 无 omitempty → required; 有 omitempty → optional
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"reflect"
	"sort"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ======================== 通用注册框架 ========================

// toolEntry 待注册的工具条目（由 init() 收集，InitBuiltinMcpServers 按 group 分组创建 Server）
type toolEntry struct {
	group   string // MCP Server 分组标识（如 "shell", "filesystem", "chain"）
	name    string
	desc    string
	inType  reflect.Type
	handler func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

// mcpToolRegistry 全局工具注册表，各域文件 init() 追加条目
var mcpToolRegistry []toolEntry

// RegisterMcpTool 注册一个 MCP 工具到指定分组的注册表。
// group 决定该工具属于哪个 MCP Server（如 "shell", "filesystem", "chain"）。
func RegisterMcpTool[In any](group, name, desc string, fn func(In) (string, error)) {
	mcpToolRegistry = append(mcpToolRegistry, toolEntry{
		group:   group,
		name:    name,
		desc:    desc,
		inType:  reflect.TypeOf((*In)(nil)).Elem(),
		handler: toolAdapter(fn),
	})
}

// RegisterPathTool 注册带路径归一化的工具（自动解析 Path 和 Cwd 字段）。
func RegisterPathTool[In any](group, name, desc string, fn func(In) (string, error)) {
	RegisterMcpTool(group, name, desc, func(in In) (string, error) {
		v := reflect.ValueOf(&in).Elem()
		if f := v.FieldByName("Path"); f.IsValid() && f.Kind() == reflect.String {
			f.SetString(ResolvePath(f.String()))
		}
		if f := v.FieldByName("Cwd"); f.IsValid() && f.Kind() == reflect.String {
			f.SetString(ResolvePath(f.String()))
		}
		return fn(in)
	})
}

// toolAdapter 将 typed handler func(In)(string,error) 适配为 mcp.ToolHandler。
// 自动完成：JSON 反序列化 → 调用 handler → 包装为 MCP CallToolResult。
func toolAdapter[In any](fn func(In) (string, error)) func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in In
		if req.Params.Arguments != nil {
			if err := json.Unmarshal(req.Params.Arguments, &in); err != nil {
				return &mcp.CallToolResult{
					IsError: true,
					Content: []mcp.Content{&mcp.TextContent{Text: "参数解析失败: " + err.Error()}},
				}, nil
			}
		}
		text, err := fn(in)
		if err != nil {
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}},
			}, nil
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: text}},
		}, nil
	}
}

// ======================== 辅助函数 ========================

// toMap 将 typed struct 转为 map[string]any，兼容 service 层 map 参数。
// 零值字段跳过（等同 omitempty）。数值统一保留原始类型（int/float64 等）。
func toMap(v any) map[string]any {
	rv := reflect.ValueOf(v)
	rt := rv.Type()
	out := make(map[string]any, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		f := rv.Field(i)
		if f.IsZero() {
			continue
		}
		name := rt.Field(i).Name
		if tag := rt.Field(i).Tag.Get("json"); tag != "" {
			for _, suffix := range []string{",omitempty", ",omitzero"} {
				if n := len(tag) - len(suffix); n > 0 && tag[n:] == suffix {
					name = tag[:n]
					goto done
				}
			}
			name = tag
		}
	done:
		out[name] = f.Interface()
	}
	return out
}

// ======================== MCP Server 初始化 ========================

// BuiltinSession 表示一个本地 MCP Server 的会话信息
type BuiltinSession struct {
	Group   string // 分组标识（如 "shell", "filesystem"）
	Session *mcp.ClientSession
}

// InitBuiltinMcpServers 按 group 创建独立 MCP Server，每个 group 一个 InMemoryTransport。
// 返回所有 session，由调用方注册到 MCP Pool。
func InitBuiltinMcpServers() ([]BuiltinSession, error) {
	// 按 group 分组
	groups := make(map[string][]toolEntry)
	for _, e := range mcpToolRegistry {
		groups[e.group] = append(groups[e.group], e)
	}

	// 按字母序创建 server（保证启动顺序稳定）
	groupNames := make([]string, 0, len(groups))
	for g := range groups {
		groupNames = append(groupNames, g)
	}
	sort.Strings(groupNames)

	sessions := make([]BuiltinSession, 0, len(groupNames))
	for _, g := range groupNames {
		entries := groups[g]
		serverName := fmt.Sprintf("acm-%s", g)
		server := mcp.NewServer(&mcp.Implementation{
			Name: serverName, Version: "1.0.0",
		}, nil)

		for _, e := range entries {
			schema, err := jsonschema.ForType(e.inType, &jsonschema.ForOptions{IgnoreInvalidTypes: true})
			if err != nil {
				log.Printf("[MCP] 工具 %s schema 推断失败: %v", e.name, err)
				continue
			}
			server.AddTool(&mcp.Tool{
				Name: e.name, Description: e.desc, InputSchema: schema,
			}, e.handler)
		}

		serverTransport, clientTransport := mcp.NewInMemoryTransports()

		// server.Run 是阻塞调用（等到 session 结束才返回），必须在 goroutine 中运行，
		// 否则 client.Connect 永远执行不到 → 死锁。
		go func(group string) {
			if err := server.Run(context.Background(), serverTransport); err != nil {
				log.Printf("[MCP] Server [%s] 异常退出: %v", group, err)
			}
		}(g)

		client := mcp.NewClient(&mcp.Implementation{
			Name: fmt.Sprintf("acm-%s-client", g), Version: "1.0.0",
		}, nil)
		session, err := client.Connect(context.Background(), clientTransport, nil)
		if err != nil {
			return nil, fmt.Errorf("MCP Server [%s] 连接失败: %w", g, err)
		}

		sessions = append(sessions, BuiltinSession{Group: g, Session: session})
		log.Printf("[MCP] 本地 Server [%s] 已启动, %d 个工具", g, len(entries))
	}

	log.Printf("[MCP] 共启动 %d 个本地 MCP Server, %d 个工具",
		len(sessions), len(mcpToolRegistry))
	return sessions, nil
}
