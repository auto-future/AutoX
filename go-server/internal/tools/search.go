package tools

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== searchMemory 多维度搜索（分页版） ========================
//
// 设计原则：**不截断，改用分页**。
//
// 旧实现把所有命中一次性拼成一个大字符串返回，结果长度不可控（搜索历史步骤时
// 极易到几万字符），只能靠上层「超阈值丢弃」兜底，导致：
//   - 内容被静默丢弃，事后无法检索；
//   - 模型看到的是「已丢弃」提示，而不是真实结果。
//
// 新实现：
//   - 各 scope 只负责「产出命中条目列表」（searchItem），不做任何长度裁剪；
//   - 顶层统一按 offset/limit 分页，只渲染当前页；
//   - 每页末尾输出分页元信息（total / offset / limit / has_more / next_offset），
//     调用方据此翻页取全量，因此单次返回体量可控且内容零丢失。

const (
	// defaultSearchLimit 未指定 limit 时的每页条数
	defaultSearchLimit = 10

	// maxSearchLimit 单页条数上限（防止一次拉取过大撑爆上下文）
	maxSearchLimit = 100

	// searchCandidatePad 候选量冗余：除当前页外多取这么多条，
	// 保证 offset 增大时仍有足够候选可供切页（各 scope 的检索函数按 limit 截断）。
	searchCandidatePad = 100

	// maxHistoryLimit history 系列 scope（history-user-input / history-step / history）的
	// 结果条数上限：分页返回前 50 条，每页 10 条。
	maxHistoryLimit = 50
)

// searchItem 一条可独立分页的最小命中单元。
// Header 是标题行，Body 是正文；渲染时按 Header + Body 输出。
type searchItem struct {
	Scope  string // 来源范围：chat | servers | databases | tools
	Header string // 标题行（含序号、类型、时间等）
	Body   string // 正文（可为空）
}

// searchMemoryTimeout searchMemory 整体执行超时（含 embedding 调用与打分）。
// 超时后直接返回提示，避免智能体循环被一次搜索永远卡住。
const searchMemoryTimeout = 20 * time.Second

// handleSearchMemory 带超时护栏的 searchMemory 入口。
//
// 历史问题：每次 scope=chat 都会读全表 + 全量向量化，数据量一大就要发几百次
// embedding HTTP 请求，智能体循环就卡在这一步（表现为「一发消息就卡死」）。
// 现在两层防护：
//   1) 候选集合有上限（dao.DefaultCandidateLimit），关键词预筛 + 近期补充；
//   2) 整体执行超时（searchMemoryTimeout），超时即返回提示，不阻塞循环。
func handleSearchMemory(args map[string]any, userID string) (string, error) {
	type searchResult struct {
		text string
		err  error
	}
	ch := make(chan searchResult, 1)
	go func() {
		s, err := handleSearchMemoryInner(args, userID)
		ch <- searchResult{text: s, err: err}
	}()
	select {
	case r := <-ch:
		return r.text, r.err
	case <-time.After(searchMemoryTimeout):
		return fmt.Sprintf("searchMemory 执行超时（超过 %d 秒已中止本次搜索）。"+
			"请缩小 query 关键词、或改用更小的 scope（tools / servers / databases 通常很快）；"+
			"若 Embedding 服务不可用，语义检索会自动降级为关键词检索，稍后可重试。", int(searchMemoryTimeout.Seconds())), nil
	}
}

