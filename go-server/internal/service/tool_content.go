package service

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// ======================== 工具返回内容消息 ========================
//
// 工具返回统一用 ToolOutput 表示：可以是一段纯文本，也可以包含 image 内容消息
// （例如截屏工具直接返回图片，由手机端/大模型自己识别，而不是在工具内部
// 另行调用一次多模态 LLM）。
//
// 自主智能体在回填上下文时会按 content 类型组装 message：
//   - 纯文本           → 直接作为 user 消息的 string 内容
//   - 含 image content → 组装成多模态 parts（text part + image_url part）

type ToolContentType string

const (
	ToolContentText  ToolContentType = "text"
	ToolContentImage ToolContentType = "image"
)

// ToolContent 单条内容消息。
//   - Type=text : Text 字段有值
//   - Type=image: Data(base64) + MimeType 有值
type ToolContent struct {
	Type     ToolContentType `json:"type"`
	Text     string          `json:"text,omitempty"`
	Data     string          `json:"data,omitempty"`
	MimeType string          `json:"mimeType,omitempty"`
}

// ToolOutput 工具返回：按顺序排列的内容消息列表。
type ToolOutput struct {
	Contents []ToolContent `json:"contents,omitempty"`
}

// TextOutput 构造纯文本工具返回。
func TextOutput(s string) ToolOutput {
	return ToolOutput{Contents: []ToolContent{{Type: ToolContentText, Text: s}}}
}

// ImageBytesOutput 构造「说明文字 + 图片」工具返回。
// data 为图片原始字节（内部做 base64 编码）。
func ImageBytesOutput(text string, data []byte, mime string) ToolOutput {
	if mime == "" {
		mime = "image/png"
	}
	contents := make([]ToolContent, 0, 2)
	if strings.TrimSpace(text) != "" {
		contents = append(contents, ToolContent{Type: ToolContentText, Text: text})
	}
	contents = append(contents, ToolContent{
		Type:     ToolContentImage,
		Data:     base64.StdEncoding.EncodeToString(data),
		MimeType: mime,
	})
	return ToolOutput{Contents: contents}
}

// ImageBase64Output 构造「说明文字 + 图片」工具返回（图片已是 base64）。
func ImageBase64Output(text, b64, mime string) ToolOutput {
	if mime == "" {
		mime = "image/png"
	}
	contents := make([]ToolContent, 0, 2)
	if strings.TrimSpace(text) != "" {
		contents = append(contents, ToolContent{Type: ToolContentText, Text: text})
	}
	contents = append(contents, ToolContent{Type: ToolContentImage, Data: b64, MimeType: mime})
	return ToolOutput{Contents: contents}
}

// IsEmpty 是否没有任何内容。
func (o ToolOutput) IsEmpty() bool {
	for _, c := range o.Contents {
		if c.Type == ToolContentImage {
			if c.Data != "" {
				return false
			}
			continue
		}
		if strings.TrimSpace(c.Text) != "" {
			return false
		}
	}
	return true
}

// HasImage 是否包含图片内容。
func (o ToolOutput) HasImage() bool {
	for _, c := range o.Contents {
		if c.Type == ToolContentImage && c.Data != "" {
			return true
		}
	}
	return false
}

// Images 返回全部图片内容。
func (o ToolOutput) Images() []ToolContent {
	out := make([]ToolContent, 0, 2)
	for _, c := range o.Contents {
		if c.Type == ToolContentImage && c.Data != "" {
			out = append(out, c)
		}
	}
	return out
}

// PlainText 拼接全部文本内容（忽略图片）。
func (o ToolOutput) PlainText() string {
	parts := make([]string, 0, len(o.Contents))
	for _, c := range o.Contents {
		if c.Type == ToolContentImage {
			continue
		}
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// TextSummary 返回用于「落库 / 日志 / LLM 判定」的文本化摘要。
// 图片不会展开成 base64（避免 DB 与上下文爆炸），只给出占位描述。
func (o ToolOutput) TextSummary() string {
	parts := make([]string, 0, len(o.Contents))
	for _, c := range o.Contents {
		if c.Type == ToolContentImage {
			mime := c.MimeType
			if mime == "" {
				mime = "image/png"
			}
			parts = append(parts, fmt.Sprintf("[图片内容 MIME=%s base64长度=%d字节]", mime, len(c.Data)))
			continue
		}
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// Parts 把工具返回转成 chat message 的 parts 数组（text part + image_url part）。
// 仅用于含图片的场景。
func (o ToolOutput) Parts() []map[string]any {
	parts := make([]map[string]any, 0, len(o.Contents))
	for _, c := range o.Contents {
		if c.Type == ToolContentImage {
			if c.Data == "" {
				continue
			}
			mime := c.MimeType
			if mime == "" {
				mime = "image/png"
			}
			parts = append(parts, map[string]any{
				"type": "image_url",
				"image_url": map[string]any{
					"url": "data:" + mime + ";base64," + c.Data,
				},
			})
			continue
		}
		if c.Text != "" {
			parts = append(parts, map[string]any{"type": "text", "text": c.Text})
		}
	}
	return parts
}

// Normalize 保证 Contents 至少有一个可读项（空输出转为占位文本）。
func (o ToolOutput) Normalize() ToolOutput {
	if o.IsEmpty() {
		return TextOutput("(无结果)")
	}
	return o
}

// ComposeObservationsContent 把本轮多个工具输出组装成「回填给 LLM」的消息内容。
//
// 组装规则（按 content 类型）：
//   - 本轮没有任何图片 → 返回纯文本 string（与原行为一致）
//   - 本轮含图片       → 返回 OpenAI 多模态 parts 数组（1 个 text part + N 个 image_url part），
//     由 LLM 自己识别图片内容，而不是在工具内部另行调用多模态模型
//
// 文本部分仍按「逐条截断再拼接」的策略（避免某条超长结果吃光预算），
// 图片不做截断，保证画面完整。
func ComposeObservationsContent(header string, observations []ToolOutput) any {
	if len(observations) == 0 {
		return ""
	}
	texts := make([]string, 0, len(observations))
	images := make([]ToolContent, 0, 2)
	for _, o := range observations {
		if o.IsEmpty() {
			continue
		}
		if s := strings.TrimSpace(o.TextSummary()); s != "" {
			texts = append(texts, TruncateToolResult(s))
		}
		images = append(images, o.Images()...)
	}

	textBody := strings.TrimSpace(header)
	if len(texts) > 0 {
		if textBody != "" {
			textBody += "\n\n"
		}
		textBody += strings.Join(texts, "\n\n")
	}

	if len(images) == 0 {
		return textBody
	}

	parts := make([]map[string]any, 0, len(images)+1)
	if textBody != "" {
		parts = append(parts, map[string]any{"type": "text", "text": textBody})
	}
	for _, img := range images {
		mime := img.MimeType
		if mime == "" {
			mime = "image/png"
		}
		parts = append(parts, map[string]any{
			"type": "image_url",
			"image_url": map[string]any{
				"url": "data:" + mime + ";base64," + img.Data,
			},
		})
	}
	return parts
}