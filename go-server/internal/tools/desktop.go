package tools

import (
	"fmt"
	"strings"
)

// ======================== 桌面控制工具（截图 / 鼠标 / 键盘） ========================
//
// 平台相关实现拆分到 desktop_windows.go / desktop_other.go：
//   - Windows：基于 lxn/win（纯 syscall，无 cgo）+ kbinani/screenshot（GDI）实现
//   - 其他平台：当前不支持，返回明确错误信息
//
// 工具清单：
//   screen_capture       截图（全屏或指定区域）保存为 PNG
//   get_screen_size      获取主屏分辨率
//   get_cursor_position  获取当前鼠标位置
//   mouse_move           移动鼠标到指定坐标
//   mouse_click          鼠标点击（左/右/中键，支持多次）
//   mouse_scroll         鼠标滚轮滚动
//   keyboard_type        输入文本（支持中文，基于 Unicode 注入）
//   keyboard_press       按下组合键（如 ctrl+c / alt+tab / enter）

// ======================== 键盘映射 ========================

// keyNameToVK 将按键名映射为 Windows 虚拟键码。
func keyNameToVK(name string) (uint16, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "ctrl", "control":
		return 0x11, true
	case "alt", "menu":
		return 0x12, true
	case "shift":
		return 0x10, true
	case "win", "super", "meta", "cmd", "windows":
		return 0x5B, true
	case "enter", "return":
		return 0x0D, true
	case "tab":
		return 0x09, true
	case "esc", "escape":
		return 0x1B, true
	case "space", "spacebar":
		return 0x20, true
	case "backspace", "back":
		return 0x08, true
	case "delete", "del":
		return 0x2E, true
	case "insert", "ins":
		return 0x2D, true
	case "home":
		return 0x24, true
	case "end":
		return 0x23, true
	case "pageup", "pgup":
		return 0x21, true
	case "pagedown", "pgdn":
		return 0x22, true
	case "up":
		return 0x26, true
	case "down":
		return 0x28, true
	case "left":
		return 0x25, true
	case "right":
		return 0x27, true
	case "capslock", "caps":
		return 0x14, true
	case "f1":
		return 0x70, true
	case "f2":
		return 0x71, true
	case "f3":
		return 0x72, true
	case "f4":
		return 0x73, true
	case "f5":
		return 0x74, true
	case "f6":
		return 0x75, true
	case "f7":
		return 0x76, true
	case "f8":
		return 0x77, true
	case "f9":
		return 0x78, true
	case "f10":
		return 0x79, true
	case "f11":
		return 0x7A, true
	case "f12":
		return 0x7B, true
	}
	// 单字符：字母 / 数字
	if len(name) == 1 {
		c := name[0]
		if c >= 'a' && c <= 'z' {
			return uint16(c-'a'+'A'), true
		}
		if c >= 'A' && c <= 'Z' {
			return uint16(c), true
		}
		if c >= '0' && c <= '9' {
			return uint16(c), true
		}
	}
	return 0, false
}

// parseKeyCombo 解析组合键串（如 ctrl+c、alt+tab、enter）为按下 / 抬起的虚拟键码序列。
func parseKeyCombo(keys string) ([]uint16, []uint16, error) {
	parts := strings.Split(keys, "+")
	var vks []uint16
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		vk, ok := keyNameToVK(p)
		if !ok {
			return nil, nil, fmt.Errorf("无法识别的按键: %q（支持的组合键如 ctrl+c、alt+tab、enter、f5 等）", p)
		}
		vks = append(vks, vk)
	}
	if len(vks) == 0 {
		return nil, nil, fmt.Errorf("缺少按键：keys 不能为空")
	}
	up := make([]uint16, len(vks))
	for i := range vks {
		up[len(vks)-1-i] = vks[i]
	}
	return vks, up, nil
}

// ======================== 输入结构体 ========================

type ScreenCaptureInput struct {
	SavePath string `json:"save_path" jsonschema:"截图保存路径，PNG 格式（如 C:/shots/a.png 或相对路径）。目录不存在时会自动创建"`
	X        int    `json:"x,omitempty" jsonschema:"截取区域左上角 X 坐标（屏幕像素），省略则整屏"`
	Y        int    `json:"y,omitempty" jsonschema:"截取区域左上角 Y 坐标（屏幕像素），省略则整屏"`
	Width    int    `json:"width,omitempty" jsonschema:"截取区域宽度（像素），省略则整屏"`
	Height   int    `json:"height,omitempty" jsonschema:"截取区域高度（像素），省略则整屏"`
}

type MouseMoveInput struct {
	X int `json:"x" jsonschema:"目标 X 坐标（屏幕像素）"`
	Y int `json:"y" jsonschema:"目标 Y 坐标（屏幕像素）"`
}

type MouseClickInput struct {
	X        int    `json:"x,omitempty" jsonschema:"点击位置 X 坐标，省略则在当前位置点击"`
	Y        int    `json:"y,omitempty" jsonschema:"点击位置 Y 坐标，省略则在当前位置点击"`
	Button   string `json:"button,omitempty" jsonschema:"按键：left(左键,默认) / right(右键) / middle(中键)"`
	Clicks   int    `json:"clicks,omitempty" jsonschema:"点击次数，默认 1（2 表示双击）"`
	Interval int    `json:"interval_ms,omitempty" jsonschema:"多次点击的间隔（毫秒），默认 80"`
}