func handleSearchMemoryInner(args map[string]any, userID string) (string, error) {
	query := str(args, "query")
	if query == "" {
		return "缺少必填参数: query（搜索关键词）", nil
	}
	scope := str(args, "scope")
	if scope == "" {
		scope = "all"
	}

	// ---- 分页参数 ----
	offset := intVal(args, "offset")
	if offset < 0 {
		offset = 0
	}
	limit := intVal(args, "limit")
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}

	includeCurrent := boolVal(args, "current")

	// crossSession=true 时，chat 改为检索全部历史（含当前），与 collectChat 的
	// 「排除当前执行步骤」形成对照；去 session 化后历史统一在用户维度下。
	crossSession := boolVal(args, "cross_session")

	// 候选量：当前页所需 + 冗余，保证翻页时下层仍有足够结果可切。
	cand := offset + limit + searchCandidatePad

	// project_id 仅在 scope=projects（及 all 的项目部分）时生效：限定在某项目内检索变更记录（0=全部项目）。
	projectID := int64(intVal(args, "project_id"))

	// message_id 仅在 scope=history-step 时生效：按 user input 的消息 ID 精确回查该任务的步骤记录。
	// 未指定（<=0）时走关键词/语义全量检索。
	messageID := int64(intVal(args, "message_id"))

	// ---- 收集命中条目（不做任何裁剪） ----
	var items []searchItem
	switch scope {
	case "chat":
		if crossSession {
			items = collectHistory(query, cand)
		} else {
			items = collectChat(query, cand, includeCurrent)
		}
	case "history":
		items = collectHistory(query, maxHistoryLimit)
	case "history-user-input":
		items = collectHistoryUserInput(query, maxHistoryLimit)
	case "history-step":
		items = collectHistoryStep(query, maxHistoryLimit, messageID)
	case "tools":
		items = collectTools(query, cand)
	case "servers":
		items = collectServers(query, cand)
	case "databases":
		items = collectDatabases(query, cand)
	case "projects":
		items = collectProjects(query, cand, projectID)
	case "all":
		items = append(items, collectChat(query, cand, includeCurrent)...)
		items = append(items, collectServers(query, cand)...)
		items = append(items, collectDatabases(query, cand)...)
		items = append(items, collectTools(query, cand)...)
		items = append(items, collectProjects(query, cand, 0)...)
	default:
		return fmt.Sprintf("未知的搜索范围: %s（可选：all / chat / history / history-user-input / history-step / tools / servers / databases / projects）", scope), nil
	}

	if len(items) == 0 {
		scopeDesc := map[string]string{
			"all":       "全部范围",
			"chat":      "当前对话历史",
			"history":   "其他会话的步骤历史",
			"history-user-input": "其他会话的历史用户输入",
			"history-step":       "其他会话的历史步骤记录",
			"tools":     "可用工具",
			"servers":   "服务器",
			"databases": "数据库连接",
			"projects":  "项目变更记录",
		}[scope]
		if scope == "chat" && includeCurrent {
			scopeDesc = "当前对话（含本次执行步骤）"
		}
		if scope == "chat" && crossSession {
			scopeDesc = "其他会话的步骤历史"
		}
		return fmt.Sprintf("在%s中未找到与 %q 相关的内容。", scopeDesc, query), nil
	}

	return renderPage(items, offset, limit, scope, query), nil
}

// ======================== 分页渲染 ========================

// renderPage 按 offset/limit 切页并渲染，末尾附带分页元信息。
func renderPage(items []searchItem, offset, limit int, scope, query string) string {
	total := len(items)

	if offset >= total {
		return fmt.Sprintf(
			"搜索结果共 %d 条，已全部取完（请求 offset=%d，超出范围）。\n"+
				"如需重新查看，请从 offset=0 开始；如需更少范围，请缩小 query 或切换 scope。",
			total, offset,
		)
	}

	end := offset + limit
	if end > total {
		end = total
	}
	page := items[offset:end]

	var b strings.Builder
	fmt.Fprintf(&b, "找到 %d 条与 %q 相关的结果，本次返回第 %d-%d 条：\n", total, query, offset+1, end)

	for i, it := range page {
		fmt.Fprintf(&b, "\n[%d] %s\n", offset+i+1, it.Header)
		if it.Body != "" {
			b.WriteString(it.Body)
			if !strings.HasSuffix(it.Body, "\n") {
				b.WriteString("\n")
			}
		}
	}

	// ---- 分页元信息（让调用方能自主翻页取全量，无需任何截断） ----
	b.WriteString("\n--- 分页信息 ---\n")
	fmt.Fprintf(&b, "总数: %d | 本次: 第 %d-%d 条 | limit: %d | offset: %d | scope: %s\n",
		total, offset+1, end, limit, offset, scope)
	if end < total {
		fmt.Fprintf(&b, "还有 %d 条未返回。下一页请调用：searchMemory(query=%q, scope=%q, offset=%d, limit=%d)\n",
			total-end, query, scope, end, limit)
	} else {
		b.WriteString("已返回全部结果（无更多页）。\n")
	}

	return b.String()
}

// ======================== 各 scope 的收集实现 ========================
//
// 注意：这些函数只负责「产出条目」，不负责截断展示文本；
// 单条正文按原样保留（内容零丢失），分页由 renderPage 统一处理。

