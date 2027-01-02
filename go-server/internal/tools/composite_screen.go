package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/service"
)

// ======================== 复合操作：鼠标操作 + 截屏（返回 image content） ========================
//
// 把「鼠标移动 / 鼠标滚动 / 鼠标点击」与「截屏」组合成一步完成的复合工具，
// 避免 Agent 拆成多步调用。
//
// 行为变化：不再在工具内部调用多模态 LLM 识别截图，截屏以 image 类型 content 消息
// 返回给自主智能体，由智能体在组装 message 时按内容类型拼装多模态 parts。
//
// 工具清单（group: desktop）：
//   mouse_move_recognize    移动鼠标 → 截屏
//   mouse_scroll_recognize  滚动滚轮 → 截屏
//   mouse_click_recognize   点击 → 截屏
//
// 说明：工具名保留 *_recognize（兼容既有调用与提示词），但执行语义已改为「动作 + 截屏」。

// defaultRecognizeWaitMs 复合操作后等待画面渲染的默认时长（毫秒）。
const defaultRecognizeWaitMs = 300

// ======================== 输入结构体 ========================

// MouseMoveRecognizeInput 移动鼠标 + 截屏。
type MouseMoveRecognizeInput struct {
	X         int    `json:"x" jsonschema:"移动目标的 X 坐标（屏幕像素）"`
	Y         int    `json:"y" jsonschema:"移动目标的 Y 坐标（屏幕像素）"`
	Prompt    string `json:"prompt,omitempty" jsonschema:"已废弃（保留兼容）：工具不再内部识别，截图以 image content 返回给模型自行识别"`
	WaitMs    int    `json:"wait_ms,omitempty" jsonschema:"移动后等待画面稳定的时长（毫秒），默认 300"`
	RecX      int    `json:"rec_x,omitempty" jsonschema:"截屏区域左上角 X 坐标（屏幕像素），省略则整屏"`
	RecY      int    `json:"rec_y,omitempty" jsonschema:"截屏区域左上角 Y 坐标（屏幕像素），省略则整屏"`
	RecWidth  int    `json:"rec_width,omitempty" jsonschema:"截屏区域宽度（像素），省略则整屏"`
	RecHeight int    `json:"rec_height,omitempty" jsonschema:"截屏区域高度（像素），省略则整屏"`
	SavePath  string `json:"save_path,omitempty" jsonschema:"可选：截图保存路径（PNG）。不填则用临时文件，读取后自动删除"`
}

// MouseScrollRecognizeInput 滚动鼠标滚轮 + 截屏。
type MouseScrollRecognizeInput struct {
	Clicks    int    `json:"clicks" jsonschema:"滚动量，正数向上滚、负数向下滚（1 约等于一个刻度）"`
	X         int    `json:"x,omitempty" jsonschema:"滚动位置的 X 坐标，省略则在当前鼠标位置滚动"`
	Y         int    `json:"y,omitempty" jsonschema:"滚动位置的 Y 坐标，省略则在当前鼠标位置滚动"`
	Prompt    string `json:"prompt,omitempty" jsonschema:"已废弃（保留兼容）：工具不再内部识别，截图以 image content 返回给模型自行识别"`
	WaitMs    int    `json:"wait_ms,omitempty" jsonschema:"滚动后等待画面稳定的时长（毫秒），默认 300"`
	RecX      int    `json:"rec_x,omitempty" jsonschema:"截屏区域左上角 X 坐标（屏幕像素），省略则整屏"`
	RecY      int    `json:"rec_y,omitempty" jsonschema:"截屏区域左上角 Y 坐标（屏幕像素），省略则整屏"`
	RecWidth  int    `json:"rec_width,omitempty" jsonschema:"截屏区域宽度（像素），省略则整屏"`
	RecHeight int    `json:"rec_height,omitempty" jsonschema:"截屏区域高度（像素），省略则整屏"`
	SavePath  string `json:"save_path,omitempty" jsonschema:"可选：截图保存路径（PNG）。不填则用临时文件，读取后自动删除"`
}

// MouseClickRecognizeInput 鼠标点击 + 截屏。
type MouseClickRecognizeInput struct {
	X         int    `json:"x,omitempty" jsonschema:"点击位置 X 坐标，省略则在当前位置点击"`
	Y         int    `json:"y,omitempty" jsonschema:"点击位置 Y 坐标，省略则在当前位置点击"`
	Button    string `json:"button,omitempty" jsonschema:"按键：left(左键,默认) / right(右键) / middle(中键)"`
	Clicks    int    `json:"clicks,omitempty" jsonschema:"点击次数，默认 1（2 表示双击）"`
	Interval  int    `json:"interval_ms,omitempty" jsonschema:"多次点击的间隔（毫秒），默认 80"`
	Prompt    string `json:"prompt,omitempty" jsonschema:"已废弃（保留兼容）：工具不再内部识别，截图以 image content 返回给模型自行识别"`
	WaitMs    int    `json:"wait_ms,omitempty" jsonschema:"点击后等待画面稳定的时长（毫秒），默认 300"`
	RecX      int    `json:"rec_x,omitempty" jsonschema:"截屏区域左上角 X 坐标（屏幕像素），省略则整屏"`
	RecY      int    `json:"rec_y,omitempty" jsonschema:"截屏区域左上角 Y 坐标（屏幕像素），省略则整屏"`
	RecWidth  int    `json:"rec_width,omitempty" jsonschema:"截屏区域宽度（像素），省略则整屏"`
	RecHeight int    `json:"rec_height,omitempty" jsonschema:"截屏区域高度（像素），省略则整屏"`
	SavePath  string `json:"save_path,omitempty" jsonschema:"可选：截图保存路径（PNG）。不填则用临时文件，读取后自动删除"`
}

