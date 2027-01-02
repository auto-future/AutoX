package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/service"
)

// ======================== 截屏（返回 image content 消息） ========================
//
// screen_recognize：截取整个屏幕或指定区域，直接返回 image 类型的 content 消息。
//
// 行为变化：工具内部不再调用多模态 LLM 识别截图，而是把截图作为 image content
// 返回给自主智能体；智能体在组装 message 时按内容类型（text / image）拼装
// 多模态 parts 交给模型识别，识别推理由主模型一步完成。
//
// 输入：可选区域 x/y/width/height、可选截图保存路径 save_path。
// （prompt 字段已废弃，仅为兼容旧调用保留，会被忽略。）

// ScreenRecognizeInput 截屏工具的输入。
type ScreenRecognizeInput struct {
	Prompt   string `json:"prompt,omitempty" jsonschema:"已废弃（保留兼容）：工具不再内部识别，截图以 image content 返回给模型自行识别"`
	X        int    `json:"x,omitempty" jsonschema:"截取区域左上角 X 坐标（屏幕像素），省略则整屏"`
	Y        int    `json:"y,omitempty" jsonschema:"截取区域左上角 Y 坐标（屏幕像素），省略则整屏"`
	Width    int    `json:"width,omitempty" jsonschema:"截取区域宽度（像素），省略则整屏"`
	Height   int    `json:"height,omitempty" jsonschema:"截取区域高度（像素），省略则整屏"`
	SavePath string `json:"save_path,omitempty" jsonschema:"可选：截图保存路径（PNG 格式）。不填则用临时文件，读取后自动删除"`
}

func init() {
	RegisterMcpContentTool("desktop", "screen_recognize", "截屏工具：截取整个屏幕或指定区域，直接返回 image 类型的 content 消息（截图本身），不调用 LLM 识别。可选区域 x/y/width/height、可选截图保存路径 save_path。", handleScreenRecognize)
}

func handleScreenRecognize(in ScreenRecognizeInput) (service.ToolOutput, error) {
	savePath := strings.TrimSpace(in.SavePath)
	isTemp := false
	if savePath == "" {
		savePath = filepath.Join(os.TempDir(), fmt.Sprintf("autox_screen_%d.png", time.Now().UnixNano()))
		isTemp = true
	} else {
		savePath = ResolvePath(savePath)
	}

	if _, err := desktopCaptureScreen(in.X, in.Y, in.Width, in.Height, savePath); err != nil {
		return service.TextOutput(fmt.Sprintf("截图失败: %v", err)), nil
	}

	data, err := os.ReadFile(savePath)
	if isTemp {
		_ = os.Remove(savePath)
	}
	if err != nil {
		return service.TextOutput(fmt.Sprintf("截图成功但读取图片失败（截图路径: %s）: %v", savePath, err)), nil
	}

	text := "已截屏（整屏或指定区域），图片内容见下方 image content。"
	if !isTemp {
		text = fmt.Sprintf("已截屏，截图已保存至 %s，图片内容见下方 image content。", savePath)
	}
	return service.ImageBytesOutput(text, data, "image/png"), nil
}
