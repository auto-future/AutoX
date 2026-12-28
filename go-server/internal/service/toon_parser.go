package service

import (
	"fmt"
	"strconv"
	"strings"
)

// ======================== TOON 解析器 ========================
// TOON (Token-Oriented Object Notation) 是一种紧凑、人类可读的 JSON 数据模型编码格式。
// 参考: https://github.com/toon-format/toon
//
// 支持的主要语法：
//   - 嵌套对象（缩进表示层级）
//   - 键值对（key: value）
//   - 基本类型（字符串、数字、布尔、null）
//   - 原始数组（tags[3]: a,b,c）
//   - 表格数组（items[2]{id,name}: 每行一个对象）
//   - 列表数组（items[3]: 每行 - item）
//   - 根数组（[3]: a,b,c）
//   - 注释（# 开头）
//   - 引号字符串（"..."）

// toonLine 表示 TOON 文本中的一行
// toonParser 解析 TOON 文本为 map[string]any / []any / 基本类型

type toonLine struct {
	content string
	indent  int
}

type toonParseCtx struct {
	lines     []toonLine
	pos       int
	indentSize int
}

// ParseToon 解析 TOON 文本为任意值（map[string]any / []any / 基本类型）
func ParseToon(toon string) any {
	if strings.TrimSpace(toon) == "" {
		return map[string]any{}
	}

	// 按行切分
	rawLines := strings.Split(toon, "\n")
	parsedLines := make([]toonLine, 0, len(rawLines))

	for i, raw := range rawLines {
		// 去除末尾回车
		raw = strings.TrimRight(raw, "\r")
		// 第一行去除 BOM
		if i == 0 {
			raw = strings.TrimPrefix(raw, "\uFEFF")
		}

		// 计算缩进（只统计前导空格）
		indent := 0
		for indent < len(raw) && raw[indent] == ' ' {
			indent++
		}

		content := strings.TrimSpace(raw[indent:])

		// 跳过空行和注释行
		if content == "" || strings.HasPrefix(content, "#") {
			continue
		}

		parsedLines = append(parsedLines, toonLine{content: content, indent: indent})
	}

	if len(parsedLines) == 0 {
		return map[string]any{}
	}

	ctx := &toonParseCtx{
		lines:      parsedLines,
		pos:        0,
		indentSize: detectToonIndentSize(parsedLines),
	}

	result := parseToonValue(ctx, parsedLines[0].indent)
	if result == nil {
		return map[string]any{}
	}
	return result
}

// detectToonIndentSize 检测缩进大小（使用最常见的缩进增量）
func detectToonIndentSize(lines []toonLine) int {
	if len(lines) < 2 {
		return 2
	}
	first := lines[0].indent
	for _, l := range lines[1:] {
		if l.indent > first {
			return l.indent - first
		}
	}
	return 2
}

// parseToonValue 解析一个值（对象或数组或标量）
func parseToonValue(ctx *toonParseCtx, parentIndent int) any {
	if ctx.pos >= len(ctx.lines) {
		return map[string]any{}
	}

	line := ctx.lines[ctx.pos]

	// 根数组 [N]: ...
	if line.indent == parentIndent && strings.HasPrefix(line.content, "[") && strings.Contains(line.content, "]") {
		return parseToonArrayHeader(ctx, parentIndent)
	}

	// 默认解析为对象
	return parseToonObject(ctx, parentIndent)
}

// parseToonObject 解析对象
func parseToonObject(ctx *toonParseCtx, parentIndent int) map[string]any {
	result := map[string]any{}

	for ctx.pos < len(ctx.lines) {
		line := ctx.lines[ctx.pos]

		// 缩进小于当前层级，返回
		if line.indent < parentIndent {
			break
		}

		// 缩进大于当前层级（不应发生）
		if line.indent > parentIndent {
			ctx.pos++
			continue
		}

		content := line.content

		// 检查是否是键数组 items[2]{id,name}: 或 items[2]:
		if containsToonArrayHeaderPattern(content) {
			parseToonKeyedArray(ctx, parentIndent, result)
			continue
		}

		// 检查是否是列表项（- 开头）
		if strings.HasPrefix(content, "- ") || content == "-" {
			break // 由上层处理
		}

		// 普通的 key: value
		colonIdx := findToonUnquotedColon(content)
		if colonIdx < 0 {
			// 没有冒号，作为裸值无法处理（可能是根标量）
			ctx.pos++
			continue
		}

		key := strings.TrimSpace(content[:colonIdx])
		valueStr := strings.TrimSpace(content[colonIdx+1:])

		// 如果 key 是引号包起来的，去掉引号
		key = unquoteToonKey(key)

		ctx.pos++

		// value 为空，可能是嵌套对象
		if valueStr == "" {
			// 嵌套对象
			nested := parseToonObject(ctx, line.indent+ctx.indentSize)
			result[key] = nested
		} else if valueStr == "[]" {
			// 空数组
			result[key] = []any{}
		} else if strings.HasSuffix(valueStr, ":") {
			// 如 foo[2]{a,b}: 或 foo[2]:
			arr := parseToonArrayHeader(ctx, line.indent)
			result[key] = arr
		} else {
			// 普通值
			result[key] = parseToonScalar(valueStr)
		}
	}

	return result
}


