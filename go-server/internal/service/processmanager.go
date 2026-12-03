package service

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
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

	if ok {
		// 获取 PID：优先从 cmd.Process，否则从数据库（恢复的进程 cmd 为 nil）
		var pid int
		if rp.cmd != nil && rp.cmd.Process != nil {
			pid = rp.cmd.Process.Pid
		} else if p.PID != nil {
			pid = *p.PID
		}
		if pid > 0 {
			proc.KillTree(pid)
			rp.append("system", fmt.Sprintf("[%s] 已发送停止信号", time.Now().Format("15:04:05")))
		}
	}

	// 从运行表中移除
	runningMu.Lock()
	delete(running, id)
	runningMu.Unlock()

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

// isProcessAlive 检查指定 PID 的进程是否仍在运行（跨平台）。
func isProcessAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	// 在 Unix 上发送信号 0 检测进程是否存在；Windows 上 FindProcess 即表示存在
	if runtime.GOOS == "windows" {
		// Windows: FindProcess 总会成功，通过 Wait 的特定错误判断
		// 使用 Signal(syscall.Signal(0)) 在 Windows 上不可靠，改用 tasklist
		cmd := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH")
		proc.HideWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return false
		}
		return strings.Contains(string(out), fmt.Sprintf("%d", pid))
	}
	// Unix/Linux: 发送信号 0
	err = p.Signal(syscall.Signal(0))
	return err == nil
}

// RecoverProjectProcessesOnBoot 服务启动时恢复进程状态。
// 对数据库中标记为 running 的进程：
//   - 如果对应 PID 的进程仍存活 → 重新关联到内存运行表
//   - 如果对应 PID 的进程已不存在 → 重置为 stopped
func RecoverProjectProcessesOnBoot() {
	runningProcs, err := dao.GetRunningProcesses()
	if err != nil {
		fmt.Printf("[Process] 查询运行中进程失败: %v\n", err)
		return
	}

	if len(runningProcs) == 0 {
		fmt.Println("[Process] 没有需要恢复的进程")
		return
	}

	recovered := 0
	for _, p := range runningProcs {
		if p.PID == nil {
			// 没有 PID 记录，无法恢复
			fmt.Printf("[Process] 进程 [%s] (id=%d) 无 PID 记录，重置为 stopped\n", p.Name, p.ID)
			_ = dao.SetProjectProcessStatus(p.ID, "stopped", nil)
			continue
		}

		pid := *p.PID
		if isProcessAlive(pid) {
			// 进程仍在运行，重新关联到 running map
			rp := &runningProcess{
				cmd:         nil, // 无法重新获取旧进程的 exec.Cmd 句柄
				processID:   p.ID,
				processName: p.Name,
			}
			rp.append("system", fmt.Sprintf("[%s] AutoX 服务重启，已恢复进程关联 (PID=%d)", time.Now().Format("15:04:05"), pid))

			runningMu.Lock()
			running[p.ID] = rp
			runningMu.Unlock()

			// 后台轮询监控：恢复的进程没有 cmd.Wait，需定期检查是否退出
			go func(procID int64, procPID int, rproc *runningProcess) {
				ticker := time.NewTicker(10 * time.Second)
				defer ticker.Stop()
				for range ticker.C {
					runningMu.Lock()
					_, exists := running[procID]
					runningMu.Unlock()
					if !exists {
						return // 已被 stop 或其他方式清理
					}
					if !isProcessAlive(procPID) {
						rproc.append("system", fmt.Sprintf("[%s] 进程已退出（轮询检测）", time.Now().Format("15:04:05")))
						runningMu.Lock()
						delete(running, procID)
						runningMu.Unlock()
						_ = dao.SetProjectProcessStatus(procID, "stopped", nil)
						fmt.Printf("[Process] 进程 [%s] (id=%d, PID=%d) 已退出\n", rproc.processName, procID, procPID)
						return
					}
				}
			}(p.ID, pid, rp)

			recovered++
			fmt.Printf("[Process] 已恢复进程 [%s] (id=%d, PID=%d)\n", p.Name, p.ID, pid)
		} else {
			// 进程已不存在，重置状态
			fmt.Printf("[Process] 进程 [%s] (id=%d, PID=%d) 已退出，重置为 stopped\n", p.Name, p.ID, pid)
			_ = dao.SetProjectProcessStatus(p.ID, "stopped", nil)
		}
	}

	fmt.Printf("[Process] 恢复完成: %d 个进程已恢复, %d 个已退出\n", recovered, len(runningProcs)-recovered)
}

// ResetProjectProcessesOnBoot 服务启动时重置残留状态（已废弃，请使用 RecoverProjectProcessesOnBoot）
// Deprecated: 使用 RecoverProjectProcessesOnBoot 代替，以支持进程状态持久化恢复。
func ResetProjectProcessesOnBoot() {
	RecoverProjectProcessesOnBoot()
}
