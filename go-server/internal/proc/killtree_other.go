//go:build !windows

package proc

import (
	"syscall"
)

// KillTree 强制终止指定进程及其进程组内的所有子进程。
//
// 依赖调用方在启动命令时设置 SysProcAttr.Setpgid = true（见 HideWindow），
// 使子进程成为新进程组的组长，这样向 -pid 发送信号即可覆盖整棵进程树。
// 只杀父进程时，孙进程会继承 stdout/stderr 管道句柄，导致调用方等不到
// 管道 EOF 而卡死，因此必须杀整个进程组。
func KillTree(pid int) {
	if pid <= 0 {
		return
	}
	// 负号表示向整个进程组发送信号
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	// 兜底：万一进程组设置失败，至少杀掉直接子进程
	_ = syscall.Kill(pid, syscall.SIGKILL)
}
