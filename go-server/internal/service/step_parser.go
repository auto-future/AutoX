package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/kaptinlin/jsonrepair"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// ParsedStep is a single parsed tool-call step.
type ParsedStep struct {
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
	Raw   string         `json:"raw"`
}

// parseStepsFromMarkdown parses content with goldmark, extracts step
// custom blocks as tool calls, and returns content with those blocks removed.
// 全局复用 goldmark 实例，避免重复初始化
var (
	mdOnce sync.Once
	md     goldmark.Markdown
)

func getMarkdownParser() goldmark.Markdown {
	mdOnce.Do(func() {
		md = goldmark.New()
	})
	return md
}

func parseStepsFromMarkdown(content string) (steps []ParsedStep, parseErrors []string) {
	if strings.TrimSpace(content) == "" {
		return nil, nil
	}

	parser := getMarkdownParser()
	source := []byte(content)
	doc := parser.Parser().Parse(text.NewReader(source))

	// 使用 Walk 收集步骤
	err := ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		fcb, ok := n.(*ast.FencedCodeBlock)
		if !ok {
			return ast.WalkContinue, nil
		}

		lang := fcb.Language(source)
		if lang == nil || !strings.EqualFold(string(lang), "step") {
			return ast.WalkContinue, nil
		}

		raw := fencedCodeContent(fcb, source)
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			if errMsg := tryPushStep(trimmed, &steps); errMsg != "" {
				parseErrors = append(parseErrors, errMsg)
			}
		}
		return ast.WalkContinue, nil
	})

	if err != nil {
		return nil, nil
	}
	return steps, parseErrors
}

func fencedCodeContent(fcb *ast.FencedCodeBlock, source []byte) string {
	var buf bytes.Buffer
	lines := fcb.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		buf.Write(seg.Value(source))
	}
	return buf.String()
}

// tryPushStep 尝试解析并推入 step。
// 成功返回 ""；失败返回错误描述（供上层反馈给 LLM 自我纠正）。
//
// 解析策略：
//  1. 优先尝试 TOON 格式解析（Token-Oriented Object Notation）
//  2. TOON 解析失败时，降级尝试 JSON 解析（兼容历史数据与旧格式）
func tryPushStep(raw string, steps *[]ParsedStep) string {
	// ── 策略一：优先尝试 TOON 格式解析 ──
	items, toonErr := ParseToonStep(raw)
	if toonErr == nil && len(items) > 0 {
		for _, m := range items {
			name := strings.TrimSpace(firstString(m, "name", "tool"))
			if name == "" {
				msg := fmt.Sprintf("step 缺少 name 字段: %s", raw)
				fmt.Printf("[Step] %s\n", msg)
				return msg
			}
			input := normalizeStepInput(m)
			*steps = append(*steps, ParsedStep{Name: name, Input: input, Raw: raw})
		}
		return ""
	}

	// ── 策略二：降级尝试 JSON 格式解析（兼容） ──
	var obj any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		// 多级兜底：先把字符串字面量内的裸换行/控制字符转义（LLM 最常犯的错误），
		// 再交给 jsonrepair 修复其它语法问题（单引号、尾随逗号、注释等）。
		var lastErr error = err
		candidates := []string{
			preprocessStepJSON(raw),             // 1) 仅前置清洗
			repairJson(raw),                     // 2) 仅 jsonrepair
			repairJson(preprocessStepJSON(raw)), // 3) 先清洗再 jsonrepair
		}
		for _, fixed := range candidates {
			if err2 := json.Unmarshal([]byte(fixed), &obj); err2 == nil {
				lastErr = nil
				break
			} else {
				lastErr = err2
			}
		}
		if lastErr != nil {
			msg := fmt.Sprintf("TOON/JSON 解析失败: %v\n原始内容: %s", lastErr, raw)
			fmt.Printf("[Step] %s\n", msg)
			return msg
		}
	}

	var jsonItems []any
	if arr, ok := obj.([]any); ok {
		jsonItems = arr
	} else {
		jsonItems = []any{obj}
	}

	for _, item := range jsonItems {
		m, ok := item.(map[string]any)
		if !ok {
			msg := fmt.Sprintf("step 必须是对象: %s", raw)
			fmt.Printf("[Step] %s\n", msg)
			return msg
		}
		name := strings.TrimSpace(firstString(m, "name", "tool"))
		if name == "" {
			msg := fmt.Sprintf("step 缺少 name 字段: %s", raw)
			fmt.Printf("[Step] %s\n", msg)
			return msg
		}
		input := normalizeStepInput(m)
		*steps = append(*steps, ParsedStep{Name: name, Input: input, Raw: raw})
	}
	return ""
}

