package service

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 队列附件：落盘与还原 ========================
//
// 背景（本文件解决的核心问题）：
//   调度器 v2 执行任务时，只从 chat_messages 取到用户文本 userInput，
//   再构造 ChatParams{Messages: [...]}，**Attachments 从未被赋值**。
//   而 chat.go 的 buildMessages 只有在 len(attachments) > 0 时才会把图片
//   转成 image_url 多模态内容。链路断裂点其实更靠前：前端通过
//   POST /api/message-queue 入队时，附件只带了 name/type/size 三个元数据，
//   图片二进制根本没有离开浏览器。
//
// 修复策略（两段式）：
//   1. 入队：前端把图片 File 读成 base64 一起传 → PersistQueueAttachments
//      落盘到 <DataDir>/uploads/queue/<session>/<ts>_<rand>.<ext>，
//      并把相对 DataDir 的路径回填到 QueueAttachment.URL，随后清空 Content，
//      避免队列 JSON 里塞大段 base64（message_queue.attachments 是 TEXT）。
//   2. 执行：scheduler_v2 在构造 ChatParams 前调用 LoadQueueAttachments，
//      按 URL 读回文件 → 复用 ReadAttachment 生成 ChatAttachment（含 base64），
//      塞进 ChatParams.Attachments，buildMessages 即可正确注入 image_url。

// queueUploadRoot 返回队列附件落盘根目录（<DataDir>/uploads/queue）。
func queueUploadRoot() string {
	return filepath.Join(config.DataDir, "uploads", "queue")
}

// sanitizeSessionDir 把会话 ID 转成安全目录名（避免路径穿越与非法字符）。
// 会话 ID 通常是 "session-1794…" 这类，正常不会触发替换，这里只做兜底。
func sanitizeSessionDir(userID string) string {
	if userID == "" {
		userID = "_default"
	}
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_",
		"?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", " ", "_")
	s := replacer.Replace(userID)
	if s == "" || s == "." || s == ".." {
		s = "_default"
	}
	return s
}

// extFromNameOrMime 推断落盘文件扩展名：优先用 MIME（前端/后端权威类型），
// 文件名扩展名仅作兜底且须在白名单内，避免 .jfif/.heic 等非常规扩展名导致
// 图片落盘扩展名错误、后续读回时被误判为文本。
func extFromNameOrMime(name, mimeType string) string {
	if mt := strings.ToLower(strings.TrimSpace(mimeType)); mt != "" {
		switch mt {
		case "image/png":
			return ".png"
		case "image/jpeg", "image/jpg":
			return ".jpg"
		case "image/gif":
			return ".gif"
		case "image/webp":
			return ".webp"
		case "image/bmp":
			return ".bmp"
		case "text/plain":
			return ".txt"
		}
	}
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
		imageExts := map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".txt": true}
		if imageExts[ext] {
			return ext
		}
	}
	return ".bin"
}

// PersistQueueAttachments 把附件内容落盘并把相对路径回填到 URL。
//
// 入参 atts 是切片，本函数**原地修改**每个元素：
//   - 若 URL 已非空且文件存在 → 认为已落盘，跳过（幂等）
//   - 若 Content 非空 → 解码（图片按 base64，文本按原样）后写入磁盘
//   - 落盘后清空 Content，只保留 URL，避免队列 JSON 膨胀
func PersistQueueAttachments(userID string, atts []dao.QueueAttachment) error {
	if len(atts) == 0 {
		return nil
	}
	dir := filepath.Join(queueUploadRoot(), sanitizeSessionDir(userID))

	for i := range atts {
		a := &atts[i]
		// 已落盘（URL 指向的文件存在）→ 幂等跳过
		if a.URL != "" {
			if abs := resolveQueueAttachmentPath(a.URL); abs != "" {
				if _, err := os.Stat(abs); err == nil {
					continue
				}
			}
		}
		if strings.TrimSpace(a.Content) == "" {
			// 只有元数据（例如历史前端没传内容），保留原样，不报错。
			continue
		}

		eAddr := os.MkdirAll(dir, 0o755)
		if eAddr != nil {
			return fmt.Errorf("创建附件目录失败: %w", eAddr)
		}

		// 图片：Content 是 base64；文本文件：Content 是原文。
		var data []byte
		if strings.EqualFold(a.Type, "image") {
			raw := stripDataURLPrefix(a.Content)
			decoded, err := base64.StdEncoding.DecodeString(raw)
			if err != nil {
				// 兼容 URL-safe base64
				decoded, err = base64.RawURLEncoding.DecodeString(raw)
			}
			if err != nil {
				return fmt.Errorf("附件 %q base64 解码失败: %w", a.Name, err)
			}
			data = decoded
		} else {
			data = []byte(a.Content)
		}

		ext := extFromNameOrMime(a.Name, a.MimeType)
		fileName := fmt.Sprintf("%d_%s%s", time.Now().UnixNano(), randToken(6), ext)
		absPath := filepath.Join(dir, fileName)
		if err := os.WriteFile(absPath, data, 0o644); err != nil {
			return fmt.Errorf("写入附件文件失败: %w", err)
		}

		// URL 存储相对 DataDir 的路径，便于整体迁移数据目录
		rel, err := filepath.Rel(config.DataDir, absPath)
		if err != nil {
			rel = absPath
		}
		a.URL = filepath.ToSlash(rel)
		a.Content = "" // 清空，避免队列 JSON 带着 base64 膨胀
		if a.MimeType == "" && strings.EqualFold(a.Type, "image") {
			a.MimeType = "image/" + strings.TrimPrefix(ext, ".")
		}
	}
	return nil
}

