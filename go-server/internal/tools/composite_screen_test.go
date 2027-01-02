package tools

import (
	"strings"
	"testing"
)

func TestResolveWaitMs(t *testing.T) {
	if got := resolveWaitMs(0); got != defaultRecognizeWaitMs {
		t.Errorf("resolveWaitMs(0) = %d, want %d", got, defaultRecognizeWaitMs)
	}
	if got := resolveWaitMs(-10); got != defaultRecognizeWaitMs {
		t.Errorf("resolveWaitMs(-10) = %d, want %d", got, defaultRecognizeWaitMs)
	}
	if got := resolveWaitMs(50); got != 50 {
		t.Errorf("resolveWaitMs(50) = %d, want 50", got)
	}
}

// 复合工具已改为「动作 + 截屏」，不再要求 prompt 必填。
func TestMouseMoveRecognizeNoLongerRequiresPrompt(t *testing.T) {
	out, err := handleMouseMoveRecognize(MouseMoveRecognizeInput{X: 10, Y: 20})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if strings.Contains(out.TextSummary(), "缺少必填参数: prompt") {
		t.Errorf("prompt 已废弃，不应再要求必填，实际输出: %s", out.TextSummary())
	}
}

func TestMouseScrollRecognizeRejectsZeroClicks(t *testing.T) {
	out, err := handleMouseScrollRecognize(MouseScrollRecognizeInput{Clicks: 0})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !strings.Contains(out.TextSummary(), "clicks 不能为 0") {
		t.Errorf("expected zero clicks error, got: %s", out.TextSummary())
	}
}

func TestMouseClickRecognizeRejectsInvalidButton(t *testing.T) {
	out, err := handleMouseClickRecognize(MouseClickRecognizeInput{Button: "bad"})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !strings.Contains(out.TextSummary(), "button 参数无效") {
		t.Errorf("expected invalid button error, got: %s", out.TextSummary())
	}
}

// 复合工具必须完成注册（可被 searchMemory scope=tools 检索、可经 executeTool 调用）。
func TestCompositeToolsRegistered(t *testing.T) {
	want := []string{"mouse_move_recognize", "mouse_scroll_recognize", "mouse_click_recognize"}
	for _, name := range want {
		if !HasLocalTool(name) {
			t.Errorf("复合工具 %q 未注册", name)
		}
	}
}