// ======================== 工具自注册 ========================

func init() {
	RegisterMcpContentTool("desktop", "mouse_move_recognize", "复合操作：移动鼠标到 (x, y) → 等待画面稳定 → 截屏，返回 image 类型的 content 消息（不再内部调用 LLM 识别）。", handleMouseMoveRecognize)
	RegisterMcpContentTool("desktop", "mouse_scroll_recognize", "复合操作：滚动鼠标滚轮（可先在指定坐标定位）→ 等待画面稳定 → 截屏，返回 image 类型的 content 消息（不再内部调用 LLM 识别）。", handleMouseScrollRecognize)
	RegisterMcpContentTool("desktop", "mouse_click_recognize", "复合操作：在指定位置（或当前位置）点击鼠标 → 等待画面稳定 → 截屏，返回 image 类型的 content 消息（不再内部调用 LLM 识别）。", handleMouseClickRecognize)
}

// ======================== 公共实现 ========================

// compositeCapture 等待 → 截屏，返回 image 内容的 ToolOutput。
// rx/ry/rw/rh 为截屏区域（rw<=0 或 rh<=0 表示整屏）；savePath 为空则用临时文件并在读取后删除。
func compositeCapture(prefix string, waitMs int, rx, ry, rw, rh int, savePath string) (service.ToolOutput, error) {
	if d := waitMs; d > 0 {
		time.Sleep(time.Duration(d) * time.Millisecond)
	}

	path := strings.TrimSpace(savePath)
	isTemp := false
	if path == "" {
		path = filepath.Join(os.TempDir(), fmt.Sprintf("autox_composite_%d.png", time.Now().UnixNano()))
		isTemp = true
	} else {
		path = ResolvePath(path)
	}

	if _, err := desktopCaptureScreen(rx, ry, rw, rh, path); err != nil {
		return service.TextOutput(fmt.Sprintf("截图失败: %v", err)), nil
	}

	data, err := os.ReadFile(path)
	if isTemp {
		_ = os.Remove(path)
	}
	if err != nil {
		return service.TextOutput(fmt.Sprintf("截图成功但读取图片失败（截图路径: %s）: %v", path, err)), nil
	}

	text := prefix + "，截图内容见下方 image content。"
	if !isTemp {
		text = fmt.Sprintf("%s，截图已保存至 %s，图片内容见下方 image content。", prefix, path)
	}
	return service.ImageBytesOutput(text, data, "image/png"), nil
}

// resolveWaitMs 归一化等待时长：<=0 时取默认值。
func resolveWaitMs(ms int) int {
	if ms <= 0 {
		return defaultRecognizeWaitMs
	}
	return ms
}

// ======================== handlers ========================

func handleMouseMoveRecognize(in MouseMoveRecognizeInput) (service.ToolOutput, error) {
	if err := desktopMouseMove(in.X, in.Y); err != nil {
		return service.TextOutput(fmt.Sprintf("移动鼠标失败: %v", err)), nil
	}
	return compositeCapture(
		fmt.Sprintf("鼠标已移动到 (%d, %d)，等待 %d ms 后截屏", in.X, in.Y, resolveWaitMs(in.WaitMs)),
		resolveWaitMs(in.WaitMs), in.RecX, in.RecY, in.RecWidth, in.RecHeight, in.SavePath)
}

func handleMouseScrollRecognize(in MouseScrollRecognizeInput) (service.ToolOutput, error) {
	if in.Clicks == 0 {
		return service.TextOutput("clicks 不能为 0"), nil
	}

	x, y := in.X, in.Y
	if in.X == 0 && in.Y == 0 {
		x, y = -1, -1
	}
	if err := desktopMouseScroll(x, y, in.Clicks); err != nil {
		return service.TextOutput(fmt.Sprintf("滚动鼠标失败: %v", err)), nil
	}

	direction := "向上"
	if in.Clicks < 0 {
		direction = "向下"
	}
	return compositeCapture(
		fmt.Sprintf("已%s滚动 %d 格，等待 %d ms 后截屏", direction, absInt(in.Clicks), resolveWaitMs(in.WaitMs)),
		resolveWaitMs(in.WaitMs), in.RecX, in.RecY, in.RecWidth, in.RecHeight, in.SavePath)
}

func handleMouseClickRecognize(in MouseClickRecognizeInput) (service.ToolOutput, error) {
	btn := strings.ToLower(strings.TrimSpace(in.Button))
	if btn == "" {
		btn = "left"
	}
	if btn != "left" && btn != "right" && btn != "middle" {
		return service.TextOutput("button 参数无效: 只能是 left / right / middle"), nil
	}
	clicks := in.Clicks
	if clicks <= 0 {
		clicks = 1
	}
	interval := in.Interval
	if interval <= 0 {
		interval = 80
	}
	x, y := in.X, in.Y
	if in.X == 0 && in.Y == 0 {
		x, y = -1, -1
	}
	if err := desktopMouseClick(x, y, btn, clicks, interval); err != nil {
		return service.TextOutput(fmt.Sprintf("点击鼠标失败: %v", err)), nil
	}

	pos := "当前位置"
	if x >= 0 && y >= 0 {
		pos = fmt.Sprintf("(%d, %d)", x, y)
	}
	return compositeCapture(
		fmt.Sprintf("已在 %s 执行 %s 键点击 %d 次，等待 %d ms 后截屏", pos, btn, clicks, resolveWaitMs(in.WaitMs)),
		resolveWaitMs(in.WaitMs), in.RecX, in.RecY, in.RecWidth, in.RecHeight, in.SavePath)
}
