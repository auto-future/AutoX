package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== SSH 服务 ========================

// SSHExecResult SSH 执行结果
type SSHExecResult struct {
	Output   string `json:"output"`
	Error    string `json:"error"`
	ExitCode int    `json:"exitCode"`
}

const (
	// sshClientIdleTTL 是复用连接的空闲过期时间。过期后下次访问会惰性关闭并重建。
	sshClientIdleTTL = 30 * time.Minute
)

type sshClientCacheEntry struct {
	client   *ssh.Client
	lastUsed time.Time
}

var (
	sshClientMu    sync.Mutex
	sshClientCache = make(map[string]*sshClientCacheEntry)
)

// sanitizeCredential 清理凭据输入，避免前端复制粘贴时带入空白，或误传占位符。
// 注意：这里只在内存中清洗，不会覆盖数据库里保存的密码。
func sanitizeCredential(v string) string {
	return strings.TrimSpace(v)
}

// isPlaceholderCredential 判断是否是常见的“未修改/脱敏”占位值。
func isPlaceholderCredential(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "******", "********", "*****", "undefined", "null":
		return true
	default:
		return false
	}
}

// keyboardInteractiveAuth 为 OpenSSH/SSH2 的 keyboard-interactive 认证提供回调。
// 很多 OpenSSH 8.x 服务器启用了 PAM/KbdInteractiveAuthentication，
// 此时客户端只发 ssh.Password 会报 "attempted methods [none password]"。
func keyboardInteractiveAuth(password string) ssh.AuthMethod {
	return ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range questions {
			answers[i] = password
		}
		return answers, nil
	})
}

// buildSSHConfig 构建 SSH 客户端配置
func buildSSHConfig(host, username, authType, password, privateKey, passphrase string, timeout time.Duration) (*ssh.ClientConfig, error) {
	authMethods := []ssh.AuthMethod{}

	switch strings.ToLower(strings.TrimSpace(authType)) {
	case "key", "privatekey", "publickey":
		privateKey = sanitizeCredential(privateKey)
		passphrase = sanitizeCredential(passphrase)
		if privateKey == "" {
			return nil, fmt.Errorf("私钥为空")
		}
		var signer ssh.Signer
		var err error
		if passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(privateKey), []byte(passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(privateKey))
		}
		if err != nil {
			return nil, fmt.Errorf("解析私钥失败: %w", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))

		// 允许密码作为兜底：有些服务器记录写成了 key，但实际仍可用密码登录。
		if !isPlaceholderCredential(password) {
			authMethods = append(authMethods,
				ssh.Password(password),
				keyboardInteractiveAuth(password),
			)
		}
	default:
		password = sanitizeCredential(password)
		if isPlaceholderCredential(password) {
			return nil, fmt.Errorf("密码为空或为占位符，请在服务器管理中重新填写真实密码")
		}
		// 同时尝试 password 与 keyboard-interactive，兼容 OpenSSH 8.x + PAM 场景。
		authMethods = append(authMethods,
			ssh.Password(password),
			keyboardInteractiveAuth(password),
		)
	}

	// x/crypto 当前版本默认已包含 rsa-sha2-256/rsa-sha2-512 等 OpenSSH 8.8 所需算法。
	// 这里不做 HostKeyAlgorithms/KexAlgorithms 白名单覆盖，避免覆盖新版本默认值反而造成不兼容。
	return &ssh.ClientConfig{
		User:            strings.TrimSpace(username),
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // 与 ssh2 默认行为一致
		Timeout:         timeout,
	}, nil
}

// BuildSSHConfig 导出给其它模块复用，确保 MCP、API 测试、WebShell 使用同一套认证逻辑。
func BuildSSHConfig(host, username, authType, password, privateKey, passphrase string, timeout time.Duration) (*ssh.ClientConfig, error) {
	return buildSSHConfig(host, username, authType, password, privateKey, passphrase, timeout)
}

// credentialFingerprint 生成凭据摘要，用于缓存键。
// 缓存中只保存摘要，不保存明文密码/私钥。
func credentialFingerprint(password, privateKey, passphrase string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(password) + "\x00" +
		strings.TrimSpace(privateKey) + "\x00" + strings.TrimSpace(passphrase)))
	return hex.EncodeToString(sum[:])
}

