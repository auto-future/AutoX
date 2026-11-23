//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
)

// HideWindow 非 Windows 平台无需隐藏控制台窗口，
// 但需要把子进程放入独立进程组（Setpgid），
// 这样超时时 KillTree 向 -pid 发送信号即可终止整棵进程树，
// 避免孙进程继承 stdout/stderr 管道导致调用方卡死。
func HideWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}
