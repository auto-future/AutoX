package service

import (
	"fmt"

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

// ParseToonStep 使用官方 toon-go 解析 TOON 格式的 step 内容，
// 返回多个 step（兼容根数组形式）。每个 step 必须包含 name / tool 字段。
func ParseToonStep(raw string) ([]map[string]any, error) {
	parsed := ParseToon(raw)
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