func normalizeStepInput(m map[string]any) map[string]any {
	var rawInput any
	for _, k := range []string{"input", "args", "arguments"} {
		if v, ok := m[k]; ok {
			rawInput = v
			break
		}
	}
	switch v := rawInput.(type) {
	case map[string]any:
		return v
	case []any:
		if len(v) > 0 {
			if first, ok := v[0].(map[string]any); ok {
				return first
			}
		}
		return map[string]any{}
	case string:
		// 字符串可能是 TOON 格式或 JSON 格式的参数
		// 优先尝试 TOON 解析（缩进 + 键值对）
		if parsed, err := ParseToonStep(v); err == nil && len(parsed) > 0 {
			return parsed[0]
		}
		// 再尝试 JSON 解析
		var parsed map[string]any
		if err := json.Unmarshal([]byte(v), &parsed); err == nil {
			return parsed
		}
		return map[string]any{}
	default:
		return map[string]any{}
	}
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// preprocessStepJSON 在 json.Unmarshal 之前对 LLM 输出的 JSON 做前置清洗。
// 标准 JSON 不允许字符串字面量内部出现裸换行/制表等控制字符，但 LLM 常会
// 直接在 thought/output 等字段里写真实换行（而不是转义的 \n），导致
// jsonrepair 也无法修复、最终报 "invalid character '\n' in string literal"。
//
// 本函数用轻量字节级状态机扫描 JSON，只把「字符串字面量内部」的裸控制字符
// 转义为合法 JSON 转义序列：
//
//	\n -> \\n、\r -> \\r、\t -> \\t、其它 C0 控制字符 -> \\uXXXX
//
// 字符串外部（对象/数组结构）的空白保持原样，因此不会误伤任何合法输入。
// 若 JSON 结构本身非法（如字符串未闭合），本函数仍会尽力转义已识别字符串部分，
// 剩余修复交给后续 repairJson / jsonrepair。
//
// 说明：本函数按字节扫描，对 UTF-8 多字节（中文等）安全——UTF-8 的后续字节恒在
// 0x80-0xBF、首字节恒 >= 0xC0，不会与 ASCII 引号(0x22)/反斜杠(0x5C)/控制字符(<0x20)冲突。
func preprocessStepJSON(raw string) string {
	if raw == "" {
		return raw
	}
	b := []byte(raw)
	var out strings.Builder
	out.Grow(len(b) + 16)

	inString := false
	escaped := false

	for i := 0; i < len(b); i++ {
		c := b[i]

		if inString {
			if escaped {
				// 前面刚遇到反斜杠，当前字符是被转义的内容，原样保留（如 \" 或 n）。
				out.WriteByte(c)
				escaped = false
				continue
			}
			switch c {
			case '\\':
				out.WriteByte(c)
				escaped = true
			case '"':
				// 字符串结束。
				out.WriteByte(c)
				inString = false
			case '\n':
				out.WriteString("\\n")
			case '\r':
				out.WriteString("\\r")
			case '\t':
				out.WriteString("\\t")
			default:
				if c < 0x20 {
					// 其它 C0 控制字符，统一转义为 \uXXXX。
					fmt.Fprintf(&out, "\\u%04x", c)
				} else {
					out.WriteByte(c)
				}
			}
			continue
		}

		// 字符串外部。
		if c == '"' {
			out.WriteByte(c)
			inString = true
			continue
		}
		// LLM 常把键值对的冒号写成等号（如 "name"="executeTool"）。
		// JSON 结构里字符串外部不可能出现合法等号，统一还原为冒号即可修复。
		if c == '=' {
			out.WriteByte(':')
			continue
		}
		out.WriteByte(c)
	}

	return out.String()
}

// repairJson 使用 jsonrepair 库修复 LLM 输出的非标准 JSON。
// 能处理：控制字符、反引号/单引号、尾随逗号、注释、缺失括号、截断 JSON、
// Python 常量、Markdown 代码块、弯引号、JSONP 回调等。
// 对于合法 JSON，输出与输入完全相同（零开销）。
func repairJson(raw string) string {
	fixed, err := jsonrepair.Repair(raw)
	if err != nil {
		return raw // 修复失败，返回原始内容让上层报错
	}
	return fixed
}

// ======================== 流式 Step 解析器 ========================

// StreamStepAccumulator 流式累积解析器。
// 持续接收增量文本，实时检测完整的 ```step 代码块，
// 并通过回调即时返回解析结果，无需等待 LLM 全部输出完毕。
//
// 注意：流式 chunk 可能把一个 token 拆成单字符，因此这里必须按"完整行"判断
// fence，不能在只收到 ``` 或 ```s 时提前进入/退出 fence。否则语言标记 step
// 会被写入代码块正文，导致 TOON/JSON 解析失败并被当成普通 text 推送。
type StreamStepAccumulator struct {
	onStep       func(ParsedStep)  // 检测到完整 step 块时的回调
	onText       func(text string) // 全部非 step 文本完成后的一次性回调
	onParseError func(string)      // step TOON/JSON 解析失败时的回调，便于上层作为下一轮输入

	// 内部状态机
	inFence      bool            // 是否在 fenced code block 内部
	fenceLang    string          // 当前 fence 的语言标记
	fenceBuf     strings.Builder // 当前 fence 的正文
	inJSONString bool            // fence 正文中是否处于 JSON 字符串字面量内部
	allTextBuf   strings.Builder // 所有非 step 内容（普通文本 + 非 step 代码块）
	lineBuf      strings.Builder // 当前尚未换行的行缓冲
}

// NewStreamStepAccumulator 创建流式累积解析器。
// onStep: 完整 step 块回调（可能在同一轮中多次调用）
// onText: 除 step 块外的所有内容聚合后一次性回调，便于上层放进一个 think 事件
func NewStreamStepAccumulator(onStep func(ParsedStep), onText func(text string)) *StreamStepAccumulator {
	return NewStreamStepAccumulatorWithParseError(onStep, onText, nil)
}

// NewStreamStepAccumulatorWithParseError 创建带解析错误回调的流式累积解析器。
// onParseError: step 代码块 TOON/JSON 解析失败时立即回调；上层可收集错误并作为下一轮输入，避免主循环卡住。
func NewStreamStepAccumulatorWithParseError(onStep func(ParsedStep), onText func(text string), onParseError func(string)) *StreamStepAccumulator {
	return &StreamStepAccumulator{
		onStep:       onStep,
		onText:       onText,
		onParseError: onParseError,
	}
}

// Feed 喂入增量文本。每次收到 LLM 流式 chunk 时调用。
func (a *StreamStepAccumulator) Feed(chunk string) {
	for _, ch := range chunk {
		if ch == '\n' {
			a.consumeLine(a.lineBuf.String(), true)
			a.lineBuf.Reset()
			continue
		}
		a.lineBuf.WriteRune(ch)
	}
}

// consumeLine 处理一个完整行。hasNewline 表示这行是否已经真正以换行结束。
func (a *StreamStepAccumulator) consumeLine(line string, hasNewline bool) {
	isFence, lang, isClose := parseFenceLine(line)

	if !a.inFence {
		if isFence {
			if isClose {
				// 孤立的 ``` 行没有内容，作为普通文本保留后不进入 fence。
				a.allTextBuf.WriteString(strings.TrimRight(line, "\r"))
				a.allTextBuf.WriteByte('\n')
				return
			}
			// 进入 step fence 之前，先把已经累积的普通文本作为一次 think 推送出去。
			// 否则所有文本会一直攒到流结束才 emit，事件顺序变成
			// 「工具 → 工具 → 思考」，而不是「思考 → 工具 → 思考 → 工具」。
			if isStepLang(lang) {
				a.emitAggregatedText()
			}
			a.inFence = true
			a.fenceLang = lang
			a.fenceBuf.Reset()
			a.inJSONString = false
			return
		}

		a.allTextBuf.WriteString(strings.TrimRight(line, "\r"))
		a.allTextBuf.WriteByte('\n')
		return
	}

	// 已经在 fence 内部：必须在 JSON 字符串外看到 ``` 才能关闭当前 fence。
	// finish_task.output 可能是带代码围栏的完整 markdown，若按行首直接关闭，
	// 会把最终回答截断成 parse_error/text，再以 think 卡片分片显示。
	fenceOutsideJSON, jsonLang, jsonIsClose, nextInJSONString := parseFenceLineInJSONContext(line, a.inJSONString)
	a.inJSONString = nextInJSONString
	if fenceOutsideJSON {
		a.closeFence()
		if !jsonIsClose {
			// Markdown 中连续的 fence 开启行表示关闭上一个并开始下一个。
			// 与上面的开启逻辑保持一致：若下一个 fence 是 step，
			// 先把上一个 fence 产生的普通文本 flush 掉，保证 think 在工具之前。
			if isStepLang(jsonLang) {
				a.emitAggregatedText()
			}
			a.inFence = true
			a.fenceLang = jsonLang
			a.fenceBuf.Reset()
			a.inJSONString = false
		}
		return
	}

	a.fenceBuf.WriteString(strings.TrimRight(line, "\r"))
	a.fenceBuf.WriteByte('\n')
}

// isStepLang 判断 fence 语言标记是否为 step（大小写不敏感）。
func isStepLang(lang string) bool {
	return strings.EqualFold(strings.TrimSpace(lang), "step")
}

// closeFence 关闭当前 fence：step 块立即执行，其他代码块作为普通文本聚合。
func (a *StreamStepAccumulator) closeFence() {
	raw := strings.TrimSpace(a.fenceBuf.String())

	if isStepLang(a.fenceLang) {
		if raw != "" {
			var steps []ParsedStep
			if errMsg := tryPushStep(raw, &steps); errMsg != "" {
				// 解析失败时不再把 step 原始内容写入 allTextBuf（否则会作为 think 泄漏到前端），
				// 仅统一交给 onParseError 回调（上层回填给 LLM 自我纠正，前端不展示）。
				if a.onParseError != nil {
					a.onParseError(errMsg)
				}
			} else {
				for _, s := range steps {
					a.onStep(s)
				}
			}
		}
	} else {
		// 非 step 代码块不切分，作为文本统一放进一个 think。
		lang := strings.TrimSpace(a.fenceLang)
		a.allTextBuf.WriteString("```")
		a.allTextBuf.WriteString(lang)
		a.allTextBuf.WriteByte('\n')
		a.allTextBuf.WriteString(a.fenceBuf.String())
		a.allTextBuf.WriteString("```\n")
	}

	a.inFence = false
	a.fenceLang = ""
	a.fenceBuf.Reset()
	a.inJSONString = false
}

// sanitizeThinkText 清理推送给前端的 think 文本。
// LLM 有时会在每次调用工具前单独输出一行无语言标记的 ```；这类空围栏对前端没有语义，
// 会被误显示成一个只包含三反引号的 think。这里删除所有"不在带语言代码块内部"的裸 ``` 行。
// 带语言标记的 ```json / ```go 代码块会完整保留，包括它自己的结束 ```。
func sanitizeThinkText(text string) string {
	var b strings.Builder
	inLanguageCodeBlock := false
	inStepBlock := false

	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)

		isFence, lang, isClose := parseFenceLine(trimmed)
		if inStepBlock {
			// 正在跳过之前残留的 ```step 代码块：不写入任何内容，直到遇到它的关闭 ```。
			if isClose {
				inStepBlock = false
			}
			continue
		}
		if isFence && lang != "" {
			// ```step 代码块属于智能体指令，不能作为 think 展示给前端，整体剥离（含结束 ```）。
			if isStepLang(lang) {
				inStepBlock = true
				continue
			}
			// ```json / ```go 等带语言代码块：完整保留，直到遇到它的关闭 fence。
			inLanguageCodeBlock = true
			b.WriteString(strings.TrimRight(line, "\r"))
			b.WriteByte('\n')
			continue
		}
		if isClose {
			if inLanguageCodeBlock {
				// 这是带语言代码块的正常结束行，保留。
				b.WriteString(strings.TrimRight(line, "\r"))
				b.WriteByte('\n')
				inLanguageCodeBlock = false
			}
			// 否则是 LLM 输出的裸 ``` delimiter，直接丢弃。
			continue
		}

		b.WriteString(strings.TrimRight(line, "\r"))
		b.WriteByte('\n')
	}

	return strings.TrimSpace(b.String())
}