// sshCacheKey 构造 SSH 连接缓存键。
// sessionID 参与缓存键：模型显式传 sessionId 时，同一会话复用同一条 TCP 连接；
// 未传 sessionId 时使用默认键，避免每次命令都重新握手。
func sshCacheKey(serverID int64, sessionID, addr, authType string, cfg *ssh.ClientConfig, password, privateKey, passphrase string) string {
	normSession := strings.TrimSpace(sessionID)
	if normSession == "" {
		normSession = "default"
	} else {
		normSession = "session:" + normSession
	}
	return fmt.Sprintf("%s|%d|%s|%s|%s|%s",
		normSession,
		serverID,
		addr,
		cfg.User,
		strings.ToLower(strings.TrimSpace(authType)),
		credentialFingerprint(password, privateKey, passphrase),
	)
}

// cleanupExpiredSSHClientsLocked 清理过期空闲连接。调用方必须持有 sshClientMu。
func cleanupExpiredSSHClientsLocked(now time.Time) {
	for key, entry := range sshClientCache {
		if entry == nil || entry.client == nil || now.Sub(entry.lastUsed) > sshClientIdleTTL {
			if entry != nil && entry.client != nil {
				_ = entry.client.Close()
			}
			delete(sshClientCache, key)
		}
	}
}

// getCachedSSHClient 获取或创建复用的 SSH 客户端。
// 创建过程放在锁内，避免多个工具调用同时为同一服务器重复建连。
func getCachedSSHClient(key string, dial func() (*ssh.Client, error)) (*ssh.Client, error) {
	now := time.Now()

	sshClientMu.Lock()
	defer sshClientMu.Unlock()

	cleanupExpiredSSHClientsLocked(now)

	if entry, ok := sshClientCache[key]; ok && entry != nil && entry.client != nil {
		entry.lastUsed = now
		return entry.client, nil
	}

	client, err := dial()
	if err != nil {
		return nil, err
	}
	sshClientCache[key] = &sshClientCacheEntry{client: client, lastUsed: now}
	return client, nil
}

// invalidateSSHClient 失效并关闭指定缓存连接。
// 命令执行发现连接已断时调用，下次执行会自动重建。
func invalidateSSHClient(key string) {
	sshClientMu.Lock()
	defer sshClientMu.Unlock()

	if entry, ok := sshClientCache[key]; ok {
		if entry != nil && entry.client != nil {
			_ = entry.client.Close()
		}
		delete(sshClientCache, key)
	}
}

// CloseSSHSession 关闭指定对话会话持有的 SSH 复用连接。
func CloseSSHSession(sessionID string) {
	normSession := strings.TrimSpace(sessionID)
	if normSession == "" {
		return
	}
	prefix := "session:" + normSession + "|"

	sshClientMu.Lock()
	defer sshClientMu.Unlock()

	for key, entry := range sshClientCache {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if entry != nil && entry.client != nil {
			_ = entry.client.Close()
		}
		delete(sshClientCache, key)
	}
}

// CloseAllSSHClients 关闭全部 SSH 复用连接。
func CloseAllSSHClients() {
	sshClientMu.Lock()
	defer sshClientMu.Unlock()

	for key, entry := range sshClientCache {
		if entry != nil && entry.client != nil {
			_ = entry.client.Close()
		}
		delete(sshClientCache, key)
	}
}

// executeSSHCommandOnClient 在一条复用 SSH 连接上执行单条命令。
// timeout 为命令执行超时；超时后会强制关闭会话并返回超时错误。
// 返回值 connectionProblem 表示错误是否可能来自连接失效，需要调用方重建连接后重试一次。
func executeSSHCommandOnClient(client *ssh.Client, command string, timeout time.Duration) (*SSHExecResult, bool) {
	session, err := client.NewSession()
	if err != nil {
		return &SSHExecResult{
			Output:   "",
			Error:    fmt.Sprintf("创建 SSH 会话失败: %v", err),
			ExitCode: -1,
		}, true
	}
	defer session.Close()

	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr

	type runOutcome struct {
		runErr error
	}
	done := make(chan runOutcome, 1)
	go func() {
		done <- runOutcome{runErr: session.Run(command)}
	}()

	var runErr error
	select {
	case o := <-done:
		runErr = o.runErr
	case <-time.After(timeout):
		// 超过最长等待时间：强制关闭会话中断远端命令，并返回超时结果。
		// 关闭 session 会让后台的 session.Run 返回，goroutine 随即退出，不泄漏。
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		return &SSHExecResult{
			Output:   stdout.String(),
			Error:    fmt.Sprintf("命令执行超时（超过 %s）", timeout),
			ExitCode: -1,
		}, false
	}

	exitCode := 0
	resultErr := stderr.String()

	if runErr != nil {
		if ee, ok := runErr.(*ssh.ExitError); ok {
			// 远端命令以非零码退出是正常业务结果，不应判定为连接问题。
			exitCode = ee.ExitStatus()
		} else {
			exitCode = -1
			if resultErr == "" {
				resultErr = runErr.Error()
			} else {
				resultErr += "\n" + runErr.Error()
			}
			return &SSHExecResult{
				Output:   stdout.String(),
				Error:    resultErr,
				ExitCode: exitCode,
			}, true
		}
	}

	return &SSHExecResult{
		Output:   stdout.String(),
		Error:    resultErr,
		ExitCode: exitCode,
	}, false
}

