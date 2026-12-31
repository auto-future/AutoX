package service

import (
	"fmt"
	"strings"

	toon "github.com/toon-format/toon-go"
)

// ParseToon 使用官方 toon-go（TOON spec v4.4）解析 TOON 文本为任意值
// （map[string]any / []any / 基本类型）。解析失败返回 nil。
func ParseToon(raw string) any {
	v, err := toon.DecodeString(raw)
	if err != nil {
		return nil
	}
	return v
}



// textValueKeys 是允许做「裸值多行收集」的文本字段白名单。
// 这些字段的值是自由文本（think 的 thought、finish_task 的 output、
// write_file 的 content 等），LLM 常直接换行书写，需在解析前合并为单行
// （真实换行转 \n）。其余结构化字段（如 mcp_tool_name、path 等）不在此列，
// 避免误吞兄弟字段/嵌套结构。
var textValueKeys = map[string]bool{
	"thought":     true,
	"output":      true,
	"content":     true,
	"description": true,
	"reason":      true,
	"result":      true,
	"summary":     true,
	"text":        true,
	"body":        true,
	"query":       true,
	"answer":      true,
}

// normalizeMultilineStrings 在 TOON 解析前做两类多行预处理：
//  1. 引号字符串内的真实换行转义为 \n（escapeQuotedNewlines）；
//  2. 文本字段白名单的裸值（未加引号）多行合并为单行、真实换行转 \n
//     （collectBareMultiline）。
//
// LLM 常把 think 的 thought、finish_task 的 output、write_file 的 content 等
// 多行文本直接写真实换行（而非 \n 转义），官方 toon-go 对此会解析失败。
// 预处理对合法 TOON 输入是幂等且无害的。
func normalizeMultilineStrings(raw string) string {
	lf := string([]byte{10})
	cr := string([]byte{13})
	if !strings.Contains(raw, lf) && !strings.Contains(raw, cr) {
		return raw
	}
	return collectBareMultiline(escapeQuotedNewlines(raw))
}

// escapeQuotedNewlines 逐字节扫描，只把「双引号字符串内部」未转义的真实换行
// 归一化为 \n 转义序列（字面反斜杠+n），字符串外的结构换行与已正确转义的 \n
// 均原样保留，因此对合法 TOON 输入是幂等且无害的。
// 反斜杠、双引号、换行用字节数值（92/34/10/13）判断，避开源码转义复杂度。
func escapeQuotedNewlines(raw string) string {
	var b strings.Builder
	b.Grow(len(raw) + 16)
	inString := false
	escaped := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inString {
			if escaped {
				b.WriteByte(c)
				escaped = false
				continue
			}
			switch c {
			case 92:
				b.WriteByte(c)
				escaped = true
			case 34:
				b.WriteByte(c)
				inString = false
			case 13:
			case 10:
				b.WriteByte(92)
				b.WriteByte(110)
			default:
				b.WriteByte(c)
			}
			continue
		}
		if c == 34 {
			inString = true
		}
		b.WriteByte(c)
	}
	return b.String()
}


// collectBareMultiline 对「文本字段白名单」中的裸值（未加引号）做多行收集。
// 规则：
//   - 命中白名单 key 且 value 非空、非引号开头时，开启多行收集（记录 key 缩进）；
//   - 后续行若为「更浅/同层缩进的新键值对」则停止收集；
//   - 其余行（空行、更深缩进、非键值对文本）均视为该值延续；
// 收集到的多行内容会被重新包裹为双引号字符串（真实换行转成转义换行），
// 使官方 toon-go 能正确解码并完整保留多行文本。
func collectBareMultiline(raw string) string {
	lf := string([]byte{10})
	lines := strings.Split(raw, lf)
	out := make([]string, 0, len(lines))
	bareKey := ""
	bareIndent := 0
	bareHeadIdx := -1
	var bareParts []string

	flush := func() {
		if bareHeadIdx >= 0 {
			for len(bareParts) > 0 && bareParts[len(bareParts)-1] == "" {
				bareParts = bareParts[:len(bareParts)-1]
			}
			joined := strings.Join(bareParts, lf)
			spaces := strings.Repeat(" ", bareIndent)
			out[bareHeadIdx] = spaces + bareKey + ": " + quoteToonString(joined)
		}
		bareParts = nil
		bareHeadIdx = -1
	}

	for _, line := range lines {
		indent, key, val, ok := parseKVLine(line)
		if bareHeadIdx >= 0 {
			if ok && indent <= bareIndent {
				flush()
			} else {
				bareParts = append(bareParts, trimIndent(line, bareIndent))
				continue
			}
		}
		out = append(out, line)
		if !ok || !textValueKeys[key] || val == "" || val[0] == 34 {
			continue
		}
		bareKey = key
		bareIndent = indent
		bareHeadIdx = len(out) - 1
		bareParts = []string{val}
	}
	flush()
	return strings.Join(out, lf)
}

