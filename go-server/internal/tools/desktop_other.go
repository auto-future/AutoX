//go:build !windows

package tools

import (
	"fmt"
)

// 桌面控制工具当前仅在 Windows 上实现（基于 lxn/win + kbinani/screenshot）。
// 其他平台（macOS / Linux）暂不支持，保留接口以便后续扩展。

func desktopCaptureScreen(x, y, w, h int, savePath string) (string, error) {
	return "", fmt.Errorf("桌面控制工具当前仅支持 Windows 平台")
}

func desktopScreenSize() (int, int, error) {
	return 0, 0, fmt.Errorf("桌面控制工具当前仅支持 Windows 平台")
}

func desktopCursorPos() (int, int, error) {
	return 0, 0, fmt.Errorf("桌面控制工具当前仅支持 Windows 平台")
}

func desktopMouseMove(x, y int) error {
	return fmt.Errorf("桌面控制工具当前仅支持 Windows 平台")
}

func desktopMouseClick(x, y int, button string, clicks int, intervalMs int) error {
	return fmt.Errorf("桌面控制工具当前仅支持 Windows 平台")
}

func desktopMouseScroll(x, y, clicks int) error {
	return fmt.Errorf("桌面控制工具当前仅支持 Windows 平台")
}

func desktopKeyboardType(text string, intervalMs int) error {
	return fmt.Errorf("桌面控制工具当前仅支持 Windows 平台")
}

func desktopKeyboardPress(down []uint16, up []uint16) error {
	return fmt.Errorf("桌面控制工具当前仅支持 Windows 平台")
}
