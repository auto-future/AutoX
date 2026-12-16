package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/proc"
)

// ======================== Shell 工具 ========================

// CommandTimeout 命令默认超时
const CommandTimeout = 60 * time.Second

var dangerousPatterns = []*regexpWrapper{
	{pattern: `rm\s+(-[a-zA-Z]*f[a-zA-Z]*\s+)*/`, desc: "rm -rf /"},
	{pattern: `mkfs\.`, desc: "mkfs"},
	{pattern: `dd\s+.*of=/dev/`, desc: "dd to device"},
	{pattern: `format\s+[a-zA-Z]:`, desc: "format drive"},
}

type regexpWrapper struct {
	pattern string
	desc    string
}

// IsDangerous 判断命令是否危险
func IsDangerous(command string) bool {
	for _, p := range dangerousPatterns {
		if matchRegexp(p.pattern, command) {
			return true
		}
	}
	return false
}

// ExecuteCommand 执行系统命令（跨平台 UTF-8）
func ExecuteCommand(command, cwd string, timeoutMs int) (string, error) {
	if command == "" {
		return "缺少必填参数: command（要执行的命令）", nil
	}

	timeout := CommandTimeout
	if timeoutMs > 0 {
		timeout = time.Duration(timeoutMs) * time.Millisecond
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	var cleanup func()
	if runtime.GOOS == "windows" {
		// Windows：写入临时 .ps1（UTF-8 BOM）用 -File 执行。
		// 不用 -EncodedCommand：企业 SRP/AppLocker 策略常拦截 EncodedCommand
		// （报错 "Access to %1 has been restricted by your Administrator by policy rule %2"）。
		// 不用 -Command 直接传参：引号/中文转义易出错。
		script := "[Console]::OutputEncoding=[Text.Encoding]::UTF8\n" +
			"$ErrorActionPreference='Continue'\n" +
			command + "\n"
		psFile, dir, ferr := writePS1(script)
		if ferr != nil {
			return fmt.Sprintf("命令执行失败: 创建临时脚本出错: %v", ferr), nil
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", psFile)
	} else {
		cmd = exec.CommandContext(ctx, "bash", "-c", command)
	}
	if cleanup != nil {
		defer cleanup()
	}
	// 桌面版（Wails，windowsgui 子系统）下隐藏子进程控制台窗口，避免执行命令时弹黑窗
	proc.HideWindow(cmd)
	// WaitDelay：命令进程退出后，若其子进程（孙进程）仍持有 stdout/stderr 管道句柄，
	// cmd.Wait() 会永久阻塞——这是「非 background 执行卡死」的根因。
	// 设置 WaitDelay 后，进程退出或 ctx 取消时最多再等 5 秒，超时则强制关闭管道。
	cmd.WaitDelay = 5 * time.Second

	if cwd != "" {
		cmd.Dir = cwd
	}
	// 编码环境：只在系统未设置时补充，避免覆盖用户/系统已有 locale
	// （强制 LC_ALL=en_US.UTF-8 在未安装该 locale 的服务器上会打印 setlocale 警告）
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	if runtime.GOOS != "windows" {
		if os.Getenv("LANG") == "" {
			cmd.Env = append(cmd.Env, "LANG=C.UTF-8")
		}
		if os.Getenv("LC_ALL") == "" {
			cmd.Env = append(cmd.Env, "LC_ALL=C.UTF-8")
		}
	}

	stdout := newLimitedBuffer(256 * 1024)
	stderr := newLimitedBuffer(64 * 1024)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if startErr := cmd.Start(); startErr != nil {
		// 进程还没起来 context 就到期的情形（timeout 设置过小，如把秒当毫秒传），
		// 直接报 "context deadline exceeded" 会让调用方不知所以，这里转为超时文案。
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Sprintf("命令执行失败: %v\n(命令超时被终止：timeout=%dms，若这不是预期时长，请确认 timeout 单位为【毫秒】)", startErr, timeoutMs), nil
		}
		return fmt.Sprintf("命令启动失败: %v", startErr), nil
	}

	// 在独立 goroutine 中等待进程结束，主 goroutine 用 select 监听超时。
	// 不能直接 cmd.Run()：若命令启动了子进程（如嵌套 powershell、python、git），
	// 孙进程会继承 stdout/stderr 管道句柄，父进程退出后管道不关闭，
	// cmd.Wait() 会永久阻塞，导致工具调用卡死。
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var err error
	select {
	case err = <-done:
		// 正常结束：powershell 进程已退出。若命令启动了常驻孙进程（如 Start-Process），
		// 尽力清理残留进程树，避免多次执行后进程累积占用端口/文件。
		if cmd.Process != nil {
			proc.KillTree(cmd.Process.Pid)
		}
	case <-ctx.Done():
		// 超时：必须杀掉整棵进程树，否则孙进程仍持有管道，Wait 永不返回
		proc.KillTree(cmd.Process.Pid)
		select {
		case err = <-done:
		case <-time.After(5 * time.Second):
			// 极端兜底：进程树仍未回收，放弃等待，避免永久卡死
			err = fmt.Errorf("命令超时且进程树无法回收")
		}
	}

	outStr := stdout.String()
	errStr := stderr.String()

	if err != nil {
		// ErrWaitDelay：命令进程已退出，但其子进程（孙进程）仍持有 stdout/stderr 管道，
		// WaitDelay 到期后强制关闭管道。此时命令本身已执行完成、输出完整，
		// 不应视为失败（否则会误报「命令执行失败: exec: WaitDelay expired」）。
		if errors.Is(err, exec.ErrWaitDelay) {
			return formatOutput(outStr, errStr), nil
		}
		// PowerShell 把原生命令的 stderr 包装为 ErrorRecord，导致 exit code=1
		// 若有 stdout 输出且 exit code 为 1，视为成功
		if exitCode(err) == 1 && strings.TrimSpace(outStr) != "" {
			return formatOutput(outStr, errStr), nil
		}
		msg := fmt.Sprintf("命令执行失败: %v", err)
		if outStr != "" {
			msg += "\nstdout: " + outStr
		}
		if errStr != "" {
			msg += "\nstderr: " + errStr
		}
		if ctx.Err() == context.DeadlineExceeded {
			msg += fmt.Sprintf("\n(命令超时被终止：timeout=%dms，若这不是预期时长，请确认 timeout 单位为【毫秒】)", timeoutMs)
		}
		return msg, nil
	}

	return formatOutput(outStr, errStr), nil
}

// ansiEscapeRe 匹配 ANSI 转义序列（颜色码、光标控制等）
var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07]*\x07|\x1b[@-_]`)

func formatOutput(stdout, stderr string) string {
	stdout = sanitizeOutput(stdout)
	stderr = sanitizeOutput(stderr)
	var b strings.Builder
	if stdout != "" {
		b.WriteString("=== stdout ===\n")
		b.WriteString(stdout)
	}
	if stderr != "" {
		b.WriteString("\n=== stderr ===\n")
		b.WriteString(stderr)
	}
	if b.Len() == 0 {
		return "(命令执行成功，无输出)"
	}
	return b.String()
}

// sanitizeOutput 清洗命令输出中的无意义字符，避免 LLM 因乱码反复调用命令：
//  1. PowerShell CLIXML 序列化片段（#< CLIXML ... </Objs>）
//  2. ANSI 转义序列（颜色码 / 光标控制）
//  3. 回车符 \r（进度条刷新，会把多行覆盖成一行乱码）
//  4. UTF-8 BOM 与其他控制字符（保留 \n \t）
func sanitizeOutput(s string) string {
	if s == "" {
		return s
	}
	// 1. 去掉 CLIXML 片段（PowerShell 把错误流序列化为 XML 时产生）
	if idx := strings.Index(s, "#< CLIXML"); idx >= 0 {
		if end := strings.Index(s[idx:], "</Objs>"); end >= 0 {
			s = s[:idx] + s[idx+end+len("</Objs>"):]
		} else {
			s = s[:idx]
		}
	}
	// 2. 去掉 ANSI 转义序列
	s = ansiEscapeRe.ReplaceAllString(s, "")
	// 3. 去掉 \r（进度条回车），保留 \n
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "")
	// 4. 去掉 BOM 与控制字符（保留 \n \t）
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\ufeff':
			// BOM，丢弃
		case r < 0x20 || r == 0x7f:
			// 其他控制字符，丢弃
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func exitCode(err error) int {
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}

// writePS1 把 PowerShell 脚本写入临时 .ps1 文件（UTF-8 BOM，PowerShell 5.1 才能正确识别中文）
// 返回脚本路径与临时目录（调用方负责清理）
func writePS1(script string) (string, string, error) {
	dir, err := os.MkdirTemp("", "acm-ps-*")
	if err != nil {
		return "", "", err
	}
	p := filepath.Join(dir, "run.ps1")
	// UTF-8 BOM：Windows PowerShell 5.1 默认按 ANSI 读取无 BOM 文件，中文会乱码
	content := append([]byte{0xEF, 0xBB, 0xBF}, []byte(script)...)
	if err := os.WriteFile(p, content, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	return p, dir, nil
}

// PlatformDesc 当前平台描述
func PlatformDesc() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "darwin":
		return "macOS"
	default:
		return "Linux"
	}
}

// CommandDescription 返回 execute_command 的工具描述
func CommandDescription() string {
	if runtime.GOOS == "windows" {
		return "在 Windows 系统上执行一条 PowerShell 命令并返回输出结果。必须使用 PowerShell 语法：用 ; 连接多条命令（不要用 &&）、用 $env:VAR 引用环境变量、用 Get-ChildItem/Get-Content/Select-String 等 PowerShell cmdlet。禁止使用 bash 语法（如 ls, cat, grep, $VAR）。"
	}
	return fmt.Sprintf("在 %s 系统上执行一条 bash 命令并返回输出结果。必须使用 Unix shell 语法：用 && 或 ; 连接命令、$VAR 引用环境变量、用 ls/cat/grep/find 等 Unix 命令。", PlatformDesc())
}

// ExecuteCommandBackground 后台执行系统命令：立即返回，不等待命令结束。
//
// 进程以 detached 方式启动，与当前服务解耦（服务重启不会连带杀死它）；
// stdout/stderr 重定向到日志文件，便于后续查看输出。
// 不受 CommandTimeout 限制，适合启动服务、长时间运行的任务。
func ExecuteCommandBackground(command, cwd string) (string, error) {
	if command == "" {
		return "缺少必填参数: command（要执行的命令）", nil
	}
	if IsDangerous(command) {
		return fmt.Sprintf("安全限制：命令 \"%s\" 被拒绝执行", command), nil
	}

	logDir := filepath.Join(os.TempDir(), "acm-bg")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return fmt.Sprintf("后台启动失败: 创建日志目录出错: %v", err), nil
	}
	logFile := filepath.Join(logDir, fmt.Sprintf("bg-%d.log", time.Now().UnixNano()))
	logFd, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Sprintf("后台启动失败: 创建日志文件出错: %v", err), nil
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		script := "[Console]::OutputEncoding=[Text.Encoding]::UTF8\n" +
			"$ErrorActionPreference='Continue'\n" +
			command + "\n"
		psFile, _, ferr := writePS1(script)
		if ferr != nil {
			_ = logFd.Close()
			return fmt.Sprintf("后台启动失败: 创建临时脚本出错: %v", ferr), nil
		}
		cmd = exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", psFile)
	} else {
		cmd = exec.Command("bash", "-c", command)
	}

	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	if runtime.GOOS != "windows" {
		if os.Getenv("LANG") == "" {
			cmd.Env = append(cmd.Env, "LANG=C.UTF-8")
		}
		if os.Getenv("LC_ALL") == "" {
			cmd.Env = append(cmd.Env, "LC_ALL=C.UTF-8")
		}
	}

	cmd.Stdout = logFd
	cmd.Stderr = logFd
	proc.DetachBackground(cmd)

	if startErr := cmd.Start(); startErr != nil {
		_ = logFd.Close()
		return fmt.Sprintf("后台启动失败: %v", startErr), nil
	}
	_ = logFd.Close()

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}

	var b strings.Builder
	b.WriteString("命令已在后台启动。\n")
	fmt.Fprintf(&b, "PID: %d\n", pid)
	fmt.Fprintf(&b, "日志文件: %s\n\n", logFile)
	if runtime.GOOS == "windows" {
		fmt.Fprintf(&b, "查看日志: Get-Content '%s' -Tail 50 -Wait\n", logFile)
		fmt.Fprintf(&b, "停止进程: taskkill /F /T /PID %d", pid)
	} else {
		fmt.Fprintf(&b, "查看日志: tail -f '%s'\n", logFile)
		fmt.Fprintf(&b, "停止进程: kill -9 -%d", pid)
	}
	return b.String(), nil
}

// ======================== Input Struct ========================

type ExecuteCommandInput struct {
	Command    string `json:"command" jsonschema:"要执行的命令（Windows用PowerShell语法，Linux用bash语法）"`
	Background bool   `json:"background,omitempty" jsonschema:"可选，默认false。false为前台等待（默认60秒超时），true为后台运行（立即返回PID，不受超时限制）"`
	Cwd        string `json:"cwd,omitempty" jsonschema:"工作目录，可选"`
	Timeout    int    `json:"timeout,omitempty" jsonschema:"前台执行超时，单位【毫秒】，默认30000（即30秒）。注意：传120表示120毫秒，几乎必然超时；如想等120秒请传120000"`
}

// ======================== MCP 工具自注册 ========================

func init() {
	RegisterPathTool("shell", "execute_command", CommandDescription(), handleExecuteCommand)
}

// ======================== typed MCP handler ========================

// handleExecuteCommand 执行系统命令（typed input）
func handleExecuteCommand(in ExecuteCommandInput) (string, error) {
	if in.Command == "" {
		return "缺少必填参数: command（要执行的命令）", nil
	}
	if in.Background {
		return ExecuteCommandBackground(in.Command, in.Cwd)
	}
	return ExecuteCommand(in.Command, in.Cwd, in.Timeout)
}
// limitedBuffer 限制写入字节数：模型若误触发超大量输出的命令（例如递归列举整盘），
// 无上限的 bytes.Buffer 会瞬间吃掉数百 MB 内存，GC 压力过大表现为后端假死。
// 这里只保留前 limit 字节，超出部分计数丢弃。
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.limit {
		remain := b.limit - b.buf.Len()
		if len(p) <= remain {
			b.buf.Write(p)
		} else {
			b.buf.Write(p[:remain])
			b.truncated = true
		}
	} else {
		b.truncated = true
	}
	// 始终返回 len(p)，视为写入成功，避免命令因管道写失败被中断
	return len(p), nil
}

// String 返回累计输出；被截断时附带提示
func (b *limitedBuffer) String() string {
	s := b.buf.String()
	if b.truncated {
		s += fmt.Sprintf("\n…（输出过大，已截断至前 %d 字节）", b.limit)
	}
	return s
}