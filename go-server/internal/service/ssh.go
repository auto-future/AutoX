package service

import (
	"bytes"
	"fmt"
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

// buildSSHConfig 构建 SSH 客户端配置
func buildSSHConfig(host, username, authType, password, privateKey, passphrase string, timeout time.Duration) (*ssh.ClientConfig, error) {
	var authMethods []ssh.AuthMethod

	switch authType {
	case "key":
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
	default:
		authMethods = append(authMethods, ssh.Password(password))
	}

	return &ssh.ClientConfig{
		User:            username,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // 与 ssh2 默认行为一致
		Timeout:         timeout,
	}, nil
}

// ExecuteSSHCommand 执行 SSH 命令
func ExecuteSSHCommand(serverID int64, command, sessionID string) (*SSHExecResult, error) {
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
	client, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, fmt.Errorf("SSH 连接失败: %w", err)
	}
	defer client.Close()

	fmt.Printf("[SSH] 已连接到 %s (%s)\n", server.Name, server.Host)

	session, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	defer session.Close()

	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr

	runErr := session.Run(command)
	exitCode := 0
	if runErr != nil {
		if ee, ok := runErr.(*ssh.ExitError); ok {
			exitCode = ee.ExitStatus()
		} else {
			exitCode = -1
		}
	}

	result := &SSHExecResult{
		Output:   stdout.String(),
		Error:    stderr.String(),
		ExitCode: exitCode,
	}

	// 保存执行历史
	_, _ = dao.CreateSSHExecution(serverID, sessionID, command, result.Output, result.Error, exitCode)

	return result, nil
}

// TestSSHConnection 测试 SSH 连接
func TestSSHConnection(host string, port int, username, authType, password, privateKey, passphrase string) (bool, string) {
	cfg, err := buildSSHConfig(host, username, authType, password, privateKey, passphrase, 10*time.Second)
	if err != nil {
		return false, err.Error()
	}
	addr := fmt.Sprintf("%s:%d", host, port)
	client, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		fmt.Printf("[SSH] 测试连接失败: %v\n", err)
		return false, err.Error()
	}
	defer client.Close()
	fmt.Printf("[SSH] 测试连接成功: %s\n", host)
	return true, "连接成功"
}