// emitAggregatedText 在流结束时把全部非 step 内容一次性交付给上层。
func (a *StreamStepAccumulator) emitAggregatedText() {
	if trimmed := sanitizeThinkText(a.allTextBuf.String()); trimmed != "" {
		a.onText(trimmed)
	}
	a.allTextBuf.Reset()
}

// Flush 刷新累积的剩余文本。在 LLM 流结束时调用。
func (a *StreamStepAccumulator) Flush() {
	if a.lineBuf.Len() > 0 {
		a.consumeLine(a.lineBuf.String(), false)
		a.lineBuf.Reset()
	}
	if a.inFence {
		a.closeFence()
	}
	a.emitAggregatedText()
}

// Reset 清空全部解析状态。用于流式请求重试前重置，避免上一次尝试的残留文本/状态污染本次解析。
func (a *StreamStepAccumulator) Reset() {
	a.inFence = false
	a.fenceLang = ""
	a.fenceBuf.Reset()
	a.inJSONString = false
	a.allTextBuf.Reset()
	a.lineBuf.Reset()
}


// parseFenceLine 解析一行是否是 markdown fence 行。
// 返回：isFence、语言标记、是否是纯关闭行 ```。
func parseFenceLine(line string) (bool, string, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "```") {
		return false, "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
	if rest == "" {
		return true, "", true
	}
	// 只取第一个 token 作为语言标记，附带的属性不影响 step 识别。
	lang := strings.Fields(rest)[0]
	return true, lang, false
}

