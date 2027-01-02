package service

import (
	"strings"
	"testing"
)

// TestComposeObservationsContent_TextOnly 纯文本工具结果：组装成 string，保持旧行为。
func TestComposeObservationsContent_TextOnly(t *testing.T) {
	body := ComposeObservationsContent("<!-- round:1 -->\n【工具执行结果 · 第1轮】", []ToolOutput{
		TextOutput("[read_file] hello"),
		TextOutput("[grep] world"),
	})
	s, ok := body.(string)
	if !ok {
		t.Fatalf("纯文本场景应返回 string，实际 %T", body)
	}
	if !strings.Contains(s, "hello") || !strings.Contains(s, "world") {
		t.Fatalf("文本内容缺失: %s", s)
	}
}

// TestComposeObservationsContent_WithImage 含图片：组装成 OpenAI 多模态 parts。
func TestComposeObservationsContent_WithImage(t *testing.T) {
	const b64 = "QkFTRTY0SU1BR0U="
	body := ComposeObservationsContent("<!-- round:2 -->", []ToolOutput{
		ImageBase64Output("已截屏", b64, "image/png"),
	})
	parts, ok := body.([]map[string]any)
	if !ok {
		t.Fatalf("含图片场景应返回 parts 数组，实际 %T", body)
	}
	var hasText, hasImage bool
	for _, p := range parts {
		switch p["type"] {
		case "text":
			if txt, _ := p["text"].(string); strings.Contains(txt, "已截屏") {
				hasText = true
			}
		case "image_url":
			if iu, ok := p["image_url"].(map[string]any); ok {
				if url, _ := iu["url"].(string); url == "data:image/png;base64,"+b64 {
					hasImage = true
				}
			}
		}
	}
	if !hasText {
		t.Fatalf("parts 缺少文本说明: %#v", parts)
	}
	if !hasImage {
		t.Fatalf("parts 缺少 image_url 数据: %#v", parts)
	}
}

// TestAppendUserMessageContent_Multimodal 验证含图片的工具结果能按消息类型组装进 user 消息。
func TestAppendUserMessageContent_Multimodal(t *testing.T) {
	const b64 = "QkFTRTY0SU1BR0U="
	working := []ChatMessage{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "好的"}}
	working = appendUserMessageContent(working, ComposeObservationsContent("<!-- round:1 -->", []ToolOutput{
		ImageBase64Output("已截屏", b64, "image/png"),
	}))
	if len(working) != 3 {
		t.Fatalf("应追加 1 条 user 消息，实际 %d 条", len(working))
	}
	if len(NormalizeParts(working[2].Content)) < 2 {
		t.Fatalf("user 消息应含 text + image 两个 part: %#v", working[2].Content)
	}
}

// TestInvokeToolOutput_FallbackToPlainText 未注入内容消息版实现时，回退到纯文本版。
func TestInvokeToolOutput_FallbackToPlainText(t *testing.T) {
	oldCaller, oldOutput := callTool, callToolOutput
	defer func() { callTool, callToolOutput = oldCaller, oldOutput }()

	SetToolCaller(func(name string, args map[string]any, userID string, messageID *int64) (string, error) {
		return "plain-text-result", nil
	})
	out, err := invokeToolOutput("demo", nil, "", nil)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if out.PlainText() != "plain-text-result" {
		t.Fatalf("回退纯文本失败: %q", out.PlainText())
	}
}
