package api

import (
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// handleProcessesList 处理 GET /api/processes
func handleProcessesList(w http.ResponseWriter, r *http.Request) {
	list, err := dao.ListProjectProcesses(queryStr(r, "keyword"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, list)
}

// handleProcessesCreate 处理 POST /api/processes
func handleProcessesCreate(w http.ResponseWriter, r *http.Request) {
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
}

// handleProcessUpdate 处理 PUT /api/processes/{id}
func handleProcessUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "进程 ID 无效")
		return
	}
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
}

// handleProcessDelete 处理 DELETE /api/processes/{id}
func handleProcessDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "进程 ID 无效")
		return
	}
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
}

// handleProcessStart 处理 POST /api/processes/{id}/start
func handleProcessStart(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "进程 ID 无效")
		return
	}
	p, err := service.StartProjectProcess(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, p)
}

// handleProcessStop 处理 POST /api/processes/{id}/stop
func handleProcessStop(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "进程 ID 无效")
		return
	}
	p, err := service.StopProjectProcess(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, p)
}

// handleProcessLogs 处理 GET /api/processes/{id}/logs
func handleProcessLogsByID(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "进程 ID 无效")
		return
	}
	writeOK(w, map[string]any{"logs": service.GetProjectProcessLogs(id)})
}
