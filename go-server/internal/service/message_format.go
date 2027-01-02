package service

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 多格式消息适配层 ========================
//
// 本文件把「消息/附件的多种形态」统一收敛到一处，请求 LLM 时按消息类型
// 决定 content 的最终序列化形式（纯文本 string 或 OpenAI 多模态 parts 数组）。
//
// 支持的消息形态：
//   1. 纯文本 string
//   2. OpenAI 多模态 parts 数组（[]map[string]any / []any）
//   3. 附件（ChatAttachment）：image / audio / video / text / 其他二进制
//
// 设计目标：新增消息格式时只改本文件，buildMessages / extractUserInput
// 等调用方无需感知具体格式。

// MessageKind 消息内容类型标识
const (
	MessageKindText       = "text"       // 纯文本
	MessageKindMultimodal = "multimodal" // 多模态 parts 数组
	MessageKindEmpty      = "empty"      // 空内容
)

// DetectMessageKind 判定一条消息 Content 的形态。
func DetectMessageKind(content any) string {
	switch v := content.(type) {
	case nil:
		return MessageKindEmpty
	case string:
		if strings.TrimSpace(v) == "" {
			return MessageKindEmpty
		}
		return MessageKindText
	case []map[string]any:
		if len(v) == 0 {
			return MessageKindEmpty
		}
		return MessageKindMultimodal
	case []any:
		if len(v) == 0 {
			return MessageKindEmpty
		}
		return MessageKindMultimodal
	default:
		return MessageKindEmpty
	}
}

