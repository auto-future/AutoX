package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AutoX/go-server/internal/config"
)

// ======================== 工具结果识别（tool_result step） ========================
//
// 设计目标：把「工具原始返回」转换成一段结构化、可检索、可展示的元信息，
// 以 tool_result step 的形式写入 execution_logs 并回填上下文。
//
// 为什么要做这件事：
//   1. 工具原始结果可能极长（读取 3MB 源码、拉取整段日志），直接塞进上下文会
//      瞬间打满 token 预算，也会让 searchMemory 检索到大量噪声。
//   2. 长文本/文件内容保留价值极低但占用极高——真正需要的是「读了哪个文件、
//      什么操作、结论是什么、关键词是什么」。
//   3. 因此引入「是否存储」判定：短结果照常存储（可检索）；长结果只保留摘要，
//      标记 stored=false，此时记忆检索不到原始内容，必须重新读取。
//
// 识别策略分两层：
//   - 规则层（默认，零成本、零延迟、完全可复现）：
//     工具名→操作类型、参数/结果→文件路径、结果→状态与关键词。
//   - LLM 层（可选增强）：把「工具名 + 参数 + 结果前 N 字符」交给模型做结构化
//     识别，失败自动降级到规则层。默认关闭，避免每次工具调用都多打一次模型。

const (
	// ToolResultStoreThreshold 原始结果存储阈值（字符数）。
	// 结果长度 <= 阈值时视为「短结果」，原始内容照常落库，可通过 searchMemory 检索；
	// 超过阈值时视为「长结果」，只保留摘要，stored=false，需重新读取。
	ToolResultStoreThreshold = 4000

	// toolResultSummaryMaxChars 摘要最大字符数（stored=false 时唯一可检索内容）
	toolResultSummaryMaxChars = 600

	// toolResultKeywordLimit 关键词数量上限
	toolResultKeywordLimit = 8

	// toolResultKeywordMaxRunes 单个关键词的字符数上限。
	// 正则对连续字母会贪婪匹配成超长 token（如 base64、压缩日志），
	// 超过该长度的片段不是「关键词」而是原文，必须丢弃，否则摘要/关键词会变相回填原始内容。
	toolResultKeywordMaxRunes = 32

	// 识别模型输入不再限制字符数（固定偏移用的常量已移除）

	// toolResultLLMTimeout LLM 识别的超时上限。
	// 识别是「锦上添花」，绝不能拖慢智能体主循环：超过该时长直接降级到规则层结果。
	toolResultLLMTimeout = 20 * time.Second
)

// FileRef 工具结果涉及的单个文件
// 示例：{"path":"src/views/AiChat.vue","fileType":"vue","operation":"edit"}
type FileRef struct {
	Path      string `json:"path"`      // 文件路径（尽量保留工具返回时的原始形态）
	FileType  string `json:"fileType"`  // 文件类型（由扩展名推断：go/ts/vue/md/json/...，未知为 other）
	Operation string `json:"operation"` // 对该文件的操作：read/write/edit/delete/execute
}

