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

	"github.com/AutoX/go-server/internal/service"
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
	// localFn 进程内直连调用函数：入参是 AI function calling 传来的原始 map，
	// 直接调用 typed handler，不经过 MCP 传输层 / JSON-RPC / session。
	// 用于「关键工具非 MCP 方式」：MCP 通信层异常时工具依然可用。
	// 返回内容消息（ToolOutput），可能包含 text / image 两种 content。
	localFn func(map[string]any) (service.ToolOutput, error)
}

// mcpToolRegistry 全局工具注册表，各域文件 init() 追加条目
var mcpToolRegistry []toolEntry

// localToolRegistry 进程内直连注册表：工具名 → 直连调用函数。
// 与 mcpToolRegistry 同步填充；只在 init() 阶段写入，运行期只读，因此无需加锁。
var localToolRegistry = make(map[string]func(map[string]any) (service.ToolOutput, error))

// RegisterMcpTool 注册一个 MCP 工具到指定分组的注册表（返回纯文本）。
// group 决定该工具属于哪个 MCP Server（如 "shell", "filesystem", "chain"）。
//
// 同时注册一份「进程内直连」调用函数到 localToolRegistry：
// 该路径不做 JSON-RPC 编解码、不依赖 MCP session，MCP 通信层出问题时仍可调用。
func RegisterMcpTool[In any](group, name, desc string, fn func(In) (string, error)) {
	RegisterMcpContentTool(group, name, desc, func(in In) (service.ToolOutput, error) {
		text, err := fn(in)
		return service.TextOutput(text), err
	})
}

// RegisterMcpContentTool 注册一个返回「内容消息」的 MCP 工具。
//
// 与 RegisterMcpTool 的区别：handler 返回 service.ToolOutput，
// 可以携带 image 类型的 content 消息（例如截屏工具直接返回截图，
// 由上层智能体按消息类型组装 message 交给 LLM 识别）。
func RegisterMcpContentTool[In any](group, name, desc string, fn func(In) (service.ToolOutput, error)) {
	local := localAdapter(fn)
	mcpToolRegistry = append(mcpToolRegistry, toolEntry{
		group:   group,
		name:    name,
		desc:    desc,
		inType:  reflect.TypeOf((*In)(nil)).Elem(),
		handler: toolAdapter(fn),
		localFn: local,
	})
	if _, dup := localToolRegistry[name]; dup {
		log.Printf("[Tools] 警告: 工具名 %q 重复注册，后注册者覆盖前者", name)
	}
	localToolRegistry[name] = local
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

// toolAdapter 将 typed handler func(In)(ToolOutput,error) 适配为 mcp.ToolHandler。
// 自动完成：JSON 反序列化 → 调用 handler → 包装为 MCP CallToolResult。
//
// 内容消息按类型映射：text → mcp.TextContent，image → mcp.ImageContent，
// 保证通过 MCP 传输层调用时也能把图片内容完整带出。
func toolAdapter[In any](fn func(In) (service.ToolOutput, error)) func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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
		out, err := fn(in)
		if err != nil {
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}},
			}, nil
		}
		return &mcp.CallToolResult{
			Content: toolOutputToMcpContent(out),
		}, nil
	}
}

// toolOutputToMcpContent 把 ToolOutput 转为 MCP 内容块列表。
func toolOutputToMcpContent(out service.ToolOutput) []mcp.Content {
	contents := make([]mcp.Content, 0, len(out.Contents))
	for _, c := range out.Contents {
		if c.Type == service.ToolContentImage {
			if c.Data == "" {
				continue
			}
			mime := c.MimeType
			if mime == "" {
				mime = "image/png"
			}
			contents = append(contents, &mcp.ImageContent{
				MIMEType: mime,
				Data:     []byte(c.Data),
			})
			continue
		}
		contents = append(contents, &mcp.TextContent{Text: c.Text})
	}
	if len(contents) == 0 {
		contents = append(contents, &mcp.TextContent{Text: "(空结果)"})
	}
	return contents
}

