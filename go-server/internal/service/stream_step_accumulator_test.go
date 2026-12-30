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
		"name: searchMemory\n" +
		"input:\n" +
		"  query: AutoX\n" +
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

	stream := "```step\nname: finish_task\ninput:\n  output: ok\n```"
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

// TestStreamStepAccumulator_TextFlushedBeforeEachStep 校验「思考 -> 工具 -> 思考」的交错顺序。
// 回归背景：旧实现把所有非 step 文本攒到流结束才一次性 emit，
// 用户看到的顺序是「工具 -> 工具 -> 思考」，与期望的交替顺序不符。
func TestStreamStepAccumulator_TextFlushedBeforeEachStep(t *testing.T) {
	var seq []string
	var steps []ParsedStep
	var texts []string

	acc := NewStreamStepAccumulator(
		func(s ParsedStep) {
			steps = append(steps, s)
			seq = append(seq, "step:"+s.Name)
		},
		func(s string) {
			texts = append(texts, s)
			seq = append(seq, "text:"+s)
		},
	)

	stream := "先说明一下\n" +
		"```json\n{\"a\":1}\n```\n" +
		"```step\nname: searchMemory\ninput:\n  query: AutoX\n```\n" +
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

	// 必须是「文本 -> step -> 文本」，即 text 在 step 之前 flush。
	if len(seq) != 3 {
		t.Fatalf("event sequence = %q, want exactly 3 events (text, step, text)", seq)
	}
	if !strings.HasPrefix(seq[0], "text:") {
		t.Fatalf("first event should be text, got %q; seq=%q", seq[0], seq)
	}
	if seq[1] != "step:searchMemory" {
		t.Fatalf("second event should be step:searchMemory, got %q; seq=%q", seq[1], seq)
	}
	if !strings.HasPrefix(seq[2], "text:") {
		t.Fatalf("third event should be text, got %q; seq=%q", seq[2], seq)
	}

	// 第一段文本必须包含 step 之前的全部内容，且不能包含 step 之后的内容。
	if !strings.Contains(seq[0], "先说明一下") || !strings.Contains(seq[0], "```json\n{\"a\":1}\n```") {
		t.Fatalf("first text missing pre-step content: %q", seq[0])
	}
	if strings.Contains(seq[0], "再说明一下") {
		t.Fatalf("first text must not contain post-step content: %q", seq[0])
	}

	// 第二段文本必须包含 step 之后的全部内容。
	for _, want := range []string{"再说明一下", "```go\nfmt.Println(\"hello\")\n```", "结束"} {
		if !strings.Contains(seq[2], want) {
			t.Fatalf("second text missing %q: %q", want, seq[2])
		}
	}

	joined := strings.Join(texts, "\n")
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
		"name: finish_task\n" +
		"input:\n" +
		"  output: \"# 标题\\n\\n```json\\n{\\\"ok\\\":true}\\n```\\n\\n## 总结\\n完成。\"\n" +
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
	// 统一规范：解析失败也「外部包裹一层 think」，原始内容作为 think 文本保留，
	// 前端展示 + 进入上下文，不再单独丢弃。
	if len(texts) != 1 {
		t.Fatalf("parse error should be aggregated into think text exactly once; texts=%q", texts)
	}
	if !strings.Contains(strings.Join(texts, "\n"), "not-json") {
		t.Fatalf("parse error raw content lost in think text; texts=%q", texts)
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
		"```step\nname: searchMemory\ninput:\n  query: AutoX\n```\n"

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
	var seq []string

	acc := NewStreamStepAccumulator(
		func(s ParsedStep) {
			steps = append(steps, s)
			seq = append(seq, "step:"+s.Name)
		},
		func(s string) {
			texts = append(texts, s)
			seq = append(seq, "text:"+s)
		},
	)

	// 模拟用户描述的问题：每次工具调用前模型都单独输出一行 ```。
	stream := "```\n" +
		"分析第一段\n" +
		"```\n" +
		"```step\nname: searchMemory\ninput:\n  query: AutoX\n```\n" +
		"```\n" +
		"分析第二段\n" +
		"```\n" +
		"```json\n{\"ok\":true}\n```\n" +
		"```\n" +
		"```step\nname: finish_task\ninput:\n  output: done\n```\n" +
		"```\n"

	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 2 {
		t.Fatalf("steps count = %d, want 2; texts=%q", len(steps), texts)
	}
	if steps[0].Name != "searchMemory" || steps[1].Name != "finish_task" {
		t.Fatalf("unexpected step names: %q", []string{steps[0].Name, steps[1].Name})
	}

	// 期望顺序：text(分析第一段) -> step(searchMemory) -> text(分析第二段 + json 块) -> step(finish_task)
	wantSeq := []string{"text", "step:searchMemory", "text", "step:finish_task"}
	if len(seq) != len(wantSeq) {
		t.Fatalf("event sequence length = %d, want %d; seq=%q", len(seq), len(wantSeq), seq)
	}
	for i := range wantSeq {
		if !strings.HasPrefix(seq[i], wantSeq[i]) {
			t.Fatalf("event[%d] = %q, want prefix %q; seq=%q", i, seq[i], wantSeq[i], seq)
		}
	}

	joined := strings.Join(texts, "\n")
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
			t.Fatalf("think text missing %q: %q", want, joined)
		}
	}
	if strings.Contains(joined, "searchMemory") || strings.Contains(joined, "finish_task") {
		t.Fatalf("unexpected step content leaked into text: %q", joined)
	}
}