// ToolResultMeta 工具结果的结构化识别结果（tool_result step 的载荷）
//
// 该结构同时用于：
//   - 持久化到 execution_logs 的 result_* 列
//   - 通过 StreamEvent 推送给前端展示
//   - 回填给 LLM 的上下文（用 ToContextText 生成紧凑文本）
type ToolResultMeta struct {
	ToolName  string    `json:"toolName"`  // 工具名称（真实底层工具名，非 executeTool）
	Keywords  []string  `json:"keywords"`  // 工具结果关键词
	Status    string    `json:"status"`    // 结果状态：success | failure | partial | empty
	Summary   string    `json:"summary"`   // 结果摘要（LLM 识别 / 规则提取）
	HasFiles  bool      `json:"hasFiles"`  // 是否涉及文件
	Files     []FileRef `json:"files"`     // 涉及的文件列表
	FileTypes []string  `json:"fileTypes"` // 涉及的文件类型（去重）
	Operation string    `json:"operation"` // 操作类型：read|write|edit|delete|execute|query|search|wait|other

	// 原始结果存储信息
	Stored    bool `json:"stored"`    // 原始结果是否已存储（当前恒为 true：原始内容一律落库）
	RawSize   int  `json:"rawSize"`   // 原始结果字符数
	Truncated bool `json:"truncated"` // 原始结果是否被丢弃（当前恒为 false）

	// Raw 原始工具输出全文。
	// 用途：持久化到 execution_logs.result，保证 searchMemory 能检索到完整内容。
	// json:"-"：不下发给前端、也不写入 result_meta（避免重复占体积）。
	Raw string `json:"-"`

	// Analyzer 识别来源：rule | llm
	Analyzer string `json:"analyzer"`
}

// ======================== 操作类型映射 ========================

// toolOperationMap 工具名 → 操作类型
// 采用前缀/包含匹配，未命中时回退到 other。
var toolOperationMap = []struct {
	pattern   string
	operation string
}{
	// 读
	{"read_file", "read"},
	{"read_binary_file", "read"},
	{"list_directory", "read"},
	{"file_info", "read"},
	{"find_files", "read"},
	{"search_files", "read"},
	{"grep", "read"},
	// 写
	{"write_file", "write"},
	{"insert_file_lines", "write"},
	{"create_file", "write"},
	// 改
	{"edit_file_lines", "edit"},
	{"replace_in_file", "edit"},
	{"apply_patch", "edit"},
	// 删
	{"delete_file", "delete"},
	{"delete_file_lines", "delete"},
	// 执行
	{"shell", "execute"},
	{"execute_command", "execute"},
	{"run_command", "execute"},
	{"process", "execute"},
	{"ssh", "execute"},
	// 查询
	{"query", "query"},
	{"db_query", "query"},
	{"database", "query"},
	// 检索
	{"search", "search"},
	{"search_memory", "search"},
	{"searchMemory", "search"},
	// 等待
	{"wait_for", "wait"},
}

// resolveOperation 根据工具名推断操作类型
func resolveOperation(toolName string) string {
	lower := strings.ToLower(toolName)
	for _, m := range toolOperationMap {
		if strings.Contains(lower, strings.ToLower(m.pattern)) {
			return m.operation
		}
	}
	return "other"
}

// ======================== 文件类型推断 ========================

// fileTypeByExt 扩展名 → 文件类型（尽量贴近开发者习惯叫法）
var fileTypeByExt = map[string]string{
	".go": "go", ".ts": "ts", ".tsx": "tsx", ".js": "js", ".jsx": "jsx",
	".vue": "vue", ".py": "python", ".java": "java", ".kt": "kotlin",
	".rs": "rust", ".c": "c", ".h": "c", ".cpp": "cpp", ".hpp": "cpp",
	".cs": "csharp", ".rb": "ruby", ".php": "php", ".swift": "swift",
	".sql": "sql", ".sh": "shell", ".ps1": "powershell", ".bat": "batch",
	".md": "markdown", ".txt": "text", ".json": "json", ".yaml": "yaml",
	".yml": "yaml", ".toml": "toml", ".xml": "xml", ".html": "html",
	".css": "css", ".scss": "scss", ".less": "less", ".log": "log",
	".png": "image", ".jpg": "image", ".jpeg": "image", ".gif": "image",
	".svg": "image", ".webp": "image", ".ico": "image",
	".pdf": "pdf", ".docx": "document", ".xlsx": "spreadsheet",
	".zip": "archive", ".tar": "archive", ".gz": "archive", ".7z": "archive",
	".exe": "binary", ".dll": "binary", ".so": "binary", ".db": "database",
}