type MouseScrollInput struct {
	X      int `json:"x,omitempty" jsonschema:"滚动位置 X 坐标，省略则在当前位置"`
	Y      int `json:"y,omitempty" jsonschema:"滚动位置 Y 坐标，省略则在当前位置"`
	Clicks int `json:"clicks" jsonschema:"滚动量，正数向上滚、负数向下滚（1 约等于一个刻度）"`
}

type KeyboardTypeInput struct {
	Text       string `json:"text" jsonschema:"要输入的文本，支持中文、英文、数字与符号"`
	IntervalMs int    `json:"interval_ms,omitempty" jsonschema:"相邻字符间延时（毫秒），默认 20，可调大避免过快丢失"`
}

type KeyboardPressInput struct {
	Keys string `json:"keys" jsonschema:"组合键，用 + 连接，如 ctrl+c、ctrl+shift+esc、alt+tab、enter、f5、win+d 等"`
}

type noArgs struct{}

// ======================== 工具自注册 ========================

func init() {
	RegisterMcpTool("desktop", "screen_capture", "截图工具：截取整个屏幕或指定区域并保存为 PNG 文件，返回保存路径。适合需要查看当前桌面画面时先用本工具截图。", handleScreenCapture)
	RegisterMcpTool("desktop", "get_screen_size", "获取主屏幕分辨率（宽 x 高，单位像素）。", handleGetScreenSize)
	RegisterMcpTool("desktop", "get_cursor_position", "获取当前鼠标所在位置的坐标（屏幕像素）。", handleGetCursorPosition)
	RegisterMcpTool("desktop", "mouse_move", "移动鼠标指针到指定屏幕坐标 (x, y)。", handleMouseMove)
	RegisterMcpTool("desktop", "mouse_click", "在指定位置（或当前位置）执行鼠标点击，支持左/右/中键与多次点击。", handleMouseClick)
	RegisterMcpTool("desktop", "mouse_scroll", "在指定位置（或当前位置）滚动鼠标滚轮。", handleMouseScroll)
	RegisterMcpTool("desktop", "keyboard_type", "向当前聚焦窗口输入一段文本（基于 Unicode 注入，支持中文）。", handleKeyboardType)
	RegisterMcpTool("desktop", "keyboard_press", "按下组合键或功能键（如 ctrl+c、alt+tab、enter、f5、win+d 等）。", handleKeyboardPress)
}

// ======================== typed handlers ========================

func handleScreenCapture(in ScreenCaptureInput) (string, error) {
	if strings.TrimSpace(in.SavePath) == "" {
		return "缺少必填参数: save_path（截图保存路径）", nil
	}
	savePath := ResolvePath(in.SavePath)
	return desktopCaptureScreen(in.X, in.Y, in.Width, in.Height, savePath)
}

func handleGetScreenSize(_ noArgs) (string, error) {
	w, h, err := desktopScreenSize()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("主屏分辨率: %d x %d（像素）", w, h), nil
}

func handleGetCursorPosition(_ noArgs) (string, error) {
	x, y, err := desktopCursorPos()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("当前鼠标位置: (%d, %d)", x, y), nil
}

func handleMouseMove(in MouseMoveInput) (string, error) {
	if err := desktopMouseMove(in.X, in.Y); err != nil {
		return "", err
	}
	return fmt.Sprintf("鼠标已移动到 (%d, %d)", in.X, in.Y), nil
}

func handleMouseClick(in MouseClickInput) (string, error) {
	btn := strings.ToLower(strings.TrimSpace(in.Button))
	if btn == "" {
		btn = "left"
	}
	if btn != "left" && btn != "right" && btn != "middle" {
		return "button 参数无效: 只能是 left / right / middle", nil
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
		return "", err
	}
	pos := "当前位置"
	if x >= 0 && y >= 0 {
		pos = fmt.Sprintf("(%d, %d)", x, y)
	}
	return fmt.Sprintf("已在 %s 执行 %s 键点击 %d 次", pos, btn, clicks), nil
}

func handleMouseScroll(in MouseScrollInput) (string, error) {
	if in.Clicks == 0 {
		return "clicks 不能为 0", nil
	}
	x, y := in.X, in.Y
	if in.X == 0 && in.Y == 0 {
		x, y = -1, -1
	}
	if err := desktopMouseScroll(x, y, in.Clicks); err != nil {
		return "", err
	}
	dir := "向上"
	if in.Clicks < 0 {
		dir = "向下"
	}
	return fmt.Sprintf("已%s滚动 %d 格", dir, absInt(in.Clicks)), nil
}

func handleKeyboardType(in KeyboardTypeInput) (string, error) {
	if in.Text == "" {
		return "缺少必填参数: text（要输入的文本）", nil
	}
	interval := in.IntervalMs
	if interval <= 0 {
		interval = 20
	}
	if err := desktopKeyboardType(in.Text, interval); err != nil {
		return "", err
	}
	return fmt.Sprintf("已输入 %d 个字符", len([]rune(in.Text))), nil
}

func handleKeyboardPress(in KeyboardPressInput) (string, error) {
	if strings.TrimSpace(in.Keys) == "" {
		return "缺少必填参数: keys（组合键，如 ctrl+c）", nil
	}
	down, up, err := parseKeyCombo(in.Keys)
	if err != nil {
		return err.Error(), nil
	}
	if err := desktopKeyboardPress(down, up); err != nil {
		return "", err
	}
	return fmt.Sprintf("已按下组合键: %s", in.Keys), nil
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}