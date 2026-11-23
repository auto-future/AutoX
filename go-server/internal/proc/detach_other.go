//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
)

// DetachBackground 把命令配置为「后台独立运行」：
// 通过 Setsid 让子进程脱离当前会话与进程组，
// 父进程退出/被终止时不会连带杀死它。
//
// 注意：调用方 Start() 后不要 Wait()，否则会阻塞。
func DetachBackground(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}
