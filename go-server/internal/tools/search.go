package tools

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== searchMemory 多维度搜索 ========================

func handleSearchMemory(args map[string]any, sessionID string) (string, error) {
	query := str(args, "query")
	if query == "" {
		return "缺少必填参数: query（搜索关键词）", nil
	}
	scope := str(args, "scope")
	if scope == "" {
		scope = "all"
	}
	limit := intVal(args, "limit")
	if limit <= 0 {
		limit = 5
	}
	includeCurrent := boolVal(args, "current")

	switch scope {
	case "chat":
		return searchChat(query, sessionID, limit, includeCurrent), nil
	case "tools":
		return searchTools(query), nil
	case "servers":
		return searchServers(query, limit), nil
	case "databases":
		return searchDatabases(query, limit), nil
	case "all":
		var b strings.Builder
		b.WriteString("=== 对话与步骤 ===\n")
		b.WriteString(searchChat(query, sessionID, limit, includeCurrent))
		b.WriteString("\n\n=== 服务器 ===\n")
		b.WriteString(searchServers(query, limit))
		b.WriteString("\n\n=== 数据库连接 ===\n")
		b.WriteString(searchDatabases(query, limit))
		return b.String(), nil
	}
	return fmt.Sprintf("未知的搜索范围: %s", scope), nil
}

// searchChat 搜索当前会话的对话消息 + 执行步骤，按时间排序（最近的在前）
// includeCurrent=false 时只搜索历史用户输入的步骤，排除当前正在执行的步骤
func searchChat(query, sessionID string, limit int, includeCurrent bool) string {
	if sessionID == "" {
		return "缺少会话上下文（sessionId 为空），无法检索对话。"
	}

	msgs, steps, err := dao.SearchChatUnified(query, sessionID, limit, includeCurrent)
	if err != nil {
		return "搜索对话失败: " + err.Error()
	}
	if len(msgs) == 0 && len(steps) == 0 {
		scopeDesc := "历史对话"
		if includeCurrent {
			scopeDesc = "对话"
		}
		return fmt.Sprintf("当前会话%s中未找到与\"%s\"相关的内容。", scopeDesc, query)
	}

	var b strings.Builder

	// 对话消息部分
	if len(msgs) > 0 {
		roleLabel := func(r string) string {
			if r == "user" {
				return "用户"
			}
			return "助手"
		}
		fmt.Fprintf(&b, "--- 对话消息 (%d 条) ---\n", len(msgs))
		for i, m := range msgs {
			fmt.Fprintf(&b, "\n[%d] %s (%s)\n", i+1, roleLabel(m.Role), m.CreatedAt)
			fmt.Fprintf(&b, "%s\n", truncateRunes(m.Content, 500))
		}
	}

	// 执行步骤部分
	if len(steps) > 0 {
		roleLabel := func(t string) string {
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
		if len(msgs) > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "--- 执行步骤 (%d 条) ---\n", len(steps))
		for i, s := range steps {
			fmt.Fprintf(&b, "\n[%d] %s (第 %d 轮, %s)\n", i+1, roleLabel(s.EventType), s.Round, s.CreatedAt)
			if name := anyToString(s.ToolName); name != "" {
				fmt.Fprintf(&b, "工具: %s\n", name)
			}
			// tool_result 步骤：优先输出结构化识别结果（状态/操作/关键词/文件/存储状态），
			// 而不是原始 Result——原始结果在 stored=false 时已被丢弃，输出它只会误导。
			if s.EventType == "tool_result" {
				if meta := decodeToolResultMeta(anyToString(s.ResultMeta)); meta != nil {
					b.WriteString(meta.ToContextText())
					// 仅当原始结果确实已存储时才回填，避免把「已丢弃」误当成「空结果」
					if meta.Stored {
						if raw := anyToString(s.Result); raw != "" {
							fmt.Fprintf(&b, "- 原始结果: %s\n", truncateRunes(raw, 1500))
						}
					}
					continue
				}
			}
			if c := anyToString(s.Content); c != "" {
				fmt.Fprintf(&b, "内容: %s\n", truncateRunes(c, 500))
			}
			if r := anyToString(s.Result); r != "" {
				fmt.Fprintf(&b, "结果: %s\n", truncateRunes(r, 1000))
			}
		}
	}

	return b.String()
}

// searchTools 语义搜索 MCP 工具（multilingual-e5-small 单引擎，name+description）
func searchTools(query string) string {
	pool := service.McpGetPool()
	cache := pool.GetToolEmbeddings()
	if len(cache) == 0 {
		return "当前无可用 MCP 工具。"
	}

	// 向量化查询
	queryVec := service.GetEmbeddingEngine().Embed(query)

	// 向量不可用时降级为关键词匹配
	if len(queryVec) == 0 {
		return searchToolsFallback(query, cache)
	}

	const threshold = 0.2
	type hit struct {
		tool  service.McpToolInfo
		score float64
	}
	hits := make([]hit, 0)
	for _, te := range cache {
		if len(te.Embedding) == 0 {
			continue
		}
		s := service.CosineSimilarity(queryVec, te.Embedding)
		if s > threshold {
			hits = append(hits, hit{tool: te.Tool, score: s})
		}
	}

	if len(hits) == 0 {
		return fmt.Sprintf("未找到与\"%s\"相关的 MCP 工具。当前共 %d 个可用工具。", query, len(cache))
	}

	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })

	var b strings.Builder
	fmt.Fprintf(&b, "找到 %d 个相关 MCP 工具（通过 executeTool 调用）：\n\n", len(hits))
	for _, h := range hits {
		fmt.Fprintf(&b, "- %s [%s] (相关度 %.3f): %s\n", h.tool.Name, h.tool.ServerName, h.score, h.tool.Description)
		if h.tool.InputSchema != nil {
			schemaJSON, _ := json.Marshal(h.tool.InputSchema)
			fmt.Fprintf(&b, "  inputSchema: %s\n", string(schemaJSON))
		}
	}
	return b.String()
}

