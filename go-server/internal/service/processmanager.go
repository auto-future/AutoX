package service

import (
	"bufio"
	"fmt"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/proc"
)

// processLogLimit 日志环形缓冲保留的最大行数
const processLogLimit = 300

// runningProcess 记录一个正在运行的进程句柄与日志
type runningProcess struct {
	cmd         *exec.Cmd
	processID   int64
	processName string
	logs        []string
	mu          sync.Mutex
}

// append 追加一行日志：同时写入内存环形缓冲与数据库（持久化）。
// stream 取值：stdout / stderr / system
func (rp *runningProcess) append(stream, line string) {
	rp.mu.Lock()
	rp.logs = append(rp.logs, line)
	if len(rp.logs) > processLogLimit {
		rp.logs = rp.logs[len(rp.logs)-processLogLimit:]
	}
	rp.mu.Unlock()

	// 落库失败不影响进程运行，仅打印告警
	if err := dao.AppendProcessLog(rp.processID, rp.processName, stream, line); err != nil {
		fmt.Printf("[Process] 写入进程日志失败: %v\n", err)
	}
}

func (rp *runningProcess) snapshot() []string {
	rp.mu.Lock()
	defer rp.mu.Unlock()

	out := make([]string, len(rp.logs))
	copy(out, rp.logs)
	return out
}

var (
	runningMu sync.Mutex
	running   = map[int64]*runningProcess{}
)

// StartProjectProcess 启动指定项目进程。
// 已在运行时返回错误，避免重复拉起导致端口冲突。
func StartProjectProcess(id int64) (*dao.ProjectProcess, error) {
	p, err := dao.GetProjectProcess(id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("项目进程不存在")
	}

	runningMu.Lock()
	if _, ok := running[id]; ok {
		runningMu.Unlock()
		return nil, fmt.Errorf("进程已在运行中")
	}
	runningMu.Unlock()

	// 按平台选择 shell：Windows 用 cmd /c，其他用 sh -c
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", p.Command)
	} else {
		cmd = exec.Command("sh", "-c", p.Command)
	}
	if p.WorkDir != "" {
		cmd.Dir = p.WorkDir
	}
	proc.HideWindow(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("获取标准输出失败: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("获取错误输出失败: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动进程失败: %w", err)
	}

	rp := &runningProcess{cmd: cmd, processID: id, processName: p.Name}
	rp.append("system", fmt.Sprintf("[%s] 启动命令: %s", time.Now().Format("15:04:05"), p.Command))
	if p.WorkDir != "" {
		rp.append("system", fmt.Sprintf("[%s] 工作目录: %s", time.Now().Format("15:04:05"), p.WorkDir))
	}

	// 异步收集输出
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			rp.append("stdout", scanner.Text())
		}
	}()
	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			rp.append("stderr", scanner.Text())
		}
	}()

	runningMu.Lock()
	running[id] = rp
	runningMu.Unlock()

	pid := cmd.Process.Pid
	if err := dao.SetProjectProcessStatus(id, "running", &pid); err != nil {
		// 状态写库失败时回滚进程
		proc.KillTree(pid)
		runningMu.Lock()
		delete(running, id)
		runningMu.Unlock()
		return nil, err
	}

	// 进程退出后自动同步状态
	go func() {
		err := cmd.Wait()
		exitMsg := "进程已退出"
		if err != nil {
			exitMsg = "进程已退出: " + err.Error()
		}
		rp.append("system", fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), exitMsg))

		runningMu.Lock()
		delete(running, id)
		runningMu.Unlock()

		_ = dao.SetProjectProcessStatus(id, "stopped", nil)
	}()

	return dao.GetProjectProcess(id)
}

// StopProjectProcess 停止指定项目进程（杀整棵进程树，避免子进程残留占端口）。
func StopProjectProcess(id int64) (*dao.ProjectProcess, error) {
	p, err := dao.GetProjectProcess(id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("项目进程不存在")
	}

	runningMu.Lock()
	rp, ok := running[id]
	runningMu.Unlock()

	if ok && rp.cmd.Process != nil {
		proc.KillTree(rp.cmd.Process.Pid)
		rp.append("system", fmt.Sprintf("[%s] 已发送停止信号", time.Now().Format("15:04:05")))
	}

	// 无论是否在运行表里，都把状态置为 stopped（可能进程已自行退出）
	if err := dao.SetProjectProcessStatus(id, "stopped", nil); err != nil {
		return nil, err
	}
	return dao.GetProjectProcess(id)
}

// GetProjectProcessLogs 返回指定进程的最近日志（内存缓冲，供进程管理页实时查看）
func GetProjectProcessLogs(id int64) []string {
	runningMu.Lock()
	rp, ok := running[id]
	runningMu.Unlock()
	if !ok {
		return []string{}
	}
	return rp.snapshot()
}

// IsProjectProcessRunning 判断进程是否在运行表中
func IsProjectProcessRunning(id int64) bool {
	runningMu.Lock()
	defer runningMu.Unlock()
	_, ok := running[id]
	return ok
}

// ResetProjectProcessesOnBoot 服务启动时重置残留状态
func ResetProjectProcessesOnBoot() {
	if err := dao.ResetAllProjectProcessStatus(); err != nil {
		fmt.Printf("[Process] 重置进程状态失败: %v\n", err)
	}
}