// parseToonArrayHeader 解析数组头行（含表格数组、列表数组、原始数组）
func parseToonArrayHeader(ctx *toonParseCtx, parentIndent int) any {
	if ctx.pos >= len(ctx.lines) {
		return []any{}
	}
	line := ctx.lines[ctx.pos]
	content := line.content

	// 解析数组头 [N]:
	bracketStart := strings.Index(content, "[")
	if bracketStart < 0 {
		ctx.pos++
		return []any{}
	}
	bracketEnd := findToonMatchingBracket(content, bracketStart)
	if bracketEnd < 0 {
		ctx.pos++
		return []any{}
	}

	bracketContent := content[bracketStart+1 : bracketEnd]
	// 解析长度
	length := 0
	colonPos := strings.Index(bracketContent, ":")
	isKeyed := colonPos >= 0
	lenStr := bracketContent
	if isKeyed {
		lenStr = bracketContent[:colonPos]
	}
	if v, err := strconv.Atoi(strings.TrimSpace(lenStr)); err == nil {
		length = v
	}

	afterBracket := strings.TrimSpace(content[bracketEnd+1:])
	afterColon := ""
	fieldsStr := ""

	// 检查是否有字段列表 {fields}
	braceStart := strings.Index(afterBracket, "{")
	braceEnd := -1
	if braceStart >= 0 {
		braceEnd = findToonMatchingBrace(afterBracket, braceStart)
		if braceEnd >= 0 {
			fieldsStr = afterBracket[braceStart+1 : braceEnd]
			afterBracket = strings.TrimSpace(afterBracket[braceEnd+1:])
		}
	}

	if strings.HasPrefix(afterBracket, ":") {
		afterColon = strings.TrimSpace(afterBracket[1:])
	}

	// 构造结果数组
	result := []any{}

	// 有内联值，如 tags[3]: a,b,c
	if afterColon != "" && fieldsStr == "" {
		values := splitToonDelimited(afterColon)
		for _, v := range values {
			result = append(result, parseToonScalar(strings.TrimSpace(v)))
		}
		// 补齐长度
		for len(result) < length {
			result = append(result, nil)
		}
		ctx.pos++
		return result
	}

	// 有字段列表，是表格数组
	if fieldsStr != "" {
		// 解析字段名
		fields := splitToonFields(fieldsStr)
		// 读取后续行作为表格数据
		ctx.pos++

		// 表格数据行
		for ctx.pos < len(ctx.lines) {
			dataLine := ctx.lines[ctx.pos]

			// 检查缩进
			if dataLine.indent <= parentIndent {
				break
			}

			dataContent := dataLine.content

			// 跳过嵌套数组行
			if strings.Contains(dataContent, "]:") && strings.Index(dataContent, "[") >= 0 {
				break
			}

			// 跳过子对象的行
			if strings.Contains(dataContent, ":") && !isToonDataRow(dataContent) {
				break
			}

			// 表格数据行：用分隔符分割
			cells := splitToonDelimited(dataContent)
			obj := map[string]any{}
			for i := 0; i < len(fields) && i < len(cells); i++ {
				// 处理嵌套字段名 xxx{yyy}
				fieldName := fields[i]
				if strings.Contains(fieldName, "{") {
					fb := strings.Index(fieldName, "{")
					fe := findToonMatchingBrace(fieldName, fb)
					if fe < 0 {
						obj[fieldName] = parseToonScalar(strings.TrimSpace(cells[i]))
						continue
					}
					outerName := fieldName[:fb]
					innerContent := fieldName[fb+1 : fe]
					innerFields := splitToonFields(innerContent)
					innerObj := map[string]any{}
					for j := 0; j < len(innerFields) && i+j < len(cells); j++ {
						innerObj[innerFields[j]] = parseToonScalar(strings.TrimSpace(cells[i+j]))
					}
					obj[outerName] = innerObj
					i += len(innerFields) - 1
				} else {
					obj[fieldName] = parseToonScalar(strings.TrimSpace(cells[i]))
				}
			}
			result = append(result, obj)
			ctx.pos++
		}
		return result
	}

	// 列表数组 items[3]: 然后每行 - item
	ctx.pos++
	for ctx.pos < len(ctx.lines) {
		itemLine := ctx.lines[ctx.pos]

		if itemLine.indent <= parentIndent {
			break
		}

		itemContent := itemLine.content

		if strings.HasPrefix(itemContent, "- ") {
			itemValue := strings.TrimSpace(itemContent[2:])
			if itemValue == "" {
				// 可能后面是嵌套对象
				ctx.pos++
				if ctx.pos < len(ctx.lines) && ctx.lines[ctx.pos].indent > itemLine.indent {
					nested := parseToonObject(ctx, itemLine.indent+ctx.indentSize)
					result = append(result, nested)
				} else {
					result = append(result, map[string]any{})
				}
			} else if strings.Contains(itemValue, ":") {
				// - key: value 对象形式
				colonIdx := findToonUnquotedColon(itemValue)
				if colonIdx >= 0 {
					k := strings.TrimSpace(itemValue[:colonIdx])
					v := strings.TrimSpace(itemValue[colonIdx+1:])
					obj := map[string]any{}
					if v == "" {
						// 嵌套对象
						ctx.pos++
						nested := parseToonObject(ctx, itemLine.indent+ctx.indentSize)
						obj[unquoteToonKey(k)] = nested
					} else {
						obj[unquoteToonKey(k)] = parseToonScalar(v)
						ctx.pos++
						// 可能后面还有更多字段
						for ctx.pos < len(ctx.lines) &&
							ctx.lines[ctx.pos].indent > parentIndent &&
							!strings.HasPrefix(ctx.lines[ctx.pos].content, "- ") {
							extra := ctx.lines[ctx.pos]
							if extra.indent > itemLine.indent {
								ci := findToonUnquotedColon(extra.content)
								if ci > 0 {
									ek := unquoteToonKey(strings.TrimSpace(extra.content[:ci]))
									ev := strings.TrimSpace(extra.content[ci+1:])
									if ev == "" {
										ctx.pos++
										nestedVal := parseToonObject(ctx, extra.indent+ctx.indentSize)
										obj[ek] = nestedVal
									} else {
										obj[ek] = parseToonScalar(ev)
										ctx.pos++
									}
								} else {
									ctx.pos++
								}
							} else {
								ctx.pos++
							}
						}
					}
					result = append(result, obj)
				} else {
					ctx.pos++
					result = append(result, parseToonScalar(itemValue))
				}
			} else {
				// 普通标量项
				ctx.pos++
				result = append(result, parseToonScalar(itemValue))
			}
		} else {
			// 不是 - 开头，break
			break
		}
	}

	return result
}

