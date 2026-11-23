package api

import (
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// handleProcesses 处理 /api/processes
//
//	GET  ?keyword=  列出项目进程
//	POST            新增项目进程
func handleProcesses(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := dao.ListProjectProcesses(queryStr(r, "keyword"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, list)

	case http.MethodPost:
		var body struct {
			Name        string `json:"name"`
			Command     string `json:"command"`
			WorkDir     string `json:"workDir"`
			Description string `json:"description"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		name := strings.TrimSpace(body.Name)
		command := strings.TrimSpace(body.Command)
		if name == "" {
			writeError(w, http.StatusBadRequest, "项目名称不能为空")
			return
		}
		if command == "" {
			writeError(w, http.StatusBadRequest, "启动命令不能为空")
			return
		}
		workDir := strings.TrimSpace(body.WorkDir)
		if workDir != "" {
			info, err := os.Stat(workDir)
			if err != nil || !info.IsDir() {
				writeError(w, http.StatusBadRequest, "工作目录不存在或不是目录: "+workDir)
				return
			}
		}
		p, err := dao.CreateProjectProcess(name, command, workDir, body.Description)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeOK(w, p)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleProcessByID 处理 /api/processes/{id}
//
//	PUT    更新配置
//	DELETE 删除配置
//	POST   {id}/start、{id}/stop
//	GET    {id}/logs
func handleProcessByID(w http.ResponseWriter, r *http.Request) {
	tail := pathTail(r, "/api/processes/")
	if tail == "" {
		writeError(w, http.StatusBadRequest, "缺少进程 ID")
		return
	}

	// 子路径：{id}/start、{id}/stop、{id}/logs
	parts := strings.SplitN(tail, "/", 2)
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "进程 ID 无效")
		return
	}

	if len(parts) == 2 {
		switch parts[1] {
		case "start":
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			p, err := service.StartProjectProcess(id)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeOK(w, p)
			return

		case "stop":
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			p, err := service.StopProjectProcess(id)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeOK(w, p)
			return

		case "logs":
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			writeOK(w, map[string]any{"logs": service.GetProjectProcessLogs(id)})
			return

		default:
			writeError(w, http.StatusNotFound, "not found")
			return
		}
	}

	switch r.Method {
	case http.MethodPut:
		var body struct {
			Name        *string `json:"name"`
			Command     *string `json:"command"`
			WorkDir     *string `json:"workDir"`
			Description *string `json:"description"`
		}
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.WorkDir != nil {
			wd := strings.TrimSpace(*body.WorkDir)
			if wd != "" {
				info, err := os.Stat(wd)
				if err != nil || !info.IsDir() {
					writeError(w, http.StatusBadRequest, "工作目录不存在或不是目录: "+wd)
					return
				}
			}
			body.WorkDir = &wd
		}
		p, err := dao.UpdateProjectProcess(id, body.Name, body.Command, body.WorkDir, body.Description)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if p == nil {
			writeError(w, http.StatusNotFound, "项目进程不存在")
			return
		}
		writeOK(w, p)

	case http.MethodDelete:
		// 运行中先停止，避免留下孤儿进程
		if service.IsProjectProcessRunning(id) {
			if _, err := service.StopProjectProcess(id); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		if err := dao.DeleteProjectProcess(id); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeOK(w, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