// collectChat 搜索对话消息 + 执行步骤（混合语义检索：向量 + 关键词）。
// includeCurrent=false 时只搜索历史用户输入的步骤，排除当前正在执行的步骤。
// 去 session 化：在固定用户维度（user_id='default'）下检索。
func collectChat(query string, cand int, includeCurrent bool) []searchItem {
	var excludeMsgID int64
	if !includeCurrent {
		excludeMsgID = dao.GetCurrentMessageID()
	}
	msgs := service.SearchChatMessagesHybrid(query, cand, excludeMsgID)
	steps := service.SearchExecutionLogsHybrid(query, cand, excludeMsgID)

	items := make([]searchItem, 0, len(msgs)+len(steps))

	roleLabel := func(r string) string {
		if r == "user" {
			return "用户"
		}
		return "助手"
	}
	for _, m := range msgs {
		items = append(items, searchItem{
			Scope:  "chat",
			Header: fmt.Sprintf("对话消息 · %s (%s)", roleLabel(m.Role), m.CreatedAt),
			Body:   m.Content,
		})
	}

	stepLabel := func(t string) string {
		switch t {
		case "think":
			return "思考"
		case "action":
			return "行动"
		case "observation":
			return "观察"
		case "error":
			return "错误"
		case "tool_result":
			return "工具结果"
		case "final_text":
			return "最终结果"
		default:
			return "事件"
		}
	}
	for _, s := range steps {
		var body strings.Builder
		if name := anyToString(s.ToolName); name != "" {
			fmt.Fprintf(&body, "工具: %s\n", name)
		}
		// tool_result 步骤：优先输出结构化识别结果（状态/操作/关键词/文件/存储状态）。
		// 原始结果已完整落库，这里按需回填全文，不再有任何长度裁剪。
		if s.EventType == "tool_result" {
			if meta := decodeToolResultMeta(anyToString(s.ResultMeta)); meta != nil {
				body.WriteString(meta.ToContextText())
				if meta.Stored {
					if raw := anyToString(s.Result); raw != "" {
						fmt.Fprintf(&body, "- 原始结果: %s\n", raw)
					}
				}
				items = append(items, searchItem{
					Scope:  "chat",
					Header: fmt.Sprintf("执行步骤 · %s (第 %d 轮, %s)", stepLabel(s.EventType), s.Round, s.CreatedAt),
					Body:   body.String(),
				})
				continue
			}
		}
		if c := anyToString(s.Content); c != "" {
			fmt.Fprintf(&body, "内容: %s\n", c)
		}
		if r := anyToString(s.Result); r != "" {
			fmt.Fprintf(&body, "结果: %s\n", r)
		}
		items = append(items, searchItem{
			Scope:  "chat",
			Header: fmt.Sprintf("执行步骤 · %s (第 %d 轮, %s)", stepLabel(s.EventType), s.Round, s.CreatedAt),
			Body:   body.String(),
		})
	}

	return items
}

// collectTools 语义搜索 MCP 工具（multilingual-e5-small 单引擎，name+description）
func collectTools(query string, cand int) []searchItem {
	pool := service.McpGetPool()
	cache := pool.GetToolEmbeddings()
	if len(cache) == 0 {
		return []searchItem{{Scope: "tools", Header: "当前无可用 MCP 工具。"}}
	}

	// 向量化查询
	queryVec := service.GetEmbeddingEngine().Embed(query)

	// 向量不可用时降级为关键词匹配
	if len(queryVec) == 0 {
		return collectToolsFallback(query, cache, cand)
	}

	// 混合语义检索：向量语义分 + 关键词过滤分（与 chat/servers/databases 口径一致）
	keywords := dao.SplitKeywords(query)
	type hit struct {
		tool  service.McpToolInfo
		score float64
	}
	hits := make([]hit, 0)
	for _, te := range cache {
		var vecScore float64
		if len(te.Embedding) > 0 {
			vecScore = service.CosineSimilarity(queryVec, te.Embedding)
		}
		text := te.Tool.Name + " " + te.Tool.Description
		kwScore, kwPassed := service.KeywordScoreForText(text, keywords)
		score, matched := service.HybridScore(vecScore, kwScore, kwPassed)
		if !matched {
			continue
		}
		hits = append(hits, hit{tool: te.Tool, score: score})
	}

	if len(hits) == 0 {
		return []searchItem{{
			Scope:  "tools",
			Header: fmt.Sprintf("未找到与 %q 相关的 MCP 工具。当前共 %d 个可用工具。", query, len(cache)),
		}}
	}

	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if cand > 0 && len(hits) > cand {
		hits = hits[:cand]
	}

	items := make([]searchItem, 0, len(hits))
	for _, h := range hits {
		var body strings.Builder
		body.WriteString(h.tool.Description)
		body.WriteString("\n")
		if h.tool.InputSchema != nil {
			if schemaJSON, err := json.Marshal(h.tool.InputSchema); err == nil {
				fmt.Fprintf(&body, "inputSchema: %s\n", string(schemaJSON))
			}
		}
		items = append(items, searchItem{
			Scope:  "tools",
			Header: fmt.Sprintf("%s [%s] (相关度 %.3f) · 通过 executeTool 调用", h.tool.Name, h.tool.ServerName, h.score),
			Body:   body.String(),
		})
	}
	return items
}

