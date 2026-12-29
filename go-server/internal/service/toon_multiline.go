package service

import "strings"

// toonQuotedStringOpen 判断 valueStr 是否以未闭合的双引号开头（跨行字符串）。
// LLM 常在双引号字符串内直接写真实换行（而非转义），导致首行引号未闭合。
func toonQuotedStringOpen(v string) bool {
	if v == "" || v[0] != 34 {
		return false
	}
	body := v[1:]
	return findToonClosingQuote(body) < 0
}

// findToonClosingQuote 找字符串中第一个未转义的双引号位置（字节下标），找不到返回 -1。
func findToonClosingQuote(s string) int {
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if c == 92 {
			escaped = true
			continue
		}
		if c == 34 {
			return i
		}
	}
	return -1
}

// parseToonMultilineQuotedString 解析跨行双引号字符串。
// 从首行的开头引号之后开始，收集后续原始行直到闭合引号，真实换行按换行符保留。
func parseToonMultilineQuotedString(ctx *toonParseCtx, firstValue string, keyLine toonLine) string {
	body := firstValue
	if body != "" && body[0] == 34 {
		body = body[1:]
	}
	var sb strings.Builder
	sb.WriteString(body)

	lastOrig := keyLine.origIndex
	for i := keyLine.origIndex + 1; i < len(ctx.rawLines); i++ {
		raw := ctx.rawLines[i]
		idx := findToonClosingQuote(raw)
		if idx >= 0 {
			sb.WriteByte(10)
			sb.WriteString(raw[:idx])
			lastOrig = i
			break
		}
		sb.WriteByte(10)
		sb.WriteString(raw)
		lastOrig = i
	}

	for ctx.pos < len(ctx.lines) && ctx.lines[ctx.pos].origIndex <= lastOrig {
		ctx.pos++
	}

	return unescapeToonString(sb.String())
}

// toonBareContinuationLine 判断一行（已去缩进的内容）是否可视为上一个裸值的续行。
// 续行条件：非空、非注释、非列表项、不含未加引号的冒号（即不是新的 key: value）。
func toonBareContinuationLine(content string) bool {
	content = strings.TrimSpace(content)
	if content == "" {
		return false
	}
	if strings.HasPrefix(content, "#") {
		return false
	}
	if strings.HasPrefix(content, "- ") || content == "-" {
		return false
	}
	if findToonUnquotedColon(content) >= 0 {
		return false
	}
	return true
}

// parseToonBareValue 解析普通裸标量值；若该值后面紧跟「无冒号的续行」
// （LLM 常在裸值后直接换行续写，例如 think 的 thought 多行内容），
// 则把这些续行合并进 value 并返回字符串；否则回退到标量类型解析。
func parseToonBareValue(ctx *toonParseCtx, firstValue string, keyLine toonLine) any {
	// 从 keyLine 下一行开始探测：跳过开头的空行，看第一行非空内容是否为续行。
	start := keyLine.origIndex + 1
	i := start
	for i < len(ctx.rawLines) && strings.TrimSpace(ctx.rawLines[i]) == "" {
		i++
	}
	if i >= len(ctx.rawLines) {
		return parseToonScalar(firstValue)
	}

	raw := ctx.rawLines[i]
	indent := 0
	for indent < len(raw) && raw[indent] == ' ' {
		indent++
	}
	content := strings.TrimSpace(raw)

	// 必须是续行：缩进不少于 keyLine 且无冒号（不是新 key）。
	if indent < keyLine.indent || !toonBareContinuationLine(content) {
		return parseToonScalar(firstValue)
	}

	// 收集所有连续的续行，直到遇到非续行行（空行/新 key/注释/列表项/缩进回退）。
	var sb strings.Builder
	sb.WriteString(firstValue)
	lastOrig := keyLine.origIndex
	for j := start; j < len(ctx.rawLines); j++ {
		r := ctx.rawLines[j]
		tr := strings.TrimSpace(r)
		if tr == "" {
			// 遇空行停止续行收集（保守，避免吞掉后续独立内容）。
			break
		}
		ind := 0
		for ind < len(r) && r[ind] == ' ' {
			ind++
		}
		if ind < keyLine.indent {
			break
		}
		if !toonBareContinuationLine(tr) {
			break
		}
		sb.WriteByte('\n')
		sb.WriteString(tr)
		lastOrig = j
	}

	// 推进解析游标，跳过已合并的续行。
	for ctx.pos < len(ctx.lines) && ctx.lines[ctx.pos].origIndex <= lastOrig {
		ctx.pos++
	}

	return sb.String()
}
