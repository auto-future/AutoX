package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== 工具定义 ========================

var regexpCache = map[string]*regexp.Regexp{}

func matchRegexp(pattern, s string) bool {
	re, ok := regexpCache[pattern]
	if !ok {
		var err error
		re, err = regexp.Compile(pattern)
		if err != nil {
			return false
		}
		regexpCache[pattern] = re
	}
	return re.MatchString(s)
}

// ToolSpecs 返回所有工具定义（OpenAI function calling 格式）
func ToolSpecs() []service.ToolSpec {
	specs := []service.ToolSpec{
		{
			Type: "function",
			Function: service.FunctionDef{
				Name:        "think",
				Description: "记录你当前的思考和推理过程。在每次决策时调用此工具，明确阐述你的分析、计划和反思。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"thought": map[string]any{
							"type":        "string",
							"description": "你当前的思考和推理内容，包括：分析用户意图、规划行动步骤、评估工具结果等",
						},
					},
					"required": []string{"thought"},
				},
			},
		},
		{
			Type: "function",
			Function: service.FunctionDef{
				Name:        "searchMemory",
				Description: "多维度搜索工具，支持搜索当前对话的历史记录、其他会话的历史用户输入与步骤记录、可用工具、服务器列表、数据库连接列表、项目变更记录。通过 scope 参数指定搜索范围，默认搜索全部。scope=chat 只查当前对话（本会话）；scope=history-user-input 查其他会话的历史用户输入（任务输入）；scope=history-step 查其他会话的历史步骤记录（可用 message_id 按用户输入 ID 精确回查，或关键词全量检索）；也可用 cross_session=true 让 chat 走跨会话模式。scope=projects 检索项目变更记录（向量语义+关键词混合），可用 project_id 限定单个项目。结果分页返回、不截断：返回内容末尾会给出本页信息与下一页 offset，需要完整内容时按 next offset 继续调用即可取全量；history 系列 scope 固定返回前 50 条。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "搜索关键词或自然语言描述（如：\"Redis 配置\"、\"用户登录功能\"、\"上次部署修改\"、\"生产环境服务器\"）",
						},
						"scope": map[string]any{
							"type":        "string",
							"enum":        []string{"all", "chat", "history", "history-user-input", "history-step", "tools", "servers", "databases", "projects"},
							"description": "搜索范围：all=全部, chat=当前对话的消息与执行步骤（本会话）, history=其他会话的历史用户输入与步骤（跨会话，前50条）, history-user-input=其他会话的历史用户输入（任务输入）, history-step=其他会话的历史步骤记录（支持 message_id 精确回查或关键词全量检索，前50条）, tools=可用工具列表, servers=服务器列表, databases=数据库连接列表, projects=项目变更记录（向量语义+关键词混合检索，可用 project_id 限定单个项目）",
						},
						"limit": map[string]any{
							"type":        "number",
							"description": "分页大小：本次返回多少条（默认 10，最大 100）。结果按条分页、不做内容截断，超过一页请用 offset 翻页取全量",
						},
						"offset": map[string]any{
							"type":        "number",
							"description": "分页偏移：从第几条开始返回（默认 0）。返回内容末尾会给出下一页 offset，按其继续调用即可取到全部内容",
						},
						"current": map[string]any{
							"type":        "boolean",
							"description": "是否同时搜索当前用户输入的执行步骤（默认 false，仅搜索历史用户输入的步骤）。当需要回顾当前任务已执行的步骤时设为 true",
						},
						"cross_session": map[string]any{
							"type":        "boolean",
							"description": "是否改查其他会话的历史用户输入步骤（默认 false，只查当前对话）。设为 true 时与当前对话历史严格区分：只返回除本会话之外的历史会话内容",
						},
						"project_id": map[string]any{
							"type":        "number",
							"description": "仅 scope=projects 时生效：限定在某项目内检索变更记录（0 或省略表示全部项目）。项目 ID 可通过 query_projects 查询获得",
						},
						"message_id": map[string]any{
							"type":        "number",
							"description": "仅 scope=history-step 时生效：按用户输入（任务）的消息 ID 精确回查该任务的完整步骤记录（0 或省略时走关键词全量检索）。该 ID 即 history-user-input 结果中的「消息 %d」编号",
						},
					},
					"required": []string{"query"},
				},
			},
		},
		{
			Type: "function",
			Function: service.FunctionDef{
				Name:        "wait_for",
				Description: "通用等待工具。用于按指定时长等待（如等待固定秒数、延时操作等）。内部把等待切成多个短片段（每个片段结束生成一个「检查点」并实时上报进度），到达上限后返回。请尽量用短等待：单次默认只等 15 秒、最多 30 秒；需要更久时请分多次调用，并在等待前先设置好检查点（说明你在等什么、下一步做什么），避免长时间空转。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"reason": map[string]any{
							"type":        "string",
							"description": "等待原因（用于日志与展示），如 \"等待指定时长\"、\"延时操作\"",
						},
						"timeout": map[string]any{
							"type":        "number",
							"description": "等待时长（秒，默认 15，最大 30），内部按 3 秒切片分段等待并上报检查点",
						},
					},
					"required": []string{"reason"},
				},
			},
		},
		{
			Type: "function",
			Function: service.FunctionDef{
				Name:        "finish_task",
				Description: "结束当前任务。调用此工具后，智能体循环将立即终止，你随后输出的内容会作为最终回答展示给用户。请在确认任务已完成、或无法继续执行时调用。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"output": map[string]any{
							"type":        "string",
							"description": "最终产出，即任务完成后的最终结果内容，markdown格式，图表可用mamerid块展示",
						},
					},
					"required": []string{"output"},
				},
			},
		},
		{
			Type: "function",
			Function: service.FunctionDef{
				Name:        "executeTool",
				Description: "执行工具的统一入口。除核心工具外，其他所有工具都通过本工具调用。调用前先用 searchMemory(scope: tools) 搜索工具名和参数。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"mcp_tool_name": map[string]any{
							"type":        "string",
							"description": "工具名称（从 searchMemory 结果获取）",
						},
						"mcp_inputs": map[string]any{
							"type":        "object",
							"description": "工具参数对象",
						},
						"description": map[string]any{
							"type":        "string",
							"description": "本次调用的目的说明（一句话，展示给用户）",
						},
					},
					"required": []string{"mcp_tool_name", "mcp_inputs"},
				},
			},
		},
	}
	return specs
}

