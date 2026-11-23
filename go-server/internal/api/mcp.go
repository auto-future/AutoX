package api

import (
	"net/http"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
	"github.com/google/uuid"
)

// ======================== /api/mcp/servers ========================

func handleMcpServers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		servers, err := dao.ListMcpServers()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "读取 MCP Server 列表失败: "+err.Error())
			return
		}
		writeOK(w, servers)

	case http.MethodPost:
		var body struct {
			Name        string            `json:"name"`
			Transport   string            `json:"transport"`
			URL         string            `json:"url"`
			Headers     map[string]string `json:"headers"`
			Enabled     *bool             `json:"enabled"`
			Description *string           `json:"description"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "无效的请求体: "+err.Error())
			return
		}
		if body.Name == "" || body.URL == "" {
			writeError(w, http.StatusBadRequest, "名称和地址为必填")
			return
		}
		id := uuid.NewString()
		server, err := dao.CreateMcpServer(id, dao.McpServerParams{
			Name: body.Name, Transport: body.Transport, URL: body.URL,
			Headers: body.Headers, Enabled: body.Enabled, Description: body.Description,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// 即时建立连接
		if server.Enabled {
			_ = service.McpGetPool().ConnectOne(*server)
		}
		writeOK(w, map[string]any{"ok": true, "server": server})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// ======================== /api/mcp/servers/{id} ========================

func handleMcpServerByID(w http.ResponseWriter, r *http.Request) {
	id := pathTail(r, "/api/mcp/servers/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "缺少 server ID")
		return
	}

	// 特殊子路径：/api/mcp/servers/{id}/test
	if len(id) > 5 && id[len(id)-5:] == "/test" {
		handleMcpServerTest(w, r, id[:len(id)-5])
		return
	}

	switch r.Method {
	case http.MethodPut:
		var body struct {
			Name        string            `json:"name"`
			Transport   string            `json:"transport"`
			URL         string            `json:"url"`
			Headers     map[string]string `json:"headers"`
			Enabled     *bool             `json:"enabled"`
			Description *string           `json:"description"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "无效的请求体: "+err.Error())
			return
		}
		server, err := dao.UpdateMcpServer(id, dao.McpServerParams{
			Name: body.Name, Transport: body.Transport, URL: body.URL,
			Headers: body.Headers, Enabled: body.Enabled, Description: body.Description,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// 重连
		if server != nil {
			_ = service.McpGetPool().ConnectOne(*server)
		}
		writeOK(w, map[string]any{"ok": true, "server": server})

	case http.MethodDelete:
		service.McpGetPool().Disconnect(id)
		if err := dao.DeleteMcpServer(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// ======================== /api/mcp/servers/test ========================

// handleMcpTestNew 测试未保存的 MCP Server 连接
func handleMcpTestNew(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Transport string            `json:"transport"`
		URL       string            `json:"url"`
		Headers   map[string]string `json:"headers"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求体: "+err.Error())
		return
	}
	tools, err := service.TestConnection(body.Transport, body.URL, body.Headers)
	if err != nil {
		writeOK(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeOK(w, map[string]any{"ok": true, "tools": tools})
}

// handleMcpServerTest 测试已保存的 MCP Server 连接
func handleMcpServerTest(w http.ResponseWriter, r *http.Request, id string) {
	server, err := dao.GetMcpServer(id)
	if err != nil || server == nil {
		writeError(w, http.StatusNotFound, "MCP Server 不存在")
		return
	}
	tools, err := service.TestConnection(server.Transport, server.URL, server.Headers)
	if err != nil {
		writeOK(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeOK(w, map[string]any{"ok": true, "tools": tools})
}

// ======================== /api/mcp/servers/reload ========================

func handleMcpReload(w http.ResponseWriter, r *http.Request) {
	if err := service.McpGetPool().Reload(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

// ======================== /api/mcp/tools ========================

func handleMcpTools(w http.ResponseWriter, r *http.Request) {
	mcpTools := service.McpGetPool().ListAllTools()
	out := make([]map[string]any, 0, len(mcpTools))
	for _, t := range mcpTools {
		source := "mcp"
		if strings.HasPrefix(t.ServerID, "builtin-") {
			source = "builtin"
		}
		out = append(out, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"source":      source,
			"serverName":  t.ServerName,
		})
	}
	writeOK(w, out)
}