// sshDefaultTimeout 默认命令执行超时：2 分钟。
const sshDefaultTimeout = 120 * time.Second

// sshMaxTimeout 最大命令执行超时：3 分钟。
const sshMaxTimeout = 180 * time.Second

// resolveSSHTimeout 将外部传入的秒数换算为执行超时。
// 规则：<=0 使用默认值（120s）；>180 截断为上限（180s）；其余按秒换算。
func resolveSSHTimeout(seconds int) time.Duration {
	if seconds <= 0 {
		return sshDefaultTimeout
	}
	d := time.Duration(seconds) * time.Second
	if d > sshMaxTimeout {
		return sshMaxTimeout
	}
	return d
}

// ExecuteSSHCommand 执行 SSH 命令
func ExecuteSSHCommand(serverID int64, command, sessionID string, timeoutSeconds int) (*SSHExecResult, error) {
	timeout := resolveSSHTimeout(timeoutSeconds)
	server, err := dao.GetServer(serverID)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, fmt.Errorf("服务器 %d 不存在", serverID)
	}

	password, _ := server.Password.(string)
	privateKey, _ := server.PrivateKey.(string)
	passphrase, _ := server.Passphrase.(string)

	cfg, err := buildSSHConfig(server.Host, server.Username, server.AuthType,
		password, privateKey, passphrase, 30*time.Second)
	if err != nil {
		return nil, err
	}

	addr := fmt.Sprintf("%s:%d", server.Host, server.Port)
	key := sshCacheKey(serverID, sessionID, addr, server.AuthType, cfg, password, privateKey, passphrase)

	dial := func() (*ssh.Client, error) {
		client, dialErr := ssh.Dial("tcp", addr, cfg)
		if dialErr != nil {
			return nil, fmt.Errorf("SSH 连接失败: %w", dialErr)
		}
		fmt.Printf("[SSH] 已连接到 %s (%s)，连接已缓存复用\n", server.Name, server.Host)
		return client, nil
	}

	client, err := getCachedSSHClient(key, dial)
	if err != nil {
		return nil, err
	}

	result, connectionProblem := executeSSHCommandOnClient(client, command, timeout)
	if connectionProblem {
		// 连接可能已被远端关闭：失效旧连接，重建后最多重试一次。
		fmt.Printf("[SSH] 缓存连接执行失败，尝试重建连接: %s\n", key)
		invalidateSSHClient(key)
		client, err = getCachedSSHClient(key, dial)
		if err != nil {
			return nil, err
		}
		result, connectionProblem = executeSSHCommandOnClient(client, command, timeout)
		if connectionProblem {
			fmt.Printf("[SSH] 重建连接后执行仍失败: %s\n", key)
		}
	}

	// 保存执行历史
	_, _ = dao.CreateSSHExecution(serverID, sessionID, command, result.Output, result.Error, result.ExitCode)

	return result, nil
}

// TestSSHConnection 测试 SSH 连接
func TestSSHConnection(host string, port int, username, authType, password, privateKey, passphrase string) (bool, string) {
	cfg, err := buildSSHConfig(host, username, authType, password, privateKey, passphrase, 10*time.Second)
	if err != nil {
		return false, fmt.Sprintf("SSH 配置错误: %v", err)
	}
	addr := fmt.Sprintf("%s:%d", host, port)
	displayAuthType := strings.TrimSpace(authType)
	if displayAuthType == "" {
		displayAuthType = "password"
	}
	client, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		msg := fmt.Sprintf("SSH 连接失败 %s（用户=%s，认证=%s，已尝试 password/keyboard-interactive）: %v",
			addr, cfg.User, displayAuthType, err)
		fmt.Printf("[SSH] %s\n", msg)
		return false, msg
	}
	defer client.Close()
	fmt.Printf("[SSH] 测试连接成功: %s\n", addr)
	return true, "连接成功"
}