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