// collectToolsFallback BGE 不可用时的关键词匹配降级方案
func collectToolsFallback(query string, embeddings []service.ToolEmbedding, cand int) []searchItem {
	keywords := dao.SplitKeywords(query)
	var matched []service.McpToolInfo
	for _, te := range embeddings {
		text := strings.ToLower(te.Tool.Name + " " + te.Tool.Description)
		if len(keywords) == 0 || matchAnyKeyword(text, keywords) {
			matched = append(matched, te.Tool)
		}
	}
	if len(matched) == 0 {
		return []searchItem{{
			Scope:  "tools",
			Header: fmt.Sprintf("未找到与 %q 相关的 MCP 工具。当前共 %d 个可用工具。", query, len(embeddings)),
		}}
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].Name < matched[j].Name })
	if cand > 0 && len(matched) > cand {
		matched = matched[:cand]
	}

	items := make([]searchItem, 0, len(matched))
	for _, t := range matched {
		var body strings.Builder
		body.WriteString(t.Description)
		body.WriteString("\n")
		if t.InputSchema != nil {
			if schemaJSON, err := json.Marshal(t.InputSchema); err == nil {
				fmt.Fprintf(&body, "inputSchema: %s\n", string(schemaJSON))
			}
		}
		items = append(items, searchItem{
			Scope:  "tools",
			Header: fmt.Sprintf("%s [%s] · 通过 executeTool 调用", t.Name, t.ServerName),
			Body:   body.String(),
		})
	}
	return items
}

func matchAnyKeyword(text string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(text, kw) {
			return true
		}
	}
	return false
}

// collectServers 搜索服务器（混合语义检索：向量 + 关键词）
func collectServers(query string, cand int) []searchItem {
	servers, err := dao.ListServers()
	if err != nil {
		return []searchItem{{Scope: "servers", Header: "读取服务器列表失败: " + err.Error()}}
	}
	if len(servers) == 0 {
		return []searchItem{{Scope: "servers", Header: "暂无配置的服务器。"}}
	}

	hits, err := service.SearchServersHybrid(query, cand)
	if err != nil {
		return []searchItem{{Scope: "servers", Header: "搜索服务器失败: " + err.Error()}}
	}
	if len(hits) == 0 {
		return []searchItem{{Scope: "servers", Header: fmt.Sprintf("未找到与 %q 相关的服务器。", query)}}
	}

	items := make([]searchItem, 0, len(hits))
	for _, h := range hits {
		s := h.Server
		items = append(items, searchItem{
			Scope:  "servers",
			Header: fmt.Sprintf("[ID %d] %s (相关度 %.3f)", s.ID, s.Name, h.Score),
			Body: fmt.Sprintf("  地址: %s:%d\n  用户: %s (认证: %s)\n  描述: %s\n",
				s.Host, s.Port, s.Username, s.AuthType, orEmptyAny(s.Description)),
		})
	}
	return items
}