// parseFenceLineInJSONContext 在已知上一行结束时是否处于 JSON 字符串中的前提下，
// 扫描当前行：只有在 JSON 字符串外、且位于行首（无缩进）的 ``` 才是真正的 fence 边界。
// 这样 finish_task.output 里内嵌的 markdown 代码块不会被误判为 step 结束。
//
// 无缩进限制的原因：TOON 格式下 output: | 的块标量正文是缩进的，正文里的 ``` 代码围栏
// 必然带缩进；而真正的 step 结束 fence 一定在行首。若不判断缩进，TOON 输出会在
// 正文的第一个 ``` 处被提前截断，导致 finish_task.output 只剩下 "|"。
func parseFenceLineInJSONContext(line string, inString bool) (bool, string, bool, bool) {
	escaped := false
	sawLeadingSpace := false
	sawNonSpace := false
	for i := 0; i < len(line); i++ {
		c := line[i]

		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch c {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}

		if c == ' ' || c == '\t' {
			if !sawNonSpace {
				sawLeadingSpace = true
			}
			continue
		}
		if c == '`' && i+2 < len(line) && line[i+1] == '`' && line[i+2] == '`' {
			// 缩进的 ``` 属于块标量正文/内嵌 markdown 代码块，不是 step 结束边界。
			if sawLeadingSpace {
				return false, "", false, inString
			}
			rest := strings.TrimSpace(line[i+3:])
			fields := strings.Fields(rest)
			lang := ""
			if len(fields) > 0 {
				lang = fields[0]
			}
			return true, lang, lang == "", inString
		}
		sawNonSpace = true
		if c == '"' {
			inString = true
		}
		escaped = false
	}
	return false, "", false, inString
}