// parseToonKeyedArray 解析键数组
func parseToonKeyedArray(ctx *toonParseCtx, parentIndent int, result map[string]any) {
	if ctx.pos >= len(ctx.lines) {
		return
	}
	line := ctx.lines[ctx.pos]
	content := line.content

	// 解析 key 和数组头
	bracketStart := strings.Index(content, "[")
	if bracketStart < 0 {
		ctx.pos++
		return
	}
	key := unquoteToonKey(strings.TrimSpace(content[:bracketStart]))

	// 移动 pos 到数组头
	arr := parseToonArrayHeader(ctx, parentIndent)
	result[key] = arr
}

// isToonDataRow 判断内容是否是表格数据行
func isToonDataRow(content string) bool {
	// 表格数据行通常是逗号分隔的值
	return !strings.Contains(content, ":") || !strings.Contains(content, "{")
}

// parseToonScalar 解析标量值
func parseToonScalar(value string) any {
	value = strings.TrimSpace(value)

	// 空字符串
	if value == "" {
		return ""
	}

	// 引号字符串
	if len(value) >= 2 && strings.HasPrefix(value, "\"") && strings.HasSuffix(value, "\"") {
		return unescapeToonString(value[1 : len(value)-1])
	}

	// 单引号字符串
	if len(value) >= 2 && strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'") {
		return value[1 : len(value)-1]
	}

	// null
	if value == "null" {
		return nil
	}

	// 布尔值
	if value == "true" {
		return true
	}
	if value == "false" {
		return false
	}

	// 数字
	if v, err := strconv.ParseInt(value, 10, 64); err == nil {
		return v
	}
	if v, err := strconv.ParseFloat(value, 64); err == nil {
		return v
	}

	// 其他作为字符串
	return value
}

