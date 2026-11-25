package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== SSH 交互式终端（WebSocket） ========================

var terminalUpgrader = websocket.Upgrader{
	CheckOrigin:     func(r *http.Request) bool { return true },
	ReadBufferSize:  1024,
	WriteBufferSize: 65536,
}

// terminalMsg 前端 → 后端的 WebSocket 消息
type terminalMsg struct {
	Type string `json:"type"` // "input" | "resize"
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// handleServerTerminal 处理 WebSocket SSH 交互式终端
func handleServerTerminal(w http.ResponseWriter, r *http.Request, serverID int64) {
	server, err := dao.GetServer(serverID)
	if err != nil || server == nil {
		http.Error(w, "server not found", http.StatusNotFound)
		return
	}

	password, _ := server.Password.(string)
	privateKey, _ := server.PrivateKey.(string)
	passphrase, _ := server.Passphrase.(string)

	// 构建 SSH 配置
	var authMethods []ssh.AuthMethod
	switch server.AuthType {
	case "key":
		var signer ssh.Signer
		if passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(privateKey), []byte(passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(privateKey))
		}
		if err != nil {
			http.Error(w, "parse key failed: "+err.Error(), http.StatusBadRequest)
			return
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	default:
		authMethods = append(authMethods, ssh.Password(password))
	}

	sshCfg := &ssh.ClientConfig{
		User:            server.Username,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         30 * time.Second,
	}

	addr := fmt.Sprintf("%s:%d", server.Host, server.Port)
	sshClient, err := ssh.Dial("tcp", addr, sshCfg)
	if err != nil {
		http.Error(w, "SSH connect failed: "+err.Error(), http.StatusBadGateway)
		return
	}

	// WebSocket 升级
	ws, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		sshClient.Close()
		log.Printf("[Terminal] WebSocket 升级失败: %v", err)
		return
	}

	session, err := sshClient.NewSession()
	if err != nil {
		ws.WriteJSON(map[string]any{"type": "error", "data": "创建 SSH 会话失败: " + err.Error()})
		ws.Close()
		sshClient.Close()
		return
	}

	stdin, _ := session.StdinPipe()
	stdout, _ := session.StdoutPipe()
	stderr, _ := session.StderrPipe()

	// 请求 PTY（初始 80×24）
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		ws.WriteJSON(map[string]any{"type": "error", "data": "请求 PTY 失败: " + err.Error()})
		session.Close()
		ws.Close()
		sshClient.Close()
		return
	}

	if err := session.Shell(); err != nil {
		ws.WriteJSON(map[string]any{"type": "error", "data": "启动 Shell 失败: " + err.Error()})
		session.Close()
		ws.Close()
		sshClient.Close()
		return
	}

	log.Printf("[Terminal] ✓ SSH 终端已连接: %s (%s)", server.Name, server.Host)

	var closeOnce sync.Once
	cleanup := func() {
		closeOnce.Do(func() {
			session.Close()
			sshClient.Close()
			ws.Close()
			log.Printf("[Terminal] ✗ SSH 终端已断开: %s", server.Name)
		})
	}
	defer cleanup()

	// WebSocket 写入锁（gorilla/websocket 不支持并发写）
	var writeMu sync.Mutex
	sendJSON := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return ws.WriteJSON(v)
	}

	// stdout → WebSocket
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				if e := sendJSON(map[string]any{"type": "output", "data": string(buf[:n])}); e != nil {
					cleanup()
					return
				}
			}
			if err != nil {
				cleanup()
				return
			}
		}
	}()

	// stderr → WebSocket
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := stderr.Read(buf)
			if n > 0 {
				if e := sendJSON(map[string]any{"type": "output", "data": string(buf[:n])}); e != nil {
					cleanup()
					return
				}
			}
			if err != nil {
				cleanup()
				return
			}
		}
	}()

	// SSH 会话结束 → 通知前端
	go func() {
		session.Wait()
		sendJSON(map[string]any{"type": "error", "data": "SSH 会话已结束"})
		cleanup()
	}()

	// WebSocket → SSH stdin（主 goroutine 读取）
	for {
		_, message, err := ws.ReadMessage()
		if err != nil {
			cleanup()
			return
		}

		var msg terminalMsg
		if json.Unmarshal(message, &msg) != nil {
			continue
		}

		switch msg.Type {
		case "input":
			if msg.Data != "" {
				if _, err := stdin.Write([]byte(msg.Data)); err != nil {
					cleanup()
					return
				}
			}
		case "resize":
			if msg.Rows > 0 && msg.Cols > 0 {
				_ = session.WindowChange(msg.Rows, msg.Cols)
			}
		}
	}
}