// collectDatabases 语义搜索已配置的数据库连接（使用 BGE 向量引擎）
func collectDatabases(query string, cand int) []searchItem {
	store := service.GetDbConnEmbeddingStore()
	cache := store.GetEmbeddings()

	if len(cache) == 0 {
		// 缓存为空（可能无连接或 BGE 未就绪），降级为关键词搜索
		return collectDatabasesFallback(query, cand)
	}

	// 向量化查询
	queryVec := service.GetEmbeddingEngine().Embed(query)

	// 向量不可用时降级为关键词匹配
	if len(queryVec) == 0 {
		return collectDatabasesFallback(query, cand)
	}

	const threshold = 0.2
	type hit struct {
		conn  dao.DbConnection
		score float64
	}
	hitsMap := make(map[int64]hit) // 用 map 去重（向量命中 + 关键词命中可能重复）

	// 1) 向量相似度匹配
	for _, ce := range cache {
		if len(ce.Embedding) == 0 {
			continue
		}
		s := service.CosineSimilarity(queryVec, ce.Embedding)
		if s > threshold {
			hitsMap[ce.Conn.ID] = hit{conn: ce.Conn, score: s}
		}
	}

	// 2) 同时用分词关键词辅助匹配，提高中文自然语言查询的召回率
	// 关键词匹配的 score 统一设为 threshold（低于向量匹配结果）
	keywords := dao.SplitKeywords(query)
	for _, kw := range keywords {
		keywordConns, err := dao.ListDbConnections(kw)
		if err != nil {
			continue
		}
		for _, c := range keywordConns {
			if _, exists := hitsMap[c.ID]; !exists {
				hitsMap[c.ID] = hit{conn: c, score: threshold}
			}
		}
	}

	if len(hitsMap) == 0 {
		return []searchItem{{
			Scope:  "databases",
			Header: fmt.Sprintf("未找到与 %q 相关的数据库连接。当前共 %d 个数据库连接。", query, len(cache)),
		}}
	}

	// 转为切片并排序：向量命中排前面，关键词命中排后面
	hits := make([]hit, 0, len(hitsMap))
	for _, h := range hitsMap {
		hits = append(hits, h)
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if cand > 0 && len(hits) > cand {
		hits = hits[:cand]
	}

	items := make([]searchItem, 0, len(hits))
	for _, h := range hits {
		items = append(items, searchItem{
			Scope:  "databases",
			Header: fmt.Sprintf("[ID %d] %s (相关度 %.3f)", h.conn.ID, h.conn.Name, h.score),
			Body: fmt.Sprintf("  类型: %s | 地址: %s:%d\n  数据库: %s | 用户: %s\n  描述: %s\n",
				h.conn.Type, h.conn.Host, h.conn.Port, h.conn.Database, h.conn.Username, orEmpty(h.conn.Description)),
		})
	}
	return items
}

// collectDatabasesFallback BGE 不可用时的关键词匹配降级方案
// 对查询做分词后逐个匹配，避免完整自然语言查询无法命中具体字段
func collectDatabasesFallback(query string, cand int) []searchItem {
	// 先用原始 query 尝试精确 LIKE 匹配
	conns, err := dao.ListDbConnections(query)
	if err != nil {
		return []searchItem{{Scope: "databases", Header: "读取数据库连接列表失败: " + err.Error()}}
	}

	// 如果未匹配到，对 query 分词后再逐个关键词匹配
	if len(conns) == 0 {
		keywords := dao.SplitKeywords(query)
		if len(keywords) > 0 {
			matchedMap := map[int64]dao.DbConnection{}
			for _, kw := range keywords {
				batch, err := dao.ListDbConnections(kw)
				if err != nil {
					continue
				}
				for _, c := range batch {
					if _, exists := matchedMap[c.ID]; !exists {
						matchedMap[c.ID] = c
					}
				}
			}
			for _, c := range matchedMap {
				conns = append(conns, c)
			}
		}
	}

	if len(conns) == 0 {
		return []searchItem{{Scope: "databases", Header: fmt.Sprintf("未找到与 %q 相关的数据库连接。", query)}}
	}

	items := []searchItem{}
	for _, c := range conns {
		items = append(items, searchItem{
			Scope:  "databases",
			Header: fmt.Sprintf("[ID %d] %s", c.ID, c.Name),
			Body: fmt.Sprintf("  类型: %s | 地址: %s:%d\n  数据库: %s | 用户: %s\n  描述: %s\n",
				c.Type, c.Host, c.Port, c.Database, c.Username, orEmpty(c.Description)),
		})
		if cand > 0 && len(items) >= cand {
			break
		}
	}
	return items
}

// collectProjects 项目变更记录混合检索（向量语义 + 关键词，复用 service 统一打分口径）。
// projectID > 0 时限定在某项目内检索；BGE 不可用时自动降级为纯关键词检索。
func collectProjects(query string, cand int, projectID int64) []searchItem {
	hits := service.SearchProjectChangesHybrid(query, cand, projectID)
	if len(hits) == 0 {
		return nil
	}
	items := make([]searchItem, 0, len(hits))
	for _, h := range hits {
		var b strings.Builder
		if h.ProjectName != "" {
			fmt.Fprintf(&b, "  项目: %s\n", h.ProjectName)
		}
		fmt.Fprintf(&b, "  类型: %s | 时间: %s（相关度 %d）\n", h.ChangeType, h.CreatedAt, h.Score)
		if s := anyStr(h.Version); s != "" {
			fmt.Fprintf(&b, "  版本: %s\n", s)
		}
		if s := anyStr(h.Author); s != "" {
			fmt.Fprintf(&b, "  作者: %s\n", s)
		}
		if s := anyStr(h.Impact); s != "" {
			fmt.Fprintf(&b, "  影响: %s\n", s)
		}
		if s := anyStr(h.RelatedFiles); s != "" {
			fmt.Fprintf(&b, "  文件: %s\n", s)
		}
		if s := anyStr(h.Tags); s != "" {
			fmt.Fprintf(&b, "  标签: %s\n", s)
		}
		if s := anyStr(h.Description); s != "" {
			fmt.Fprintf(&b, "  描述: %s\n", s)
		}
		items = append(items, searchItem{
			Scope:  "projects",
			Header: fmt.Sprintf("[ID %d] %s", h.ID, h.Title),
			Body:   b.String(),
		})
	}
	return items
}

// ======================== 辅助 ========================

func orEmpty(s string) string {
	if s == "" {
		return "(无)"
	}
	return s
}

func orEmptyAny(v any) string {
	if s, ok := v.(string); ok {
		return orEmpty(s)
	}
	return "(无)"
}

// anyToString 把 sql.NullString / []byte / string 统一成 string，空值返回 ""。
// dao.ExecutionLog 的字段类型是 any（可能是 nil、string、[]byte），直接 != "" 比较恒为 true，
// 必须先归一化，否则会把空值当成有内容输出。
func anyToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

// decodeToolResultMeta 把 execution_logs.result_meta 的 JSON 字符串还原为 ToolResultMeta。
// 解析失败返回 nil，调用方回退到原始 result 展示。
func decodeToolResultMeta(raw string) *service.ToolResultMeta {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	var meta service.ToolResultMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return nil
	}
	return &meta
}