// searchToolsFallback BGE 不可用时的关键词匹配降级方案
func searchToolsFallback(query string, embeddings []service.ToolEmbedding) string {
	keywords := dao.SplitKeywords(query)
	var matched []service.McpToolInfo
	for _, te := range embeddings {
		text := strings.ToLower(te.Tool.Name + " " + te.Tool.Description)
		if len(keywords) == 0 || matchAnyKeyword(text, keywords) {
			matched = append(matched, te.Tool)
		}
	}
	if len(matched) == 0 {
		return fmt.Sprintf("未找到与\"%s\"相关的 MCP 工具。当前共 %d 个可用工具。", query, len(embeddings))
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].Name < matched[j].Name })
	var b strings.Builder
	fmt.Fprintf(&b, "找到 %d 个相关 MCP 工具（通过 executeTool 调用）：\n\n", len(matched))
	for _, t := range matched {
		fmt.Fprintf(&b, "- %s [%s]: %s\n", t.Name, t.ServerName, t.Description)
		if t.InputSchema != nil {
			schemaJSON, _ := json.Marshal(t.InputSchema)
			fmt.Fprintf(&b, "  inputSchema: %s\n", string(schemaJSON))
		}
	}
	return b.String()
}

func matchAnyKeyword(text string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(text, kw) {
			return true
		}
	}
	return false
}

// searchServers 搜索服务器
func searchServers(query string, limit int) string {
	servers, err := dao.ListServers()
	if err != nil {
		return "读取服务器列表失败: " + err.Error()
	}
	if len(servers) == 0 {
		return "暂无配置的服务器。"
	}

	keywords := dao.SplitKeywords(query)
	var b strings.Builder
	count := 0
	for _, s := range servers {
		text := strings.ToLower(s.Name + " " + s.Host + " " + orEmptyAny(s.Description))
		matched := len(keywords) == 0
		for _, kw := range keywords {
			if strings.Contains(text, kw) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		fmt.Fprintf(&b, "- [ID %d] %s\n  地址: %s:%d\n  用户: %s (认证: %s)\n  描述: %s\n",
			s.ID, s.Name, s.Host, s.Port, s.Username, s.AuthType, orEmptyAny(s.Description))
		count++
		if count >= limit {
			break
		}
	}
	if count == 0 {
		return fmt.Sprintf("未找到与\"%s\"相关的服务器。", query)
	}
	return b.String()
}

// searchDatabases 语义搜索已配置的数据库连接（使用 BGE 向量引擎）
func searchDatabases(query string, limit int) string {
	store := service.GetDbConnEmbeddingStore()
	cache := store.GetEmbeddings()

	if len(cache) == 0 {
		// 缓存为空（可能无连接或 BGE 未就绪），降级为关键词搜索
		return searchDatabasesFallback(query, limit)
	}

	// 向量化查询
	queryVec := service.GetEmbeddingEngine().Embed(query)

	// 向量不可用时降级为关键词匹配
	if len(queryVec) == 0 {
		return searchDatabasesFallback(query, limit)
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
		return fmt.Sprintf("未找到与\"%s\"相关的数据库连接。当前共 %d 个数据库连接。", query, len(cache))
	}

	// 转为切片并排序：向量命中排前面，关键词命中排后面
	hits := make([]hit, 0, len(hitsMap))
	for _, h := range hitsMap {
		hits = append(hits, h)
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}

	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "- [ID %d] %s (相关度 %.3f)\n  类型: %s | 地址: %s:%d\n  数据库: %s | 用户: %s\n  描述: %s\n",
			h.conn.ID, h.conn.Name, h.score, h.conn.Type, h.conn.Host, h.conn.Port,
			h.conn.Database, h.conn.Username, orEmpty(h.conn.Description))
	}
	return b.String()
}

// searchDatabasesFallback BGE 不可用时的关键词匹配降级方案
// 对查询做分词后逐个匹配，避免完整自然语言查询无法命中具体字段
func searchDatabasesFallback(query string, limit int) string {
	// 先用原始 query 尝试精确 LIKE 匹配
	conns, err := dao.ListDbConnections(query)
	if err != nil {
		return "读取数据库连接列表失败: " + err.Error()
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
		return fmt.Sprintf("未找到与\"%s\"相关的数据库连接。", query)
	}

	var b strings.Builder
	count := 0
	for _, c := range conns {
		fmt.Fprintf(&b, "- [ID %d] %s\n  类型: %s | 地址: %s:%d\n  数据库: %s | 用户: %s\n  描述: %s\n",
			c.ID, c.Name, c.Type, c.Host, c.Port, c.Database, c.Username, orEmpty(c.Description))
		count++
		if count >= limit {
			break
		}
	}
	return b.String()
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