// inferFileType 由扩展名推断文件类型
func inferFileType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return "other"
	}
	if t, ok := fileTypeByExt[ext]; ok {
		return t
	}
	return strings.TrimPrefix(ext, ".")
}

// ======================== 文件路径提取 ========================

// pathArgKeys 参数中可能承载文件路径的 key（按优先级）
var pathArgKeys = []string{"path", "file_path", "filepath", "file", "target", "source", "dest", "destination"}

// filePathPattern 从工具结果文本中提取「像文件路径」的片段。
// 只匹配带扩展名的路径，避免把普通英文单词误判为文件。
var filePathPattern = regexp.MustCompile(`[A-Za-z]:[\\/][^\s"'<>|*?]+\.[A-Za-z0-9]{1,8}|(?:[\w.\-]+[\\/])+[\w.\-]+\.[A-Za-z0-9]{1,8}`)

// extractFilesFromArgs 从工具参数中提取文件
func extractFilesFromArgs(args map[string]any, operation string) []FileRef {
	if len(args) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := []FileRef{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		// 过滤明显的非路径（太短或没有扩展名）
		if filepath.Ext(p) == "" {
			return
		}
		seen[p] = true
		out = append(out, FileRef{Path: p, FileType: inferFileType(p), Operation: operation})
	}

	for _, k := range pathArgKeys {
		if v, ok := args[k]; ok {
			if s, ok := v.(string); ok {
				add(s)
			}
		}
	}
	return out
}

// extractFilesFromResult 从工具结果文本中提取文件路径（补充参数里没有的信息）
func extractFilesFromResult(result string, operation string, existing map[string]bool) []FileRef {
	if result == "" || len(result) > 200000 {
		return nil
	}
	matches := filePathPattern.FindAllString(result, 40)
	if len(matches) == 0 {
		return nil
	}
	out := []FileRef{}
	for _, m := range matches {
		m = strings.TrimSpace(m)
		if m == "" || existing[m] {
			continue
		}
		existing[m] = true
		out = append(out, FileRef{Path: m, FileType: inferFileType(m), Operation: operation})
		if len(out) >= 10 {
			break
		}
	}
	return out
}

// ======================== 状态判定 ========================

// toolResultSuccessPrompt 让模型只判断「这次工具调用是否成功」，只输出 true / false。
// max_tokens 固定为 10（见 ToolResultSuccessMaxTokens）。
const toolResultSuccessPrompt = `你是工具调用结果判定器。根据给定的工具调用信息与返回结果，判断这次工具调用是否成功。
只输出一个词：true 或 false。不要输出任何解释、标点或其它文字。
判断标准：
- 工具正常返回了有效结果（无报错、无失败信息、未提示参数缺失/工具不存在/权限不足）=> true
- 抛出错误、返回失败/异常信息、明显的未执行成功 => false
`

// ToolResultSuccessMaxTokens 成功判定调用的 max_tokens 上限。
const ToolResultSuccessMaxTokens = 10

// resolveStatus 判定工具结果状态。
//
// 注意：此处不再使用关键字过滤（已删除），只做「是否有执行错误 / 是否空输出」的
// 客观兜底判定；真正的成功与否由 LLM 判定，见 JudgeToolResultSuccess。
func resolveStatus(result string, err error) string {
	if err != nil {
		return "failure"
	}
	if strings.TrimSpace(result) == "" {
		return "empty"
	}
	return "success"
}

// parseBoolReply 解析模型返回的 true / false（容错处理大小写、首尾空白与常见包装）。
func parseBoolReply(content string) (bool, bool) {
	s := strings.ToLower(strings.TrimSpace(content))
	s = strings.Trim(s, "`\"' \n\r\t")
	if s == "true" || strings.HasPrefix(s, "true") {
		return true, true
	}
	if s == "false" || strings.HasPrefix(s, "false") {
		return false, true
	}
	return false, false
}

