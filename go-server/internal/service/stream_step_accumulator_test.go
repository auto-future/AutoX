package service

import (
	"strings"
	"testing"
)

func TestStreamStepAccumulatorTemp_ParseStepCharByChar(t *testing.T) {
	var steps []ParsedStep
	var texts []string

	acc := NewStreamStepAccumulator(
		func(s ParsedStep) { steps = append(steps, s) },
		func(s string) { texts = append(texts, s) },
	)

	stream := "先思考一下\n" +
		"```step\n" +
		"{\"name\":\"searchMemory\",\"input\":{\"query\":\"AutoX\"}}\n" +
		"```\n" +
		"结束"

	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 1 {
		t.Fatalf("steps count = %d, want 1; texts=%q", len(steps), texts)
	}
	if steps[0].Name != "searchMemory" {
		t.Fatalf("step name = %q, want searchMemory", steps[0].Name)
	}
	if got := steps[0].Input["query"]; got != "AutoX" {
		t.Fatalf("input.query = %#v, want AutoX", got)
	}
	joined := strings.Join(texts, "\n")
	if strings.Contains(joined, "step") || strings.Contains(joined, "parse_error") {
		t.Fatalf("unexpected leaked step text: %q", joined)
	}
}

func TestStreamStepAccumulatorTemp_ParseStepWhenNoTrailingNewline(t *testing.T) {
	var steps []ParsedStep
	var texts []string

	acc := NewStreamStepAccumulator(
		func(s ParsedStep) { steps = append(steps, s) },
		func(s string) { texts = append(texts, s) },
	)

	stream := "```step\n{\"name\":\"finish_task\",\"input\":{\"output\":\"ok\"}}\n```"
	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 1 {
		t.Fatalf("steps count = %d, want 1; texts=%q", len(steps), texts)
	}
	if steps[0].Name != "finish_task" {
		t.Fatalf("step name = %q, want finish_task", steps[0].Name)
	}
}

func TestStreamStepAccumulator_NonStepCodeBlocksAggregatedIntoSingleThinkText(t *testing.T) {
	var steps []ParsedStep
	var texts []string

	acc := NewStreamStepAccumulator(
		func(s ParsedStep) { steps = append(steps, s) },
		func(s string) { texts = append(texts, s) },
	)

	stream := "先说明一下\n" +
		"```json\n{\"a\":1}\n```\n" +
		"```step\n{\"name\":\"searchMemory\",\"input\":{\"query\":\"AutoX\"}}\n```\n" +
		"再说明一下\n" +
		"```go\nfmt.Println(\"hello\")\n```\n" +
		"结束"

	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 1 {
		t.Fatalf("steps count = %d, want 1; texts=%q", len(steps), texts)
	}
	if steps[0].Name != "searchMemory" {
		t.Fatalf("step name = %q, want searchMemory", steps[0].Name)
	}
	if len(texts) != 1 {
		t.Fatalf("text callbacks count = %d, want 1; texts=%q", len(texts), texts)
	}

	joined := texts[0]
	for _, want := range []string{
		"先说明一下",
		"```json\n{\"a\":1}\n```",
		"再说明一下",
		"```go\nfmt.Println(\"hello\")\n```",
		"结束",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("aggregated text missing %q: %q", want, joined)
		}
	}
	if strings.Contains(joined, "searchMemory") || strings.Contains(joined, "parse_error") {
		t.Fatalf("unexpected step content leaked into text: %q", joined)
	}
}

func TestStreamStepAccumulator_FinishTaskMarkdownWithInnerFencesKeptIntact(t *testing.T) {
	var steps []ParsedStep
	var texts []string

	acc := NewStreamStepAccumulator(
		func(s ParsedStep) { steps = append(steps, s) },
		func(s string) { texts = append(texts, s) },
	)

	// 模拟 LLM 不严格转义换行：finish_task.output 内部包含真实 markdown 代码围栏。
	// 旧逻辑会在 output 内部的 ``` 处提前关闭 step fence，导致最终 markdown 被切成 text/think。
	stream := "```step\n" +
		"{\"name\":\"finish_task\",\"input\":{\"output\":\"# 标题\n\n```json\n{\\\"ok\\\":true}\n```\n\n## 总结\n完成。\"}}\n" +
		"```\n"

	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 1 {
		t.Fatalf("steps count = %d, want 1; texts=%q", len(steps), texts)
	}
	if steps[0].Name != "finish_task" {
		t.Fatalf("step name = %q, want finish_task", steps[0].Name)
	}
	output, _ := steps[0].Input["output"].(string)
	for _, want := range []string{"# 标题", "```json", "{\"ok\":true}", "## 总结", "完成。"} {
		if !strings.Contains(output, want) {
			t.Fatalf("finish output missing %q: %q", want, output)
		}
	}
	if len(texts) != 0 {
		t.Fatalf("unexpected text callbacks: %q", texts)
	}
}

