//go:build windows

package proc

import (
	"os/exec"
	"strconv"
)

// KillTree 强制终止指定进程及其所有子进程（进程树）。
//
// 为什么必须杀整棵树：
// execute_command 执行的命令常常会再启动子进程（例如用户命令本身是
// `powershell -NoProfile -Command "..."`，或脚本里调用 python/node/git）。
// 这些孙进程会继承父进程的 stdout/stderr 管道句柄。如果只杀父进程，
// 孙进程仍持有管道，导致调用方（Node 的 'close' 事件 / Go 的 cmd.Wait()）
// 永远等不到管道 EOF，从而卡死。taskkill /T 会连同子进程一起终止，
// 管道随之关闭，等待方才能返回。
func KillTree(pid int) {
	if pid <= 0 {
		return
	}
	// /T 终止指定进程及其启动的所有子进程，/F 强制终止。
	// 必须隐藏窗口：桌面版（windowsgui）下 taskkill 是控制台程序，
	// 不隐藏会闪一个黑窗口（每次 execute_command 结束都会调用 KillTree）。
	killCmd := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid))
	HideWindow(killCmd)
	_ = killCmd.Run()
}