// JudgeToolResultSuccess 调用 LLM 判断工具调用是否成功，返回 true / false。
//
// 判定调用限制 max_tokens = ToolResultSuccessMaxTokens(10)，只让模型回一个词。
// 场景兜底：
//   - 存在执行错误（err != nil）→ 直接 false，无需模型
//   - 无可用模型 / 调用失败 / 返回无法解析 → 退化为「成功」(true)，
//     避免判定本身出问题时把成功的工具调用误记为失败。
func JudgeToolResultSuccess(ctx context.Context, client *LLMClient, toolName string, args map[string]any, result string, callErr error) bool {
	if callErr != nil {
		return false
	}
	if client == nil {
		return true
	}

	llmCtx, cancel := context.WithTimeout(ctx, toolResultLLMTimeout)
	defer cancel()

	argsJSON, _ := json.Marshal(args)
	userMsg := fmt.Sprintf("工具名：%s\n参数：%s\n结果：\n%s", toolName, string(argsJSON), result)

	resp, err := client.ChatWithMaxTokens(llmCtx, []ChatMessage{
		{Role: "system", Content: toolResultSuccessPrompt},
		{Role: "user", Content: userMsg},
	}, ToolResultSuccessMaxTokens)
	if err != nil || resp == nil {
		return true
	}
	ok, parsed := parseBoolReply(resp.Content)
	if !parsed {
		return true
	}
	return ok
}

// ======================== 关键词提取 ========================

