package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== 变更日志 ========================

func handleChangeLogs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		logs, err := dao.ListChangeLogs(dao.ChangeLogQuery{
			FileType:   queryStr(r, "fileType"),
			ChangeType: queryStr(r, "changeType"),
			SessionID:  queryStr(r, "sessionId"),
			StartTime:  queryStr(r, "startTime"),
			EndTime:    queryStr(r, "endTime"),
			Limit:      queryInt(r, "limit", 50),
			Offset:     queryInt(r, "offset", 0),
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, logs)

	case http.MethodDelete:
		if err := dao.ClearAllChangeLogs(); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, map[string]any{"success": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func handleChangeLogSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(queryStr(r, "q"))
	if query == "" {
		writeOK(w, []any{})
		return
	}
	keywords := []string{}
	for _, w2 := range strings.Fields(strings.ToLower(query)) {
		if len([]rune(w2)) >= 2 {
			keywords = append(keywords, w2)
		}
	}
	logs, err := dao.SearchChangeLogs(keywords, queryInt(r, "limit", 10))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, logs)
}

func handleChangeLogStats(w http.ResponseWriter, r *http.Request) {
	stats, err := dao.CountChangeLogs(queryStr(r, "startTime"), queryStr(r, "endTime"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	result := map[string]int{}
	for _, s := range stats {
		result[s.ChangeType] = s.Count
	}
	writeOK(w, result)
}

func handleChangeLogBySession(w http.ResponseWriter, r *http.Request) {
	sessionID := pathTail(r, "/api/change-logs/session/")
	logs, err := dao.ListChangeLogs(dao.ChangeLogQuery{
		SessionID: sessionID, Limit: queryInt(r, "limit", 50),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, logs)
}

func handleChangeLogByID(w http.ResponseWriter, r *http.Request) {
	idStr := pathTail(r, "/api/change-logs/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的 ID")
		return
	}

	switch r.Method {
	case http.MethodGet:
		detail, err := dao.GetChangeLogDetail(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if detail == nil {
			writeError(w, http.StatusNotFound, "变更记录不存在")
			return
		}
		writeOK(w, detail)

	case http.MethodDelete:
		if err := dao.DeleteChangeLog(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, map[string]any{"success": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// ======================== 服务器管理 ========================

func handleServers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		servers, err := dao.ListServers()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, servers)

	case http.MethodPost:
		var body struct {
			Name        string `json:"name"`
			Host        string `json:"host"`
			Port        int    `json:"port"`
			Username    string `json:"username"`
			AuthType    string `json:"authType"`
			Password    string `json:"password"`
			PrivateKey  string `json:"privateKey"`
			Passphrase  string `json:"passphrase"`
			Description string `json:"description"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Name == "" || body.Host == "" || body.Username == "" {
			writeError(w, http.StatusBadRequest, "缺少必要参数")
			return
		}
		id, err := dao.CreateServer(dao.ServerParams{
			Name: body.Name, Host: body.Host, Port: body.Port, Username: body.Username,
			AuthType: body.AuthType, Password: body.Password, PrivateKey: body.PrivateKey,
			Passphrase: body.Passphrase, Description: body.Description,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, map[string]any{"id": id, "name": body.Name, "host": body.Host})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func handleServerByID(w http.ResponseWriter, r *http.Request) {
	rest := pathTail(r, "/api/server/")
	parts := strings.SplitN(rest, "/", 2)
	idStr := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	// /api/server/session/{sessionId}/executions
	if idStr == "session" && action != "" {
		sessionID := strings.TrimSuffix(action, "/executions")
		executions, err := dao.GetSessionSSHExecutions(sessionID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, executions)
		return
	}

	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的服务器 ID")
		return
	}

	switch {
	case action == "" && r.Method == http.MethodGet:
		server, err := dao.GetServer(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if server == nil {
			writeError(w, http.StatusNotFound, "服务器不存在")
			return
		}
		// 不返回密码和私钥
		writeOK(w, map[string]any{
			"id": server.ID, "name": server.Name, "host": server.Host, "port": server.Port,
			"username": server.Username, "authType": server.AuthType,
			"description": server.Description,
			"createdAt":   server.CreatedAt, "updatedAt": server.UpdatedAt,
		})

	case action == "" && r.Method == http.MethodPut:
		var body struct {
			Name        string `json:"name"`
			Host        string `json:"host"`
			Port        int    `json:"port"`
			Username    string `json:"username"`
			AuthType    string `json:"authType"`
			Password    string `json:"password"`
			PrivateKey  string `json:"privateKey"`
			Passphrase  string `json:"passphrase"`
			Description string `json:"description"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		existing, _ := dao.GetServer(id)
		if existing == nil {
			writeError(w, http.StatusNotFound, "服务器不存在")
			return
		}
		if err := dao.UpdateServer(id, dao.ServerParams{
			Name: body.Name, Host: body.Host, Port: body.Port, Username: body.Username,
			AuthType: body.AuthType, Password: body.Password, PrivateKey: body.PrivateKey,
			Passphrase: body.Passphrase, Description: body.Description,
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, map[string]any{"ok": true})

	case action == "" && r.Method == http.MethodDelete:
		existing, _ := dao.GetServer(id)
		if existing == nil {
			writeError(w, http.StatusNotFound, "服务器不存在")
			return
		}
		if err := dao.DeleteServer(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, map[string]any{"ok": true})

	case action == "test" && r.Method == http.MethodPost:
		server, _ := dao.GetServer(id)
		if server == nil {
			writeError(w, http.StatusNotFound, "服务器不存在")
			return
		}
		password, _ := server.Password.(string)
		privateKey, _ := server.PrivateKey.(string)
		passphrase, _ := server.Passphrase.(string)
		ok, msg := service.TestSSHConnection(server.Host, server.Port, server.Username,
			server.AuthType, password, privateKey, passphrase)
		writeOK(w, map[string]any{"success": ok, "message": msg})

	case action == "execute" && r.Method == http.MethodPost:
		var body struct {
			Command   string `json:"command"`
			SessionID string `json:"sessionId"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Command == "" {
			writeError(w, http.StatusBadRequest, "缺少 command 参数")
			return
		}
		server, _ := dao.GetServer(id)
		if server == nil {
			writeError(w, http.StatusNotFound, "服务器不存在")
			return
		}
		result, err := service.ExecuteSSHCommand(id, body.Command, body.SessionID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": err.Error(), "output": "", "exitCode": -1,
			})
			return
		}
		writeOK(w, map[string]any{
			"server": server.Name, "command": body.Command,
			"output": result.Output, "error": result.Error, "exitCode": result.ExitCode,
		})

	case action == "terminal" && r.Method == http.MethodGet:
		// WebSocket SSH 交互式终端（由 ssh_terminal.go 处理）
		handleServerTerminal(w, r, id)

	case action == "executions" && r.Method == http.MethodGet:
		executions, err := dao.GetServerExecutions(id, queryInt(r, "limit", 50))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, executions)

	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

// ======================== 工具统计 ========================

func handleToolStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	deleted, err := dao.ClearToolCallStats()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"message": "已清空工具调用统计", "deleted": deleted})
}

func handleToolStatsSummary(w http.ResponseWriter, r *http.Request) {
	stats, err := dao.GetToolStatsSummary(queryStr(r, "startTime"), queryStr(r, "endTime"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	totalCalls, totalSuccess, totalFail := 0, 0, 0
	for _, s := range stats {
		totalCalls += s.TotalCalls
		totalSuccess += s.SuccessCount
		totalFail += s.FailCount
	}
	overall := 0.0
	if totalCalls > 0 {
		overall = float64(int(float64(totalSuccess)/float64(totalCalls)*10000+0.5)) / 100
	}

	tools := make([]map[string]any, 0, len(stats))
	for _, s := range stats {
		tools = append(tools, map[string]any{
			"toolName": s.ToolName, "totalCalls": s.TotalCalls,
			"successCount": s.SuccessCount, "failCount": s.FailCount,
			"successRate":   float64(int(s.SuccessRate*10000+0.5)) / 100,
			"avgDurationMs": s.AvgDuration, "lastCalledAt": s.LastCalledAt,
		})
	}

	writeOK(w, map[string]any{
		"totalCalls": totalCalls, "totalSuccess": totalSuccess, "totalFail": totalFail,
		"overallSuccessRate": overall, "toolCount": len(stats), "tools": tools,
	})
}

func handleToolStatsCalls(w http.ResponseWriter, r *http.Request) {
	var success *bool
	switch queryStr(r, "success") {
	case "true":
		v := true
		success = &v
	case "false":
		v := false
		success = &v
	}
	limit := queryInt(r, "limit", 100)
	if limit > 500 {
		limit = 500
	}
	calls, err := dao.GetRecentToolCalls(queryStr(r, "toolName"), success, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"count": len(calls), "calls": calls})
}

func handleToolStatsFailures(w http.ResponseWriter, r *http.Request) {
	toolName := pathTail(r, "/api/tool-stats/failures/")
	limit := queryInt(r, "limit", 20)
	if limit > 100 {
		limit = 100
	}
	failures, err := dao.GetToolFailures(toolName, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"toolName": toolName, "count": len(failures), "failures": failures})
}

func handleToolStatsSession(w http.ResponseWriter, r *http.Request) {
	sessionID := pathTail(r, "/api/tool-stats/session/")
	var messageID *int64
	if v := queryStr(r, "messageId"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			messageID = &n
		}
	}
	stats, err := dao.GetToolStatsBySession(sessionID, messageID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, stats)
}