// NormalizeParts 把任意形态的 Content 归一化成 OpenAI 多模态 parts 数组。
// 纯文本 string 会转成单个 text part；无法识别的类型返回 nil。
func NormalizeParts(content any) []map[string]any {
	switch v := content.(type) {
	case nil:
		return nil
	case string:
		if v == "" {
			return nil
		}
		return []map[string]any{{"type": "text", "text": v}}
	case []map[string]any:
		out := make([]map[string]any, 0, len(v))
		for _, p := range v {
			if p != nil {
				out = append(out, p)
			}
		}
		return out
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, raw := range v {
			if m, ok := raw.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

// PartsToPlainText 从任意形态的 Content 中提取纯文本（仅 text part，忽略图片等）。
// 用于 extractUserInput / 历史摘要等只关心文本的场景。
func PartsToPlainText(content any) string {
	switch v := content.(type) {
	case string:
		return strings.TrimSpace(v)
	case []map[string]any:
		return joinTextParts(v)
	case []any:
		parts := make([]map[string]any, 0, len(v))
		for _, raw := range v {
			if m, ok := raw.(map[string]any); ok {
				parts = append(parts, m)
			}
		}
		return joinTextParts(parts)
	default:
		return ""
	}
}

func joinTextParts(parts []map[string]any) string {
	var b strings.Builder
	for _, p := range parts {
		if t, _ := p["type"].(string); t != "text" {
			continue
		}
		if s, _ := p["text"].(string); s != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(s)
		}
	}
	return strings.TrimSpace(b.String())
}

// AttachmentParts 把一个附件转成 OpenAI 多模态 parts。
//
// 分派规则（按 MIME / Type）：
//   - image/*            → image_url（data URL）+ 文字说明（兼容非视觉模型）
//   - audio/*            → input_audio（base64 + format）
//   - video/*            → 文字说明（OpenAI 标准无 video part，避免请求被拒）
//   - 文本类             → text part 代码块
//   - 其他二进制         → 文字说明（含名称/mime/大小）
func AttachmentParts(att ChatAttachment) []map[string]any {
	mime := normalizeAttachmentMime(att.MimeType, att.Type)
	attType := strings.ToLower(strings.TrimSpace(att.Type))

	switch {
	case attType == "image" || strings.HasPrefix(mime, "image/"):
		m := mime
		if m == "" {
			m = "image/png"
		}
		return []map[string]any{
			{
				"type": "image_url",
				"image_url": map[string]any{
					"url": "data:" + m + ";base64," + att.Content,
				},
			},
			{
				"type": "text",
				"text": fmt.Sprintf("\n\n[图片附件: %s]\nMIME: %s | 大小: %d 字节\n注意：若当前模型不支持图片输入，你将看不到图片内容，只能看到以上文字信息；请勿臆测图片内容。",
					att.Name, m, att.Size),
			},
		}

	case attType == "audio" || strings.HasPrefix(mime, "audio/"):
		format := audioFormatFromMime(mime, att.Name)
		if format == "" {
			format = "wav"
		}
		return []map[string]any{
			{
				"type": "input_audio",
				"input_audio": map[string]any{
					"data":   stripDataURLPrefix(att.Content),
					"format": format,
				},
			},
			{
				"type": "text",
				"text": fmt.Sprintf("\n\n[音频附件: %s]\nMIME: %s | 格式: %s | 大小: %d 字节",
					att.Name, mime, format, att.Size),
			},
		}

	case attType == "video" || strings.HasPrefix(mime, "video/"):
		return []map[string]any{
			{
				"type": "text",
				"text": fmt.Sprintf("\n\n[视频附件: %s]\nMIME: %s | 大小: %d 字节\n注意：当前消息协议不支持视频输入，你只能看到以上文字信息；如需分析请让用户提供关键帧图片或用工具处理该文件。",
					att.Name, mime, att.Size),
			},
		}

	case isTextualMime(mime) || attType == "file":
		return []map[string]any{
			{
				"type": "text",
				"text": fmt.Sprintf("\n\n[附件: %s]\n```\n%s\n```", att.Name, att.Content),
			},
		}

	default:
		return []map[string]any{
			{
				"type": "text",
				"text": fmt.Sprintf("\n\n[二进制附件: %s]\nMIME: %s | 大小: %d 字节\n注意：该附件格式无法直接作为文本输入，请使用工具处理对应文件路径。",
					att.Name, mime, att.Size),
			},
		}
	}
}

// normalizeAttachmentMime 归一化附件 MIME：为空时按 Type 兜底推断。
func normalizeAttachmentMime(mime, attType string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	if m != "" {
		return m
	}
	switch strings.ToLower(strings.TrimSpace(attType)) {
	case "image":
		return "image/png"
	case "audio":
		return "audio/wav"
	case "video":
		return "video/mp4"
	case "file":
		return "text/plain"
	}
	return ""
}

// audioFormatFromMime 从 MIME 或文件名推断 input_audio 的 format 字段。
// OpenAI 支持 wav / mp3。
func audioFormatFromMime(mime, name string) string {
	switch {
	case strings.Contains(mime, "mpeg"), strings.Contains(mime, "mp3"):
		return "mp3"
	case strings.Contains(mime, "wav"), strings.Contains(mime, "wave"):
		return "wav"
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".mp3") {
		return "mp3"
	}
	if strings.HasSuffix(lower, ".wav") {
		return "wav"
	}
	return ""
}

// isTextualMime 判断 MIME 是否属于可直接内联的文本类型。
func isTextualMime(mime string) bool {
	if mime == "" {
		return false
	}
	if strings.HasPrefix(mime, "text/") {
		return true
	}
	switch mime {
	case "application/json", "application/xml", "application/javascript",
		"application/x-yaml", "application/yaml", "application/csv",
		"application/x-sh", "application/sql":
		return true
	}
	return false
}

// BuildLLMMessages 按消息类型构建发送给 LLM 的完整 messages 列表。
//
// 与旧 buildMessages 的差异：
//  1. 支持任意形态的 Content（string / parts 数组），不再只认 string。
//  2. 附件挂载到「最后一条 user 消息」上，按附件类型转成对应的多模态 part。
//  3. assistant / tool 消息内容保持原样（不追加附件）。
func BuildLLMMessages(messages []ChatMessage, attachments []ChatAttachment, systemPrompt string) []ChatMessage {
	out := make([]ChatMessage, 0, len(messages)+1)
	if systemPrompt != "" {
		out = append(out, ChatMessage{Role: "system", Content: systemPrompt})
	}

	// 找到最后一条 user 消息的下标（附件只挂载到它上面）
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			lastUserIdx = i
			break
		}
	}

	for i, m := range messages {
		// 非最后一条 user 消息，或没有附件 → 原样透传（但做形态归一化）
		if i != lastUserIdx || len(attachments) == 0 {
			out = append(out, normalizeMessageContent(m))
			continue
		}

		// 最后一条 user 消息 + 附件：转成多模态 parts
		parts := NormalizeParts(m.Content)
		for _, att := range attachments {
			parts = append(parts, AttachmentParts(att)...)
		}
		out = append(out, ChatMessage{Role: m.Role, Content: parts, ToolCalls: m.ToolCalls, ToolCallID: m.ToolCallID, Name: m.Name})
	}
	return out
}

