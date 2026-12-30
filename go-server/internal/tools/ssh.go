package tools

import (
	"fmt"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== Input Structs ========================

type SSHExecuteInput struct {
	ServerId       int    `json:"serverId,omitempty" jsonschema:"服务器ID"`
	ServerName     string `json:"serverName,omitempty" jsonschema:"服务器名称（与serverId二选一）"`
	Command        string `json:"command" jsonschema:"要执行的远程命令"`
	SessionId      string `json:"sessionId,omitempty" jsonschema:"SSH 会话ID（复用连接）"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty" jsonschema:"命令执行超时时间，单位【秒】，默认120（即2分钟），最大180（即3分钟），超过上限按3分钟处理。注意：预估执行时间比较长的命令，请改用后台/异步方式执行（如 nohup ... & 或通过 shell 工具的 background 模式），避免阻塞等待"`
}

type SSHTestInput struct {
	ServerId int `json:"serverId" jsonschema:"服务器ID"`
}

// ======================== MCP 工具自注册 ========================

func init() {
	RegisterMcpTool("ssh", "ssh_list", "列出所有已配置的服务器",
		func(struct{}) (string, error) { return handleSSHList() })
	RegisterMcpTool("ssh", "ssh_execute", "在远程服务器上执行命令", handleSSHExecute)
	RegisterMcpTool("ssh", "ssh_test", "测试 SSH 连接是否正常", handleSSHTest)
}

// ======================== SSH typed MCP handlers ========================

func handleSSHList() (string, error) {
	servers, err := dao.ListServers()
	if err != nil {
		return "读取服务器列表失败: " + err.Error(), nil
	}
	if len(servers) == 0 {
		return "暂无配置的服务器。请先在「服务器管理」中添加。", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "共 %d 台服务器：\n", len(servers))
	for _, s := range servers {
		fmt.Fprintf(&b, "- [ID %d] %s — %s:%d (用户: %s, 认证: %s)\n",
			s.ID, s.Name, s.Host, s.Port, s.Username, s.AuthType)
		if desc, ok := s.Description.(string); ok && desc != "" {
			fmt.Fprintf(&b, "  描述: %s\n", desc)
		}
	}
	return b.String(), nil
}

func handleSSHExecute(in SSHExecuteInput) (string, error) {
	serverID := in.ServerId
	if in.Command == "" {
		return "缺少必填参数: command（要执行的命令）", nil
	}
	// 支持通过 serverName 查找
	if serverID == 0 {
		if in.ServerName == "" {
			return "缺少必填参数: serverId 或 serverName", nil
		}
		servers, err := dao.ListServers()
		if err != nil {
			return "读取服务器列表失败: " + err.Error(), nil
		}
		for _, s := range servers {
			if s.Name == in.ServerName {
				serverID = int(s.ID)
				break
			}
		}
		if serverID == 0 {
			return fmt.Sprintf("未找到名为 \"%s\" 的服务器", in.ServerName), nil
		}
	}
	result, err := service.ExecuteSSHCommand(int64(serverID), in.Command, in.SessionId, in.TimeoutSeconds)
	if err != nil {
		return fmt.Sprintf("SSH 执行失败: %v", err), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "退出码: %d\n", result.ExitCode)
	if result.Output != "" {
		fmt.Fprintf(&b, "=== stdout ===\n%s\n", result.Output)
	}
	if result.Error != "" {
		fmt.Fprintf(&b, "=== stderr ===\n%s\n", result.Error)
	}
	if result.Output == "" && result.Error == "" {
		b.WriteString("(命令执行成功，无输出)\n")
	}
	return b.String(), nil
}

func handleSSHTest(in SSHTestInput) (string, error) {
	if in.ServerId == 0 {
		return "缺少必填参数: serverId", nil
	}
	server, err := dao.GetServer(int64(in.ServerId))
	if err != nil || server == nil {
		return fmt.Sprintf("服务器不存在: %d", in.ServerId), nil
	}
	password, _ := server.Password.(string)
	privateKey, _ := server.PrivateKey.(string)
	passphrase, _ := server.Passphrase.(string)
	ok, msg := service.TestSSHConnection(server.Host, server.Port, server.Username,
		server.AuthType, password, privateKey, passphrase)
	if ok {
		return fmt.Sprintf("✓ 连接成功: %s (%s:%d)", server.Name, server.Host, server.Port), nil
	}
	return fmt.Sprintf("✗ 连接失败: %s — %s", server.Name, msg), nil
}