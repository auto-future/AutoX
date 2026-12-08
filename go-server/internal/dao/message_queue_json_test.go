package dao

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestMessageQueueItem_JSONHasProjectRemark 队列项必须能在 JSON 中暴露归属与备注
func TestMessageQueueItem_JSONHasProjectRemark(t *testing.T) {
	item := MessageQueueItem{
		ID:        1,
		MessageID: 2,
		Text:      "x",
		State:     QueueStateRunning,
		Project:   "D:\\code-project\\AutoX",
		Remark:    "备注说明",
	}
	b, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"project"`) {
		t.Fatalf("missing project key in %s", s)
	}
	if !strings.Contains(s, `"remark"`) {
		t.Fatalf("missing remark key in %s", s)
	}
}
