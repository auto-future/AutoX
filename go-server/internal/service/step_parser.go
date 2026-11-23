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
func tryPushStep(raw string, steps *[]ParsedStep) string {
	var obj any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		// 尝试修复 LLM 常见语法问题（控制字符、反引号、单引号、尾随逗号、注释等）
		fixed := repairJson(raw)
		if err2 := json.Unmarshal([]byte(fixed), &obj); err2 != nil {
			msg := fmt.Sprintf("JSON 解析失败: %v\n原始内容（前 300 字符）: %.300s", err2, raw)
			fmt.Printf("[Step] %s\n", msg)
			return msg
		}
	}

	var items []any
	if arr, ok := obj.([]any); ok {
		items = arr
	} else {
		items = []any{obj}
	}

	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := strings.TrimSpace(firstString(m, "name", "tool"))
		if name == "" {
			msg := fmt.Sprintf("step 缺少 name 字段: %.200s", raw)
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