// trimIndent 去掉字符串前导的至多 n 个空白字符（空格/制表符）。
// 用于剔除续行中属于 TOON 结构的缩进，恢复正文原始顶格格式。
func trimIndent(s string, n int) string {
	i := 0
	for i < len(s) && i < n && (s[i] == 32 || s[i] == 9) {
		i++
	}
	return s[i:]
}

// quoteToonString 将字符串包裹为 TOON 双引号字符串字面量，
// 并转义内部的反斜杠、双引号与真实换行（换行转成反斜杠加 n，回车忽略）。
func quoteToonString(s string) string {
	var b strings.Builder
	b.WriteByte(34)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case 92:
			b.WriteByte(92)
			b.WriteByte(92)
		case 34:
			b.WriteByte(92)
			b.WriteByte(34)
		case 10:
			b.WriteByte(92)
			b.WriteByte(110)
		case 13:
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte(34)
	return b.String()
}

// parseKVLine 解析一行是否为 TOON 键值对（key: value）。
// ok=false 表示非键值对行（缩进、key、value 无意义）。
func parseKVLine(line string) (int, string, string, bool) {
	i := 0
	n := len(line)
	for i < n && (line[i] == 32 || line[i] == 9) {
		i++
	}
	indent := i
	start := i
	for i < n && isIdentByte(line[i]) {
		i++
	}
	if i == start {
		return 0, "", "", false
	}
	key := line[start:i]
	for i < n && (line[i] == 32 || line[i] == 9) {
		i++
	}
	if i >= n || line[i] != 58 {
		return 0, "", "", false
	}
	i++
	for i < n && (line[i] == 32 || line[i] == 9) {
		i++
	}
	value := line[i:]
	return indent, key, value, true
}

// isIdentByte 判断是否为 TOON 键名允许的字符（字母/数字/下划线/点/连字符）。
func isIdentByte(c byte) bool {
	return (c >= 97 && c <= 122) || (c >= 65 && c <= 90) || (c >= 48 && c <= 57) || c == 95 || c == 46 || c == 45
}

// ParseToonStep 使用官方 toon-go 解析 TOON 格式的 step 内容，
// 返回多个 step（兼容根数组形式）。每个 step 必须包含 name / tool 字段。
//
// 解析前先对引号字符串内的未转义真实换行做预处理（normalizeMultilineStrings），
// 让 think 的 thought、finish_task 的 output、write_file 的 content 等多行文本
// 即使 LLM 直接写真实换行（而非 \n 转义）也能被官方 toon-go 正确解析。
func ParseToonStep(raw string) ([]map[string]any, error) {
	parsed := ParseToon(normalizeMultilineStrings(raw))
	if parsed == nil {
		return nil, fmt.Errorf("TOON 解析失败")
	}

	var items []map[string]any
	switch v := parsed.(type) {
	case []any:
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				items = append(items, m)
			}
		}
	case map[string]any:
		items = []map[string]any{v}
	default:
		return nil, fmt.Errorf("step 必须是 TOON 对象或对象数组")
	}

	if len(items) == 0 {
		return nil, fmt.Errorf("TOON step 无有效对象")
	}
	for _, m := range items {
		if firstString(m, "name", "tool") == "" {
			return nil, fmt.Errorf("TOON step 缺少 name 字段")
		}
	}
	return items, nil
}

// BuildToonStepBlock 用官方 toon-go 将一个 step（name + input）编码为标准 TOON 文本，
// 并包裹为 ```step 围栏代码块（用于回填给 LLM 的占位/自纠错消息）。
func BuildToonStepBlock(name string, input map[string]any) string {
	step := toon.NewObject(
		toon.Field{Key: "name", Value: name},
		toon.Field{Key: "input", Value: input},
	)
	s, _ := toon.MarshalString(step)
	return "```step\n" + s + "\n```"
}