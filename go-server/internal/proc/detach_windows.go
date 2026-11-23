//go:build windows

package proc

import (
	"os/exec"
	"syscall"
)

// CREATE_NEW_PROCESS_GROUP：为新进程创建独立进程组，
// 使其不受父进程控制台信号影响，便于后台独立运行。
const createNewProcessGroup = 0x00000200

// DetachBackground 把命令配置为「后台独立运行」：
//   - 不分配控制台窗口（桌面版 windowsgui 下避免弹黑窗）
//   - 放入独立进程组，父进程退出/被终止时不连带杀死它
//
// 注意：调用方 Start() 后不要 Wait()，否则会阻塞。
func DetachBackground(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow | createNewProcessGroup
}