// findToonUnquotedColon 找到未加引号的冒号（不在引号内）
func findToonUnquotedColon(content string) int {
	inQuote := false
	escaped := false
	for i := 0; i < len(content); i++ {
		c := content[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if c == ':' && !inQuote {
			return i
		}
	}
	return -1
}

// unquoteToonKey 去掉 key 的引号
func unquoteToonKey(key string) string {
	key = strings.TrimSpace(key)
	if len(key) >= 2 && strings.HasPrefix(key, "\"") && strings.HasSuffix(key, "\"") {
		return unescapeToonString(key[1 : len(key)-1])
	}
	return key
}

// unescapeToonString 反转义字符串
func unescapeToonString(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case 'n':
				b.WriteByte('\n')
				i++
			case 't':
				b.WriteByte('\t')
				i++
			case 'r':
				b.WriteByte('\r')
				i++
			case '"':
				b.WriteByte('"')
				i++
			case '\\':
				b.WriteByte('\\')
				i++
			case '/':
				b.WriteByte('/')
				i++
			case 'b':
				b.WriteByte('\b')
				i++
			case 'f':
				b.WriteByte('\f')
				i++
			default:
				b.WriteByte(c)
			}
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// splitToonDelimited 分割分隔符值（处理引号内的分隔符）
func splitToonDelimited(content string) []string {
	var parts []string
	var current strings.Builder
	inQuote := false
	escaped := false
	delimiter := ','

	// 检查是否使用 tab 作为分隔符
	if strings.Contains(content, "\t") && !strings.Contains(content, ",") {
		delimiter = '\t'
	}

	for i := 0; i < len(content); i++ {
		c := content[i]
		if escaped {
			current.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' {
			current.WriteByte(c)
			escaped = true
			continue
		}
		if c == '"' {
			current.WriteByte(c)
			inQuote = !inQuote
			continue
		}
		if rune(c) == delimiter && !inQuote {
			parts = append(parts, current.String())
			current.Reset()
			continue
		}
		current.WriteByte(c)
	}
	parts = append(parts, current.String())
	return parts
}

// splitToonFields 分割字段名（处理嵌套字段 xxx{yyy}）
func splitToonFields(fieldsStr string) []string {
	var fields []string
	var current strings.Builder
	braceDepth := 0
	for i := 0; i < len(fieldsStr); i++ {
		c := fieldsStr[i]
		if c == '{' {
			braceDepth++
			current.WriteByte(c)
		} else if c == '}' {
			braceDepth--
			current.WriteByte(c)
		} else if c == ',' && braceDepth == 0 {
			fields = append(fields, strings.TrimSpace(current.String()))
			current.Reset()
		} else {
			current.WriteByte(c)
		}
	}
	fields = append(fields, strings.TrimSpace(current.String()))
	return fields
}

// findToonMatchingBracket 找到匹配的方括号
func findToonMatchingBracket(content string, start int) int {
	depth := 0
	for i := start; i < len(content); i++ {
		c := content[i]
		if c == '[' {
			depth++
		} else if c == ']' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// findToonMatchingBrace 找到匹配的花括号
func findToonMatchingBrace(content string, start int) int {
	depth := 0
	for i := start; i < len(content); i++ {
		c := content[i]
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// containsToonArrayHeaderPattern 判断是否包含数组头模式的字符串
func containsToonArrayHeaderPattern(content string) bool {
	bracketStart := strings.Index(content, "[")
	if bracketStart < 0 {
		return false
	}
	bracketEnd := findToonMatchingBracket(content, bracketStart)
	if bracketEnd < 0 {
		return false
	}
	// [N]或[N:]{...}后跟冒号
	rest := strings.TrimSpace(content[bracketEnd+1:])
	return strings.HasPrefix(rest, ":") || (strings.HasPrefix(rest, "{") && strings.Contains(rest, "}:"))
}

// ParseToonStep 解析 TOON 格式的 step 内容，返回多个 step（兼容数组形式）
// 返回 nil 表示解析失败（带错误信息）
func ParseToonStep(raw string) ([]map[string]any, error) {
	parsed := ParseToon(raw)
	if parsed == nil {
		return nil, fmt.Errorf("TOON 解析结果为空")
	}

	var items []map[string]any

	if arr, ok := parsed.([]any); ok {
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				items = append(items, m)
			}
		}
	} else if m, ok := parsed.(map[string]any); ok {
		items = []map[string]any{m}
	} else {
		return nil, fmt.Errorf("step 必须是 TOON 对象或对象数组")
	}
	if len(items) == 0 { return nil, fmt.Errorf("TOON step 无有效对象") }; for _, m := range items { name := firstString(m, "name", "tool"); if name == "" { return nil, fmt.Errorf("TOON step 缺少 name 字段") } }; return items, nil
}