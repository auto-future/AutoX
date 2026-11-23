package api

import (
	"net/http"
	"strconv"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 进程运行日志 ========================

// handleProcessLogs 处理 /api/process-logs
//
//	GET 列出进程运行日志（分页 + 多条件筛选）
//
// 查询参数：
//
//	page        页码（默认 1）
//	pageSize    每页条数（默认 100，最大 1000）
//	processId   进程 ID（精确匹配，0 表示不限）
//	stream      输出流：stdout / stderr / system
//	keyword     关键词（行内容模糊匹配）
//	startTime   起始时间（ISO）
//	endTime     结束时间（ISO）
func handleProcessLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	page := queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	pageSize := queryInt(r, "pageSize", 100)
	if pageSize < 1 {
		pageSize = 100
	}
	if pageSize > 1000 {
		pageSize = 1000
	}

	var processID int64
	if v := queryStr(r, "processId"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			processID = n
		}
	}

	params := dao.ProcessLogQuery{
		ProcessID: processID,
		Stream:    queryStr(r, "stream"),
		Keyword:   queryStr(r, "keyword"),
		StartTime: queryStr(r, "startTime"),
		EndTime:   queryStr(r, "endTime"),
		Page:      page,
		PageSize:  pageSize,
	}

	rows, total, err := dao.ListProcessLogs(params)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{
		"total": total,
		"page":  page,
		"size":  pageSize,
		"items": rows,
	})
}

// handleProcessLogOptions 处理 /api/process-logs/options
//
//	GET 返回筛选下拉选项（有日志的进程列表）
func handleProcessLogOptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	opts, err := dao.ListProcessLogProcesses()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, opts)
}

// handleProcessLogClear 处理 /api/process-logs/clear
//
//	POST 清空日志（body: {"processId": 0} 0 表示全部）
func handleProcessLogClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		ProcessID int64 `json:"processId"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := dao.ClearProcessLogs(body.ProcessID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true})
}
