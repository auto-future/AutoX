package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// maskPassword 列表返回时对密码脱敏
func maskPassword(c *dao.DbConnection) {
	if c.Password != "" {
		c.Password = "******"
	}
}

// validateDbConnection 校验连接配置
func validateDbConnection(c *dao.DbConnection) error {
	c.Name = strings.TrimSpace(c.Name)
	c.Type = strings.ToLower(strings.TrimSpace(c.Type))
	c.Host = strings.TrimSpace(c.Host)
	c.Database = strings.TrimSpace(c.Database)
	c.Schema = strings.TrimSpace(c.Schema)

	if c.Name == "" {
		return errString("连接名称不能为空")
	}
	switch c.Type {
	case "mysql", "postgres", "postgresql", "dm":
	default:
		return errString("不支持的数据库类型，仅支持 mysql / postgres / dm")
	}
	if c.Host == "" {
		return errString("主机地址不能为空")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return errString("端口无效")
	}
	return nil
}

// errString 简易 error 实现
type errString string

func (e errString) Error() string { return string(e) }

// handleDatabasesList 处理 GET /api/databases
func handleDatabasesList(w http.ResponseWriter, r *http.Request) {
	list, err := dao.ListDbConnections(queryStr(r, "keyword"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range list {
		maskPassword(&list[i])
	}
	writeOK(w, list)
}

// handleDatabasesCreate 处理 POST /api/databases
func handleDatabasesCreate(w http.ResponseWriter, r *http.Request) {
	var body dao.DbConnection
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateDbConnection(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	c, err := dao.CreateDbConnection(body)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 数据库连接变更后，使向量缓存失效
	service.GetDbConnEmbeddingStore().Invalidate()
	maskPassword(c)
	writeOK(w, c)
}

// handleDatabaseTestNew 处理 POST /api/databases/test
func handleDatabaseTestNew(w http.ResponseWriter, r *http.Request) {
	var body dao.DbConnection
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateDbConnection(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ms, err := service.TestDbConnection(&body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true, "durationMs": ms})
}

// handleDatabaseUpdate 处理 PUT /api/databases/{id}
func handleDatabaseUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "连接 ID 无效")
		return
	}
	var body dao.DbConnection
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateDbConnection(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Password == "******" {
		old, err := dao.GetDbConnection(id)
		if err != nil || old == nil {
			writeError(w, http.StatusNotFound, "数据库连接不存在")
			return
		}
		body.Password = old.Password
	}
	c, err := dao.UpdateDbConnection(id, body)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if c == nil {
		writeError(w, http.StatusNotFound, "数据库连接不存在")
		return
	}
	// 数据库连接变更后，使向量缓存失效
	service.GetDbConnEmbeddingStore().Invalidate()
	maskPassword(c)
	writeOK(w, c)
}

// handleDatabaseDelete 处理 DELETE /api/databases/{id}
func handleDatabaseDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "连接 ID 无效")
		return
	}
	if err := dao.DeleteDbConnection(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	// 数据库连接变更后，使向量缓存失效
	service.GetDbConnEmbeddingStore().Invalidate()
	writeOK(w, map[string]any{"ok": true})
}

// handleDatabaseTest 处理 POST /api/databases/{id}/test
func handleDatabaseTest(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "连接 ID 无效")
		return
	}
	c, err := dao.GetDbConnection(id)
	if err != nil || c == nil {
		writeError(w, http.StatusNotFound, "数据库连接不存在")
		return
	}
	ms, err := service.TestDbConnection(c)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true, "durationMs": ms})
}

// handleDatabaseQuery 处理 POST /api/databases/{id}/query
func handleDatabaseQuery(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "连接 ID 无效")
		return
	}
	var body struct {
		SQL string `json:"sql"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sqlText := strings.TrimSpace(body.SQL)
	if sqlText == "" {
		writeError(w, http.StatusBadRequest, "SQL 不能为空")
		return
	}
	c, err := dao.GetDbConnection(id)
	if err != nil || c == nil {
		writeError(w, http.StatusNotFound, "数据库连接不存在")
		return
	}
	res, err := service.ExecuteDbQuery(c, sqlText)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, res)
}