// ======================== 工具调用 ========================

// knownTools 已知的顶层工具名（用于工具名校验）
var knownTools = []string{
	"think", "searchMemory", "wait_for", "executeTool", "finish_task",
}

// isKnownTool 判断工具名是否存在
func isKnownTool(name string) bool {
	for _, t := range knownTools {
		if t == name {
			return true
		}
	}
	return false
}

// CallTool 调用工具（含统计记录），返回文本结果。
//
// 兼容旧签名：图片等内容消息会被文本化摘要，适合「只要文本」的调用方。
// 需要按消息类型组装的多模态内容请使用 CallToolRich。
func CallTool(name string, args map[string]any, userID string, messageID *int64) (string, error) {
	out, err := CallToolRich(name, args, userID, messageID)
	if err != nil {
		return "", err
	}
	if out.HasImage() {
		return out.TextSummary(), nil
	}
	return out.PlainText(), nil
}

// CallToolRich 调用工具（含统计记录），返回内容消息（text / image）。
func CallToolRich(name string, args map[string]any, userID string, messageID *int64) (service.ToolOutput, error) {
	if name == "think" {
		if s, ok := args["thought"].(string); ok {
			return service.TextOutput(s), nil
		}
		return service.TextOutput(""), nil
	}

	// ── 工具名称校验：传入的工具名不存在时，直接返回"该工具不存在" ──
	if !isKnownTool(name) {
		fmt.Printf("[Tools] ✗ 工具不存在: %s\n", name)
		return service.TextOutput(fmt.Sprintf("工具不存在: %s\n\n可用工具：%s\n请检查工具名称拼写，或改用 executeTool(mcp_tool_name: \"<工具名>\", mcp_inputs: {...})。",
			name, strings.Join(knownTools, ", "))), nil
	}

	effectiveName := name
	if name == "executeTool" {
		if n, ok := args["mcp_tool_name"].(string); ok && n != "" {
			effectiveName = n
		}
	}

	start := time.Now()
	result, err := callToolInner(name, args, userID)
	duration := time.Since(start).Milliseconds()

	// 判定用的文本：含图片时用文本摘要，避免把 base64 塞给判定 LLM。
	judgeText := result.TextSummary()

	// 是否成功的判定：由 LLM 直接返回 true/false（max_tokens=10），
	// 不再使用关键字过滤（原 isFailureResult 已删除）。
	//
	// 例外：searchMemory 跳过 LLM 判定——搜索本身可能耗时数秒，再串一次 LLM 往返
	// 会把「搜索慢」放大成「卡死」；且搜索的失败几乎只会以 err 形式出现，直接按 err 判定即可。
	var success bool
	if effectiveName == "searchMemory" {
		success = err == nil
	} else {
		success = service.JudgeToolResultSuccess(context.Background(), currentJudgeClient(), effectiveName, args, judgeText, err)
	}
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	} else if !success {
		errMsg = judgeText
	}

	_, _ = dao.RecordToolCall(dao.RecordToolCallParams{
		ToolName: effectiveName, Success: success, DurationMs: duration,
		ErrorMessage: errMsg, UserID: userID, MessageID: messageID,
	})

	return result, err
}

