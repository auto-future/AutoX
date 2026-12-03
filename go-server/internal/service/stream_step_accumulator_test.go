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