// normalizeMessageContent 归一化单条消息的 Content 形态。
func normalizeMessageContent(m ChatMessage) ChatMessage {
	switch m.Content.(type) {
	case string, []map[string]any, []any, nil:
		return m
	default:
		m.Content = fmt.Sprintf("%v", m.Content)
		return m
	}
}

// MergeContent 把新内容合并进已有 Content，保持形态一致（string 拼 string，
// parts 拼 parts）。用于 appendUserMessage / appendAssistantMessage。
func MergeContent(prev, add any) any {
	if add == nil {
		return prev
	}
	// 双方都是 string → 直接拼接
	if ps, ok := prev.(string); ok {
		if as, ok2 := add.(string); ok2 {
			if strings.TrimSpace(ps) == "" {
				return as
			}
			return strings.TrimSpace(ps) + "\n\n" + as
		}
	}
	// 任一方是 parts → 统一拼成 parts 数组
	if DetectMessageKind(prev) == MessageKindMultimodal || DetectMessageKind(add) == MessageKindMultimodal {
		parts := NormalizeParts(prev)
		parts = append(parts, NormalizeParts(add)...)
		return parts
	}
	// 兜底：转字符串拼接
	return PartsToPlainText(prev) + "\n\n" + PartsToPlainText(add)
}

// normalizeImageAttachment 归一化队列附件：识别其是否为图片，并填充正确
// 的 Type 与 MimeType。
//
// 判定优先级：
//  1. 声明的 MIME 已是 image/* → 直接采用
//  2. 内容字节魔数嗅探（http.DetectContentType）→ 最可靠，可识别扩展名错误的图片
//  3. 文件名扩展名白名单（png/jpg/jpeg/gif/webp/bmp）→ 兜底
//
// 若判定不是图片，则原样返回（其它字段不改动）。
func normalizeImageAttachment(att dao.QueueAttachment) dao.QueueAttachment {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(att.MimeType)), "image/") {
		att.Type = "image"
		att.MimeType = strings.ToLower(strings.TrimSpace(att.MimeType))
		return att
	}

	// 字节魔数嗅探：内容可能是 base64（图片）或纯文本
	if data, err := decodeAttachmentContent(att); err == nil && len(data) > 0 {
		if ct := http.DetectContentType(data); strings.HasPrefix(ct, "image/") {
			att.Type = "image"
			att.MimeType = normalizeDetectedImageMime(ct)
			return att
		}
	}

	// 扩展名白名单兜底
	if mime := imageMimeFromExt(att.Name); mime != "" {
		att.Type = "image"
		att.MimeType = mime
		return att
	}

	return att
}

// decodeAttachmentContent 从附件中还原原始字节。
// 图片附件的内容是 base64（可能带 data URL 前缀）。
func decodeAttachmentContent(att dao.QueueAttachment) ([]byte, error) {
	raw := stripDataURLPrefix(strings.TrimSpace(att.Content))
	if raw == "" {
		return nil, fmt.Errorf("附件内容为空")
	}
	if data, err := base64.StdEncoding.DecodeString(raw); err == nil {
		return data, nil
	}
	if data, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
		return data, nil
	}
	return []byte(att.Content), nil
}

// normalizeDetectedImageMime 归一化嗅探出的图片 MIME（统一 jpeg 写法）。
func normalizeDetectedImageMime(ct string) string {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if i := strings.Index(ct, ";"); i > 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	if ct == "image/jpg" {
		return "image/jpeg"
	}
	return ct
}

// imageMimeFromExt 根据文件名扩展名推断图片 MIME（非图片扩展名返回空串）。
func imageMimeFromExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	}
	return ""
}