// TestIsThinkRaw 校验解析失败的 step 原文是否被识别为 think 思考。
func TestIsThinkRaw(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"标准 think", "name: think\ninput:\n  thought: 内容", true},
		{"无空格 name:think", "name:think\ninput:\n  thought: 内容", true},
		{"首行直接 think", "think\ninput:\n  thought: 内容", true},
		{"工具 step", "name: executeTool\ninput:\n  mcp_tool_name: xx", false},
		{"finish_task", "name: finish_task\ninput:\n  output: ok", false},
		{"空内容", "", false},
		{"其他 name", "name: searchMemory\ninput:\n  query: x", false},
	}
	for _, c := range cases {
		if got := isThinkRaw(c.raw); got != c.want {
			t.Fatalf("%s: isThinkRaw(%q) = %v, want %v", c.name, c.raw, got, c.want)
		}
	}
}

// TestStreamStepAccumulator_ThinkParseErrorKeptAsText 校验 think 的 step 解析失败时，
// 思考原文不能丢：应原样聚合进 think 文本（进入上下文/前端），而不是当作格式错误回填丢弃。
func TestStreamStepAccumulator_ThinkParseErrorKeptAsText(t *testing.T) {
	var steps []ParsedStep
	var texts []string
	var parseErrors []string

	acc := NewStreamStepAccumulatorWithParseError(
		func(s ParsedStep) { steps = append(steps, s) },
		func(s string) { texts = append(texts, s) },
		func(errMsg string) { parseErrors = append(parseErrors, errMsg) },
	)

	// 首行是 name: think，但后续内容不是合法 TOON（自由文本），必然解析失败。
	stream := "```step\nname: think\n这段思考内容没有按 TOON 格式组织\n```\n"

	for _, r := range stream {
		acc.Feed(string(r))
	}
	acc.Flush()

	if len(steps) != 0 {
		t.Fatalf("steps count = %d, want 0: %#v", len(steps), steps)
	}
	// 统一规范：think 解析失败也走 onParseError 回调（错误信息以 think 包装进入上下文），
	// 不再区分 think 与其他工具；思考原文仍原样保留进 think 文本。
	if len(parseErrors) != 1 {
		t.Fatalf("think parse error should trigger parse error callback exactly once, got %d: %q", len(parseErrors), parseErrors)
	}
	// 思考原文必须原样保留进 think 文本，不能丢。
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "name: think") {
		t.Fatalf("think raw content lost, texts=%q", texts)
	}
	if !strings.Contains(joined, "这段思考内容没有按 TOON 格式组织") {
		t.Fatalf("think thought content lost, texts=%q", texts)
	}
}