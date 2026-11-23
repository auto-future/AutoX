package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 自主智能体运行日志 ========================

// handleExecutionLogs 处理 /api/execution-logs
//
//	GET 列出运行日志（分页 + 多条件筛选）
//
// 查询参数：
//
//	page        页码（默认 1）
//	pageSize    每页条数（默认 50，最大 500）
//	sessionId   会话 ID（精确匹配）
//	messageId   消息 ID（精确匹配）
//	eventType   事件类型（精确匹配）
//	toolName    工具名（模糊匹配）
//	keyword     关键词（在 content/tool_name/tool_args/result/error 中模糊匹配）
//	status      状态（精确匹配）
//	onlyError   只看有错误的日志（true/false）
//	startTime   起始时间（ISO 字符串，按 created_at 过滤）
//	endTime     结束时间（ISO 字符串）
//	order       排序：desc（默认，最新在前）/ asc
func handleExecutionLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	page := queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	pageSize := queryInt(r, "pageSize", 50)
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 500 {
		pageSize = 500
	}

	params := dao.ExecutionLogQuery{
		SessionID: queryStr(r, "sessionId"),
		EventType: queryStr(r, "eventType"),
		ToolName:  queryStr(r, "toolName"),
		Keyword:   queryStr(r, "keyword"),
		Status:    queryStr(r, "status"),
		OnlyError: queryStr(r, "onlyError") == "true",
		StartTime: queryStr(r, "startTime"),
		EndTime:   queryStr(r, "endTime"),
		Order:     queryStr(r, "order"),
		Page:      page,
		PageSize:  pageSize,
	}
	if mid := queryStr(r, "messageId"); mid != "" {
		if v, err := strconv.ParseInt(mid, 10, 64); err == nil {
			params.MessageID = v
		}
	}

	list, total, err := dao.ListExecutionLogs(params)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{
		"list":     list,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

// handleExecutionLogsStats 处理 /api/execution-logs/stats
//
//	GET 运行日志统计（事件类型分布、工具调用排行、错误数等）
func handleExecutionLogsStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	params := dao.ExecutionLogQuery{
		SessionID: queryStr(r, "sessionId"),
		EventType: queryStr(r, "eventType"),
		ToolName:  queryStr(r, "toolName"),
		Keyword:   queryStr(r, "keyword"),
		Status:    queryStr(r, "status"),
		OnlyError: queryStr(r, "onlyError") == "true",
		StartTime: queryStr(r, "startTime"),
		EndTime:   queryStr(r, "endTime"),
	}

	stats, err := dao.GetExecutionLogStats(params)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, stats)
}

// handleExecutionLogsOptions 处理 /api/execution-logs/options
//
//	GET 返回筛选下拉选项（事件类型、工具名、会话列表）
func handleExecutionLogsOptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	opts, err := dao.GetExecutionLogOptions()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, opts)
}

// handleExecutionLogByID 处理 /api/execution-logs/{id}
//
//	GET 单条日志详情（含完整 tool_args / result）
func handleExecutionLogByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	tail := pathTail(r, "/api/execution-logs/")
	if tail == "" {
		writeError(w, http.StatusBadRequest, "缺少日志 ID")
		return
	}
	// 排除子路径（stats / options 已在路由中单独注册，这里只处理纯数字 ID）
	if strings.Contains(tail, "/") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	id, err := strconv.ParseInt(tail, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "日志 ID 无效")
		return
	}

	log, err := dao.GetExecutionLogByID(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if log == nil {
		writeError(w, http.StatusNotFound, "日志不存在")
		return
	}
	writeOK(w, log)
}