func TestStreamStepAccumulator_ParseErrorCallbackCollected(t *testing.T) {
	var steps []ParsedStep
	var texts []string
	var parseErrors []string

	acc := NewStreamStepAccumulatorWithParseError(
		func(s ParsedStep) { steps = append(steps, s) },
		func(s string) { texts = append(texts, s) },
		func(errMsg string) { parseErrors = append(parseErrors, errMsg) },
	)

	stream := "```step\nnot-json\n```\n"
	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 0 {
		t.Fatalf("steps count = %d, want 0: %#v", len(steps), steps)
	}
	if len(parseErrors) != 1 {
		t.Fatalf("parse error callbacks count = %d, want 1; errors=%q texts=%q", len(parseErrors), parseErrors, texts)
	}
	if strings.TrimSpace(parseErrors[0]) == "" {
		t.Fatalf("parse error callback got empty message")
	}
	if len(texts) != 1 || !strings.Contains(texts[0], "[parse_error]") {
		t.Fatalf("parse error should still be aggregated into think text; texts=%q", texts)
	}
}

func TestStreamStepAccumulator_ThinkTextWithoutBareFenceDelimiters(t *testing.T) {
	var steps []ParsedStep
	var texts []string

	acc := NewStreamStepAccumulator(
		func(s ParsedStep) { steps = append(steps, s) },
		func(s string) { texts = append(texts, s) },
	)

	// LLM 把普通思考外层包了无语言标记的 markdown fence，前端不应该收到单独的 ``` 行。
	stream := "```\n" +
		"我正在分析这个问题\n" +
		"```\n" +
		"```step\n{\"name\":\"searchMemory\",\"input\":{\"query\":\"AutoX\"}}\n```\n"

	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 1 {
		t.Fatalf("steps count = %d, want 1; texts=%q", len(steps), texts)
	}
	if len(texts) != 1 {
		t.Fatalf("text callbacks count = %d, want 1; texts=%q", len(texts), texts)
	}
	if strings.Contains(texts[0], "```") {
		t.Fatalf("bare fence delimiter leaked into think text: %q", texts[0])
	}
	if !strings.Contains(texts[0], "我正在分析这个问题") {
		t.Fatalf("think text missing content: %q", texts[0])
	}
}

func TestStreamStepAccumulator_BareFencesBeforeEveryToolCallRemoved(t *testing.T) {
	var steps []ParsedStep
	var texts []string

	acc := NewStreamStepAccumulator(
		func(s ParsedStep) { steps = append(steps, s) },
		func(s string) { texts = append(texts, s) },
	)

	// 模拟用户描述的问题：每次工具调用前模型都单独输出一行 ```。
	stream := "```\n" +
		"分析第一段\n" +
		"```\n" +
		"```step\n{\"name\":\"searchMemory\",\"input\":{\"query\":\"AutoX\"}}\n```\n" +
		"```\n" +
		"分析第二段\n" +
		"```json\n{\"ok\":true}\n```\n" +
		"```\n" +
		"```step\n{\"name\":\"finish_task\",\"input\":{\"output\":\"done\"}}\n```\n" +
		"```\n"

	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 2 {
		t.Fatalf("steps count = %d, want 2; texts=%q", len(steps), texts)
	}
	if len(texts) != 1 {
		t.Fatalf("text callbacks count = %d, want 1; texts=%q", len(texts), texts)
	}

	joined := texts[0]
	if strings.TrimSpace(joined) == "```" {
		t.Fatalf("think text contains only a bare fence delimiter: %q", joined)
	}
	inLanguageCodeBlock := false
	for _, line := range strings.Split(joined, "\n") {
		trimmed := strings.TrimSpace(line)
		isFence, lang, isClose := parseFenceLine(trimmed)
		if !isFence {
			continue
		}
		if lang != "" {
			inLanguageCodeBlock = true
			continue
		}
		if isClose && inLanguageCodeBlock {
			inLanguageCodeBlock = false
			continue
		}
		t.Fatalf("unexpected bare fence delimiter leaked into think text: %q", joined)
	}

	for _, want := range []string{"分析第一段", "分析第二段", "```json\n{\"ok\":true}\n```"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("aggregated text missing %q: %q", want, joined)
		}
	}
	if strings.Contains(joined, "searchMemory") || strings.Contains(joined, "finish_task") {
		t.Fatalf("unexpected step content leaked into text: %q", joined)
	}
}
