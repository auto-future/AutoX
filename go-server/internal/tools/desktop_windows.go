//go:build windows

package tools

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/kbinani/screenshot"
	"github.com/lxn/win"
)

// ======================== Windows 实现（lxn/win + kbinani/screenshot，纯 syscall 无 cgo） ========================

// sendKeyInput 发送一个键盘输入事件。
// vk 为虚拟键码；scan 为扫描码（Unicode 注入时用它承载 UTF-16 码元）；flags 为 KEYEVENTF_* 标志。
func sendKeyInput(vk uint16, scan uint16, flags uint32) {
	var in win.KEYBD_INPUT
	in.Type = win.INPUT_KEYBOARD
	in.Ki.WVk = vk
	in.Ki.WScan = scan
	in.Ki.DwFlags = flags
	win.SendInput(1, unsafe.Pointer(&in), int32(unsafe.Sizeof(in)))
}

// sendMouseInput 发送一个鼠标输入事件。
func sendMouseInput(flags uint32, mouseData uint32) {
	var in win.MOUSE_INPUT
	in.Type = win.INPUT_MOUSE
	in.Mi.DwFlags = flags
	in.Mi.MouseData = mouseData
	win.SendInput(1, unsafe.Pointer(&in), int32(unsafe.Sizeof(in)))
}

// desktopCaptureScreen 截取屏幕区域并保存为 PNG。
func desktopCaptureScreen(x, y, w, h int, savePath string) (string, error) {
	// 未指定区域则截取主屏
	var img *image.RGBA
	var err error
	if w <= 0 || h <= 0 {
		img, err = screenshot.CaptureDisplay(0)
		if err != nil {
			return "", fmt.Errorf("截图失败: %w", err)
		}
	} else {
		img, err = screenshot.CaptureRect(image.Rect(x, y, x+w, y+h))
		if err != nil {
			return "", fmt.Errorf("截图失败: %w", err)
		}
	}

	// 确保目录存在
	if dir := filepath.Dir(savePath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("创建截图目录失败: %w", err)
		}
	}

	f, err := os.Create(savePath)
	if err != nil {
		return "", fmt.Errorf("创建截图文件失败: %w", err)
	}
	defer f.Close()

	if err := png.Encode(f, img); err != nil {
		return "", fmt.Errorf("PNG 编码失败: %w", err)
	}

	return fmt.Sprintf("截图已保存: %s（尺寸 %d x %d 像素）", savePath, img.Bounds().Dx(), img.Bounds().Dy()), nil
}

// desktopScreenSize 返回主屏宽高。
func desktopScreenSize() (int, int, error) {
	w := int(win.GetSystemMetrics(win.SM_CXSCREEN))
	h := int(win.GetSystemMetrics(win.SM_CYSCREEN))
	if w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("获取屏幕分辨率失败")
	}
	return w, h, nil
}

// desktopCursorPos 返回当前鼠标坐标。
func desktopCursorPos() (int, int, error) {
	var pt win.POINT
	if !win.GetCursorPos(&pt) {
		return 0, 0, fmt.Errorf("获取鼠标位置失败")
	}
	return int(pt.X), int(pt.Y), nil
}

// desktopMouseMove 移动鼠标到 (x, y)。
func desktopMouseMove(x, y int) error {
	if !win.SetCursorPos(int32(x), int32(y)) {
		return fmt.Errorf("移动鼠标失败（坐标可能超出屏幕范围）")
	}
	return nil
}

// desktopMouseClick 在 (x, y) 点击（x/y 为 -1 表示当前位置）。
func desktopMouseClick(x, y int, button string, clicks int, intervalMs int) error {
	if x >= 0 && y >= 0 {
		if err := desktopMouseMove(x, y); err != nil {
			return err
		}
	}

	var down, up uint32
	switch button {
	case "left":
		down, up = win.MOUSEEVENTF_LEFTDOWN, win.MOUSEEVENTF_LEFTUP
	case "right":
		down, up = win.MOUSEEVENTF_RIGHTDOWN, win.MOUSEEVENTF_RIGHTUP
	case "middle":
		down, up = win.MOUSEEVENTF_MIDDLEDOWN, win.MOUSEEVENTF_MIDDLEUP
	default:
		return fmt.Errorf("无效的鼠标按键: %s", button)
	}

	for i := 0; i < clicks; i++ {
		sendMouseInput(down, 0)
		sendMouseInput(up, 0)
		if clicks > 1 && i < clicks-1 {
			time.Sleep(time.Duration(intervalMs) * time.Millisecond)
		}
	}
	return nil
}

// desktopMouseScroll 在 (x, y) 滚动（x/y 为 -1 表示当前位置）。clicks>0 向上，<0 向下。
func desktopMouseScroll(x, y, clicks int) error {
	if x >= 0 && y >= 0 {
		if err := desktopMouseMove(x, y); err != nil {
			return err
		}
	}
	// 一个刻度 = 120（WHEEL_DELTA）
	data := uint32(clicks * 120)
	sendMouseInput(win.MOUSEEVENTF_WHEEL, data)
	return nil
}

// desktopKeyboardType 输入文本（基于 KEYEVENTF_UNICODE，支持中文）。
func desktopKeyboardType(text string, intervalMs int) error {
	delay := time.Duration(intervalMs) * time.Millisecond
	for _, r := range text {
		units := utf16.Encode([]rune{r})
		for _, u := range units {
			sendKeyInput(0, u, win.KEYEVENTF_UNICODE)
			sendKeyInput(0, u, win.KEYEVENTF_UNICODE|win.KEYEVENTF_KEYUP)
		}
		if delay > 0 {
			time.Sleep(delay)
		}
	}
	return nil
}

// desktopKeyboardPress 按下/抬起一组虚拟键码（down 顺序按下，up 逆序抬起）。
func desktopKeyboardPress(down []uint16, up []uint16) error {
	for _, vk := range down {
		sendKeyInput(vk, 0, 0)
	}
	for _, vk := range up {
		sendKeyInput(vk, 0, win.KEYEVENTF_KEYUP)
	}
	return nil
}