// currentJudgeClient 返回用于「成功判定」的 LLM 客户端（读激活的 AI 提供商配置）。
// 无法构造时返回 nil，JudgeToolResultSuccess 会退化为成功判定。
func currentJudgeClient() *service.LLMClient {
	cfg := service.GetAIConfig()
	return service.NewLLMClient(cfg)
}

func callToolInner(name string, args map[string]any, userID string) (service.ToolOutput, error) {
	switch name {
	case "searchMemory":
		s, err := handleSearchMemory(args, userID)
		return service.TextOutput(s), err
	case "wait_for":
		return service.TextOutput("wait_for 已由智能体内部处理"), nil
	case "executeTool":
		return handleExecuteTool(args)
	}
	return service.TextOutput(fmt.Sprintf("工具不存在: %s\n\n可用工具：%s", name, strings.Join(knownTools, ", "))), nil
}

// ToolTransportMode 返回工具调用传输模式，由环境变量 ACM_TOOL_TRANSPORT 控制：
//
//	local（默认）— 内置工具一律走进程内直连，完全不经过 MCP 传输层；
//	               只有本地注册表里没有的工具（远程 MCP Server 提供的）才走 MCP Pool。
//	auto          — 内置工具优先本地直连，直连报错时回落 MCP Pool。
//	mcp           — 强制走 MCP Pool（保留旧行为，用于对比排查 / 应急回退）。
func ToolTransportMode() string {
	m := strings.ToLower(strings.TrimSpace(os.Getenv("ACM_TOOL_TRANSPORT")))
	switch m {
	case "local", "auto", "mcp":
		return m
	}
	return "local"
}

// handleExecuteTool 分发工具调用（executeTool 工具的处理入口）。
//
// 统一委托给 InvokeAnyTool，使「内置工具直连」与「外部 MCP Server」
// 两条接入方式收敛到同一个入口。
func handleExecuteTool(args map[string]any) (service.ToolOutput, error) {
	toolName, _ := args["mcp_tool_name"].(string)
	if toolName == "" {
		return service.TextOutput("缺少必填参数: mcp_tool_name（工具名称）"), nil
	}
	inputs, _ := args["mcp_inputs"].(map[string]any)
	if inputs == nil {
		inputs = make(map[string]any)
	}
	return InvokeAnyTool(toolName, inputs)
}

// InvokeAnyTool 统一的工具调用入口：内置工具（进程内直连）优先，
// 外部 MCP Server 工具兜底。
//
// 传输模式由环境变量 ACM_TOOL_TRANSPORT 控制（local / auto / mcp）。
// 关键设计：内置工具默认走「进程内直连」（localToolRegistry），
// 不经过 MCP Server / JSON-RPC / session 这一层，因此 MCP 通信协议本身
// 出 bug（序列化异常、session 断开、in-memory transport 阻塞等）时，
// execute_command 等关键工具依然可用。
// 仅当工具不在本地注册表中（即由远程 MCP Server 提供）才回落到 MCP Pool。
func InvokeAnyTool(toolName string, inputs map[string]any) (service.ToolOutput, error) {
	if inputs == nil {
		inputs = make(map[string]any)
	}

	mode := ToolTransportMode()

	// ── 1. 进程内直连（默认路径）──
	if mode != "mcp" && HasLocalTool(toolName) {
		result, found, err := InvokeLocalToolOutput(toolName, inputs)
		if found {
			if err == nil {
				return result, nil
			}
			if mode == "local" {
				return service.TextOutput(fmt.Sprintf("工具 %s 执行失败 (local): %v", toolName, err)), nil
			}
			// mode == "auto"：直连失败，记录后回落 MCP
			fmt.Printf("[Tools] 本地直连 %s 失败，回落 MCP: %v\n", toolName, err)
		}
	}

	// ── 2. MCP Pool 兜底（远程 MCP Server 工具 / auto 模式回落 / mcp 模式）──
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	result, serverName, err := service.McpGetPool().CallTool(ctx, toolName, inputs)
	if err != nil {
		return service.TextOutput(fmt.Sprintf("工具 %s 调用失败 (%s): %v", toolName, serverName, err)), nil
	}
	return result, nil
}

// ======================== 参数辅助 ========================

func str(args map[string]any, key string) string {
	if v, ok := args[key].(string); ok {
		return v
	}
	return ""
}

func intVal(args map[string]any, key string) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}

func boolVal(args map[string]any, key string) bool {
	switch v := args[key].(type) {
	case bool:
		return v
	case string:
		return v == "true" || v == "1" || v == "yes"
	case float64:
		return v != 0
	case int:
		return v != 0
	}
	return false
}

func intPtr(args map[string]any, key string) *int {
	if _, ok := args[key]; !ok {
		return nil
	}
	v := intVal(args, key)
	return &v
}