// collectHistory 检索全部历史用户输入与执行步骤（跨会话经验复用，混合语义检索）。
// 去 session 化后统一在用户维度下检索全部历史（含当前）；
// 与 collectChat 的区别：collectHistory 不做「排除当前执行步骤」的过滤。
func collectHistory(query string, cand int) []searchItem {
	msgs := service.SearchChatMessagesHybrid(query, cand, 0)
	steps := service.SearchExecutionLogsHybrid(query, cand, 0)

	items := make([]searchItem, 0, len(msgs)+len(steps))

	for _, m := range msgs {
		items = append(items, searchItem{
			Scope:  "history",
			Header: fmt.Sprintf("历史用户输入 · 消息 %d (%s)", m.MessageID, m.CreatedAt),
			Body:   m.Content,
		})
	}

	stepLabel := func(t string) string {
		switch t {
		case "think":
			return "思考"
		case "action":
			return "行动"
		case "observation":
			return "观察"
		case "error":
			return "错误"
		case "tool_result":
			return "工具结果"
		case "final_text":
			return "最终结果"
		default:
			return "事件"
		}
	}
	for _, s := range steps {
		var body strings.Builder
		if s.ToolName != "" {
			fmt.Fprintf(&body, "工具: %s\n", s.ToolName)
		}
		if s.ToolArgs != "" {
			fmt.Fprintf(&body, "参数: %s\n", s.ToolArgs)
		}
		if s.Content != "" {
			fmt.Fprintf(&body, "内容: %s\n", s.Content)
		}
		if s.ResultSummary != "" {
			fmt.Fprintf(&body, "结果摘要: %s\n", s.ResultSummary)
		}
		if s.Result != "" {
			fmt.Fprintf(&body, "结果: %s\n", s.Result)
		}
		if s.Error != "" {
			fmt.Fprintf(&body, "错误: %s\n", s.Error)
		}
		items = append(items, searchItem{
			Scope:  "history",
			Header: fmt.Sprintf("历史步骤 · %s · 第 %d 轮 (%s)", stepLabel(s.EventType), s.Round, s.CreatedAt),
			Body:   body.String(),
		})
	}

	if len(items) == 0 {
		return []searchItem{{
			Scope:  "history",
			Header: fmt.Sprintf("未在其他会话中找到与 %q 相关的历史步骤。", query),
		}}
	}
	return items
}
// collectHistoryUserInput 仅检索历史用户输入（chat_messages 中 role=user 的任务输入）。
// 供 scope=history-user-input 使用；分页返回前 50 条（由调用方传入 limit）。
func collectHistoryUserInput(query string, limit int) []searchItem {
	if limit <= 0 {
		limit = maxHistoryLimit
	}
	msgs := service.SearchChatMessagesHybrid(query, limit, 0)
	items := make([]searchItem, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != "user" {
			continue
		}
		items = append(items, searchItem{
			Scope:  "history-user-input",
			Header: fmt.Sprintf("历史用户输入 · 消息 %d (%s)", m.MessageID, m.CreatedAt),
			Body:   m.Content,
		})
	}
	if len(items) == 0 {
		return []searchItem{{
			Scope:  "history-user-input",
			Header: fmt.Sprintf("未在其他会话中找到与 %q 相关的历史用户输入。", query),
		}}
	}
	return items
}