// LoadQueueAttachments 把队列附件还原成 ChatAttachment 列表（供调度器执行时使用）。
//
// 优先级：URL（磁盘文件）> Content（内存/base64）。
// 任一附件无法还原时**跳过该附件**而不是整体失败——避免一个坏附件让整个任务跑不起来。
func LoadQueueAttachments(userID string, rawJSON string) []ChatAttachment {
	if strings.TrimSpace(rawJSON) == "" {
		return nil
	}
	var atts []dao.QueueAttachment
	if err := json.Unmarshal([]byte(rawJSON), &atts); err != nil {
		fmt.Printf("[QueueAttachment] ✗ 解析队列附件失败 session=%s: %v\n", userID, err)
		return nil
	}
	if len(atts) == 0 {
		return nil
	}

	out := make([]ChatAttachment, 0, len(atts))
	for _, a := range atts {
		// 1) 已有磁盘文件 → 直接读取（复用 ReadAttachment 的 mime/截断策略）
		if a.URL != "" {
			abs := resolveQueueAttachmentPath(a.URL)
			if abs != "" {
				if att, err := ReadAttachment(abs, a.Name, a.MimeType); err == nil {
					// ReadAttachment 推断出的 mime 可能与入队时不同，以入队 MIME 为准（更准确）
					if a.MimeType != "" {
						att.MimeType = a.MimeType
					}
					out = append(out, *att)
					continue
				}
			}
		}
		// 2) 只有 base64 内容（老数据/未落盘）
		if strings.TrimSpace(a.Content) != "" {
			mime := a.MimeType
			if mime == "" {
				if strings.EqualFold(a.Type, "image") {
					mime = "image/" + strings.TrimPrefix(extFromNameOrMime(a.Name, ""), ".")
				} else {
					mime = "text/plain"
				}
			}
			content := stripDataURLPrefix(a.Content)
			if !strings.EqualFold(a.Type, "image") {
				// 文本文件不需要 base64 解码，直接使用原文
				content = a.Content
			}
			out = append(out, ChatAttachment{
				Name: a.Name, Type: a.Type, MimeType: mime,
				Content: content, Size: a.Size,
			})
		}
	}
	if len(out) > 0 {
		fmt.Printf("[QueueAttachment] ✓ 还原 %d 个附件（共 %d 条记录）session=%s\n", len(out), len(atts), userID)
	}
	return out
}

// resolveQueueAttachmentPath 把 URL（相对 DataDir 或绝对路径）解析为绝对文件路径。
func resolveQueueAttachmentPath(url string) string {
	if url == "" {
		return ""
	}
	if filepath.IsAbs(url) {
		return url
	}
	// URL 里使用正斜杠，统一转成当前平台分隔符
	rel := filepath.FromSlash(url)
	return filepath.Join(config.DataDir, rel)
}

// stripDataURLPrefix 去掉 data:image/png;base64, 这类前缀（如果前端未剥离）。
func stripDataURLPrefix(s string) string {
	if strings.HasPrefix(s, "data:") {
		if idx := strings.Index(s, ","); idx >= 0 {
			return s[idx+1:]
		}
	}
	return s
}

// randToken 生成随机十六进制串（用于文件名去重）。
func randToken(n int) string {
	const hex = "0123456789abcdef"
	b := make([]byte, n)
	now := time.Now().UnixNano()
	for i := 0; i < n; i++ {
		b[i] = hex[(now>>uint(i*4))&0xF]
	}
	return string(b)
}