// ======================== 进程内直连（非 MCP）调用 ========================

// localAdapter 将 typed handler 适配为「进程内直连」调用函数。
//
// 参数转换语义与 MCP 路径一致（都是 JSON → typed struct），
// 但完全不涉及 MCP 传输层、session、JSON-RPC 报文。因此即使 MCP
// 协议层出现 bug（序列化失败、session 断开、transport 阻塞、schema 推断异常等），
// 关键工具依然可以正常执行。
func localAdapter[In any](fn func(In) (service.ToolOutput, error)) func(map[string]any) (service.ToolOutput, error) {
	return func(args map[string]any) (service.ToolOutput, error) {
		var in In
		if len(args) > 0 {
			raw, err := json.Marshal(args)
			if err != nil {
				return service.TextOutput("参数解析失败: " + err.Error()), nil
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return service.TextOutput("参数解析失败: " + err.Error()), nil
			}
		}
		return fn(in)
	}
}

// InvokeLocalTool 以「进程内直连」方式调用内置工具，完全绕开 MCP 传输层。
// 返回 (结果文本, 是否找到该工具, 错误)。
//
// 注意：图片内容不在此处展开（base64 会撑爆文本），只保留文字说明。
// 需要完整内容消息（含 image content）请使用 InvokeLocalToolOutput。
func InvokeLocalTool(name string, args map[string]any) (string, bool, error) {
	out, found, err := InvokeLocalToolOutput(name, args)
	if !found {
		return "", false, err
	}
	return out.TextSummary(), true, err
}

// InvokeLocalToolOutput 以「进程内直连」方式调用内置工具，返回完整内容消息。
// 返回 (内容消息, 是否找到该工具, 错误)。
func InvokeLocalToolOutput(name string, args map[string]any) (service.ToolOutput, bool, error) {
	fn, ok := localToolRegistry[name]
	if !ok {
		return service.ToolOutput{}, false, nil
	}
	if args == nil {
		args = make(map[string]any)
	}
	out, err := fn(args)
	return out, true, err
}

// HasLocalTool 判断某工具是否支持进程内直连调用。
func HasLocalTool(name string) bool {
	_, ok := localToolRegistry[name]
	return ok
}

// LocalToolNames 返回全部支持进程内直连的工具名（用于启动日志与自检）。
func LocalToolNames() []string {
	names := make([]string, 0, len(localToolRegistry))
	for n := range localToolRegistry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// LocalToolMeta 内置工具的元信息（供工具发现降级使用）。
type LocalToolMeta struct {
	Group       string
	Name        string
	Description string
	InputSchema map[string]any
}

// LocalToolMetas 返回全部内置工具的元信息（含分组、描述、入参 schema）。
//
// 用途：当本地 MCP Server 不可用（启动失败 / 通信异常）时，工具发现
// （searchMemory scope=tools）依然能列出全部内置工具，避免「工具不可见」。
func LocalToolMetas() []LocalToolMeta {
	metas := make([]LocalToolMeta, 0, len(mcpToolRegistry))
	for _, e := range mcpToolRegistry {
		var schemaMap map[string]any
		if schema, err := jsonschema.ForType(e.inType, &jsonschema.ForOptions{IgnoreInvalidTypes: true}); err == nil && schema != nil {
			if raw, merr := json.Marshal(schema); merr == nil {
				_ = json.Unmarshal(raw, &schemaMap)
			}
		}
		metas = append(metas, LocalToolMeta{
			Group:       e.group,
			Name:        e.name,
			Description: e.desc,
			InputSchema: schemaMap,
		})
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].Name < metas[j].Name })
	return metas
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
			Name: serverName, Version: "3.0.0",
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
			Name: fmt.Sprintf("acm-%s-client", g), Version: "3.0.0",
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