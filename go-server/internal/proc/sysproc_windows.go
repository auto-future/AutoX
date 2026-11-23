//go:build windows

package proc

import (
	"os/exec"
	"syscall"
)

// CREATE_NO_WINDOW：不为子进程分配控制台窗口
const createNoWindow = 0x08000000

// HideWindow 隐藏子进程的控制台窗口。
// 桌面版（Wails，windowsgui 子系统）本身没有控制台，直接 exec 一个 console 程序
// （powershell / git / cmd 等）时 Windows 会为它新建一个黑窗口，必须显式隐藏。
func HideWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