// keywordPattern 提取有检索价值的片段：标识符 / 路径 / 错误码 / 版本号
var keywordPattern = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{2,}|[\x{4e00}-\x{9fa5}]{2,8}`)

// 常见无检索价值的高频词（避免关键词被噪声占满）
var keywordNoise = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "this": true, "that": true,
	"from": true, "have": true, "will": true, "http": true, "https": true,
	"true": true, "false": true, "null": true, "nil": true, "func": true,
	"return": true, "string": true, "error": true, "int": true, "var": true,
	"const": true, "type": true, "package": true, "import": true,
	"的": true, "了": true, "是": true, "在": true, "和": true, "与": true,
}

// extractKeywords 从结果中提取关键词（按出现频次排序，取前 N 个）
func extractKeywords(result string) []string {
	if result == "" {
		return nil
	}
	// 只取前 20000 字符，避免超长结果拖慢正则
	sample := result
	if len(sample) > 20000 {
		sample = sample[:20000]
	}

	counts := map[string]int{}
	order := []string{}
	for _, m := range keywordPattern.FindAllString(sample, 400) {
		lower := strings.ToLower(m)
		if keywordNoise[lower] {
			continue
		}
		// 关键词必须有长度上界：正则对连续字母（如 "yyyyy…"）会贪婪匹配成一个超长 token，
		// 若不限制，关键词会变成原文片段直接塞回上下文，等于绕过存储阈值。
		runeLen := utf8.RuneCountInString(m)
		if runeLen < 2 {
			continue
		}
		if runeLen > toolResultKeywordMaxRunes {
			continue
		}
		if counts[lower] == 0 {
			order = append(order, m)
		}
		counts[lower]++
	}

	// 按频次降序、首次出现顺序升序
	sort.SliceStable(order, func(i, j int) bool {
		ci, cj := counts[strings.ToLower(order[i])], counts[strings.ToLower(order[j])]
		if ci != cj {
			return ci > cj
		}
		return false
	})

	if len(order) > toolResultKeywordLimit {
		order = order[:toolResultKeywordLimit]
	}
	return order
}

// ======================== 摘要生成 ========================

// buildSummary 生成结果摘要（保留头尾，中间省略）
func buildSummary(result string) string {
	trimmed := strings.TrimSpace(result)
	if trimmed == "" {
		return "（无输出）"
	}
	runes := []rune(trimmed)
	if len(runes) <= toolResultSummaryMaxChars {
		return trimmed
	}
	head := toolResultSummaryMaxChars * 7 / 10
	tail := toolResultSummaryMaxChars - head - 20
	if tail < 0 {
		tail = 0
	}
	omitted := len(runes) - head - tail
	// 说明：摘要只用于「摘要展示 / 检索索引」，原始内容始终完整落库，可按需检索全文。
	const storedHint = "（全文已存库，可用 searchMemory 检索完整内容）"
	if tail == 0 {
		return fmt.Sprintf("%s…（省略 %d 字符）%s", string(runes[:head]), omitted, storedHint)
	}
	return fmt.Sprintf("%s…（省略 %d 字符）…%s%s", string(runes[:head]), omitted, string(runes[len(runes)-tail:]), storedHint)
}

// ======================== 规则分析入口 ========================

// AnalyzeToolResult 对工具结果做规则识别（零成本、零延迟）。
// 所有字段都由工具名、参数、结果本身推导，完全可复现。
func AnalyzeToolResult(toolName string, args map[string]any, result string, err error) *ToolResultMeta {
	operation := resolveOperation(toolName)
	status := resolveStatus(result, err)
	rawSize := utf8.RuneCountInString(result)

	// 文件：先取参数里的（最准），再从结果里补
	files := extractFilesFromArgs(args, operation)
	seen := map[string]bool{}
	for _, f := range files {
		seen[f.Path] = true
	}
	files = append(files, extractFilesFromResult(result, operation, seen)...)

	fileTypes := []string{}
	typeSeen := map[string]bool{}
	for _, f := range files {
		if !typeSeen[f.FileType] {
			typeSeen[f.FileType] = true
			fileTypes = append(fileTypes, f.FileType)
		}
	}

	// 原始结果一律落库：不再因长度超阈值而「丢弃」。
	// 超长结果只影响「是否整段回填上下文」，不影响持久化与 searchMemory 检索。
	stored := true

	meta := &ToolResultMeta{
		ToolName:  toolName,
		Keywords:  extractKeywords(result),
		Status:    status,
		Summary:   buildSummary(result),
		HasFiles:  len(files) > 0,
		Files:     files,
		FileTypes: fileTypes,
		Operation: operation,
		Stored:    stored,
		RawSize:   rawSize,
		Truncated: !stored,
		Analyzer:  "rule",
		Raw:       result,
	}

	// 长结果：摘要只是索引，原始内容已完整落库，必须明确告知可检索全文，
	// 否则 LLM 会误以为摘要就是全部（旧实现此时会「丢弃」原始内容）。
	if rawSize > ToolResultStoreThreshold {
		meta.Summary = fmt.Sprintf("%s\n\n[长结果] 原始结果共 %d 字符，已完整存储，可通过 searchMemory 检索全文。",
			meta.Summary, rawSize)
	}

	return meta
}

// ======================== LLM 增强识别（可选） ========================

// llmAnalyzePrompt 让模型把工具结果压成结构化 JSON。
// 要求严格 JSON、字段固定，便于解析；失败时上层自动降级到规则。
const llmAnalyzePrompt = `你是工具结果结构化识别器。请根据给定的工具调用信息，输出**严格 JSON**（不要 markdown 代码块、不要任何解释），字段如下：
{
  "keywords": ["不超过8个关键词"],
  "status": "success|failure|partial|empty",
  "summary": "一句话说明这次工具调用的结论（不超过600字）",
  "operation": "read|write|edit|delete|execute|query|search|wait|other",
  "hasFiles": true|false,
  "files": [{"path":"文件路径","fileType":"go|ts|vue|md|json|...","operation":"read|write|edit|delete|execute"}],
  "fileTypes": ["去重后的文件类型"]
}
要求：
- 只输出 JSON，不要输出任何其它内容。
- files 只列出结果中真实出现、且确实被操作的文件，最多 10 个。
- summary 要写清「做了什么、结果如何」，不要复述原文。`

// toolResultLLMSkipTools 无需 LLM 识别的工具（结果本身就是结构化/约定的，规则层已足够）。
//
// 跳过这些工具可以省掉绝大多数模型调用：think / finish_task / wait_for 每轮都可能出现，
// 而它们的「结果」是智能体自己的输出，再做一次模型摘要没有信息增量。
var toolResultLLMSkipTools = map[string]bool{
	"think":       true,
	"finish_task": true,
	"wait_for":    true,
}

// toolResultLLMMinChars 触发 LLM 识别的最小结果长度（字符）。
// 短结果（如 "ok"、"写入 12 字节"）规则层摘要与 LLM 摘要质量相当，没必要付模型成本。
const toolResultLLMMinChars = 200

// shouldUseLLMAnalyzer 判断某次工具结果是否需要走 LLM 识别。
//
// 短路条件（任一满足即走规则层）：
//   - 全局开关关闭（config.ToolResultLLM == false）
//   - 客户端为空（无可用模型）
//   - 该工具在跳过名单中
//   - 结果为空
//   - 结果很短且不涉及文件（规则层完全够用）
func shouldUseLLMAnalyzer(toolName string, base *ToolResultMeta, result string) bool {
	if !config.ToolResultLLM {
		return false
	}
	if toolResultLLMSkipTools[strings.ToLower(toolName)] {
		return false
	}
	if strings.TrimSpace(result) == "" {
		return false
	}
	// 短结果 + 无文件：规则层足够，省一次模型调用
	if base != nil && !base.HasFiles && utf8.RuneCountInString(result) < toolResultLLMMinChars {
		return false
	}
	return true
}


// AnalyzeToolResultWithLLM 使用 LLM 做结构化识别，失败自动降级到规则识别。
//
// 这是 tool_result step 的「LLM 识别」入口：识别结果（关键词/状态/摘要/文件/操作类型）
// 会作为 tool_result step 写入 execution_logs 并回填上下文。
//
// 工程约束：
//   - 仅对「有实质内容」的结果调用模型（见 shouldUseLLMAnalyzer），避免每轮都打模型；
//   - 单次识别有超时上限（toolResultLLMTimeout），超时/失败一律降级到规则层，
//     绝不让识别拖垮智能体主循环。
func AnalyzeToolResultWithLLM(ctx context.Context, client *LLMClient, toolName string, args map[string]any, result string, callErr error) *ToolResultMeta {
	meta, _ := AnalyzeToolResultWithUsage(ctx, client, toolName, args, result, callErr)
	return meta
}

// AnalyzeToolResultWithUsage 与 AnalyzeToolResultWithLLM 相同，但同时返回本次识别调用的
// token 用量（未能调用模型 / 调用失败时 usage 为 nil）。供调用方把这次调用的 token
// 计入任务账单，避免「每轮工具结果识别」成为计费漏账点。
func AnalyzeToolResultWithUsage(ctx context.Context, client *LLMClient, toolName string, args map[string]any, result string, callErr error) (*ToolResultMeta, *Usage) {
	fallback := AnalyzeToolResult(toolName, args, result, callErr)
	if client == nil || fallback.Status == "empty" && result == "" {
		return fallback, nil
	}
	if !shouldUseLLMAnalyzer(toolName, fallback, result) {
		return fallback, nil
	}

	// 识别超时保护：超时直接返回规则层结果
	llmCtx, cancel := context.WithTimeout(ctx, toolResultLLMTimeout)
	defer cancel()

	// 完整结果交给识别模型（不再截断）
	sample := result

	argsJSON, _ := json.Marshal(args)
	userMsg := fmt.Sprintf("工具名：%s\n参数：%s\n执行错误：%v\n结果：\n%s", toolName, string(argsJSON), callErr, sample)

	resp, err := client.Chat(llmCtx, []ChatMessage{
		{Role: "system", Content: llmAnalyzePrompt},
		{Role: "user", Content: userMsg},
	})
	if err != nil || resp == nil {
		return fallback, nil
	}
	var usage *Usage
	if resp.Usage != nil {
		usage = resp.Usage
	}

	raw := strings.TrimSpace(resp.Content)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)

	var parsed struct {
		Keywords  []string  `json:"keywords"`
		Status    string    `json:"status"`
		Summary   string    `json:"summary"`
		Operation string    `json:"operation"`
		HasFiles  bool      `json:"hasFiles"`
		Files     []FileRef `json:"files"`
		FileTypes []string  `json:"fileTypes"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return fallback, usage
	}

	// 合并：LLM 给的结构优先，缺失字段回退规则结果
	meta := *fallback
	meta.Analyzer = "llm"
	if len(parsed.Keywords) > 0 {
		meta.Keywords = parsed.Keywords
	}
	if parsed.Status != "" {
		meta.Status = parsed.Status
	}
	if strings.TrimSpace(parsed.Summary) != "" {
		meta.Summary = strings.TrimSpace(parsed.Summary)
	}
	if parsed.Operation != "" {
		meta.Operation = parsed.Operation
	}
	if len(parsed.Files) > 0 {
		meta.Files = parsed.Files
		meta.HasFiles = true
	}
	if len(parsed.FileTypes) > 0 {
		meta.FileTypes = parsed.FileTypes
	} else if len(meta.Files) > 0 {
		types := []string{}
		seen := map[string]bool{}
		for _, f := range meta.Files {
			ft := f.FileType
			if ft == "" {
				ft = inferFileType(f.Path)
			}
			if !seen[ft] {
				seen[ft] = true
				types = append(types, ft)
			}
		}
		meta.FileTypes = types
	}

	// 长结果提示必须始终存在（LLM 不知道存储策略，由我们补）：原始内容已落库，可按需检索
	if meta.RawSize > ToolResultStoreThreshold {
		meta.Summary = fmt.Sprintf("%s\n\n[长结果] 原始结果共 %d 字符，已完整存储，可通过 searchMemory 检索全文。",
			meta.Summary, meta.RawSize)
	}
	return &meta, usage
}