// collectHistoryStep 检索历史步骤记录（execution_logs）。
// 支持两种模式：
//   - messageID > 0：按 user input 的消息 ID 精确回查该任务的全部步骤（不分关键词，按 id 倒序）；
//   - messageID <= 0：关键词/语义全量检索。
// 供 scope=history-step 使用；分页返回前 50 条（由调用方传入 limit）。
func collectHistoryStep(query string, limit int, messageID int64) []searchItem {
	if limit <= 0 {
		limit = maxHistoryLimit
	}
	var steps []dao.StepHit
	if messageID > 0 {
		steps = dao.ListExecutionLogsByMessageID(messageID, limit)
	} else {
		steps = service.SearchExecutionLogsHybrid(query, limit, 0)
	}

	stepLabel := func(t string) string {
		switch t {
		case "think":
			return "思考"
		case "action":
			return "行动"
		case "observation":
			return "观察"
		case "error":
			return "错误"
		case "tool_result":
			return "工具结果"
		case "final_text":
			return "最终结果"
		default:
			return "事件"
		}
	}

	items := make([]searchItem, 0, len(steps))
	for _, s := range steps {
		var body strings.Builder
		if s.ToolName != "" {
			fmt.Fprintf(&body, "工具: %s\n", s.ToolName)
		}
		if s.ToolArgs != "" {
			fmt.Fprintf(&body, "参数: %s\n", s.ToolArgs)
		}
		if s.Content != "" {
			fmt.Fprintf(&body, "内容: %s\n", s.Content)
		}
		if s.ResultSummary != "" {
			fmt.Fprintf(&body, "结果摘要: %s\n", s.ResultSummary)
		}
		if s.Result != "" {
			fmt.Fprintf(&body, "结果: %s\n", s.Result)
		}
		if s.Error != "" {
			fmt.Fprintf(&body, "错误: %s\n", s.Error)
		}
		msgTag := ""
		if s.MessageID > 0 {
			msgTag = fmt.Sprintf(" · 消息 %d", s.MessageID)
		}
		items = append(items, searchItem{
			Scope:  "history-step",
			Header: fmt.Sprintf("历史步骤 · %s · 第 %d 轮%s (%s)", stepLabel(s.EventType), s.Round, msgTag, s.CreatedAt),
			Body:   body.String(),
		})
	}
	if len(items) == 0 {
		if messageID > 0 {
			return []searchItem{{
				Scope:  "history-step",
				Header: fmt.Sprintf("未找到消息 %d 对应的历史步骤记录。", messageID),
			}}
		}
		return []searchItem{{
			Scope:  "history-step",
			Header: fmt.Sprintf("未在其他会话中找到与 %q 相关的历史步骤。", query),
		}}
	}
	return items
}


// shortUserID 会话 ID 过长时截断展示，便于结果中区分来源会话。
func shortUserID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12] + "…"
}