// ======================== 上下文回填 ========================

// ToContextText 生成回填给 LLM 的紧凑文本。
//
// 原文一律完整落库，本函数只用于生成摘要/关键词索引；
// 需要全文时可通过 searchMemory 检索原始结果。
func (m *ToolResultMeta) ToContextText() string {
	if m == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[tool_result] %s\n", m.ToolName)
	fmt.Fprintf(&b, "- 状态: %s\n", m.Status)
	fmt.Fprintf(&b, "- 操作类型: %s\n", m.Operation)
	if len(m.Keywords) > 0 {
		fmt.Fprintf(&b, "- 关键词: %s\n", strings.Join(m.Keywords, ", "))
	}
	if m.HasFiles {
		names := make([]string, 0, len(m.Files))
		for _, f := range m.Files {
			names = append(names, fmt.Sprintf("%s(%s/%s)", f.Path, f.FileType, f.Operation))
		}
		fmt.Fprintf(&b, "- 涉及文件: %s\n", strings.Join(names, ", "))
	}
	if m.Stored {
		fmt.Fprintf(&b, "- 原始结果: 已存储（%d 字符，可通过 searchMemory 检索）\n", m.RawSize)
	} else {
		// 仅当外部显式构造 stored=false 时进入（当前分析链路恒为 true）
		fmt.Fprintf(&b, "- 原始结果: 已存储但未整段回填（%d 字符，可用 searchMemory 检索全文）\n", m.RawSize)
	}
	fmt.Fprintf(&b, "- 摘要: %s\n", m.Summary)
	return b.String()
}

// IsToolResultStepType 判断事件类型是否为 tool_result（供前端/检索层复用）
func IsToolResultStepType(t string) bool {
	return t == "tool_result"
}