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

// handleDatabases 处理 /api/databases
//
//	GET  ?keyword=  列出数据库连接
//	POST            新增连接
func handleDatabases(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := dao.ListDbConnections(queryStr(r, "keyword"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for i := range list {
			maskPassword(&list[i])
		}
		writeOK(w, list)

	case http.MethodPost:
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
		maskPassword(c)
		writeOK(w, c)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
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

// handleDatabaseByID 处理 /api/databases/{id}
//
//	PUT    更新连接
//	DELETE 删除连接
//	POST   {id}/test、{id}/query
func handleDatabaseByID(w http.ResponseWriter, r *http.Request) {
	tail := pathTail(r, "/api/databases/")
	if tail == "" {
		writeError(w, http.StatusBadRequest, "缺少连接 ID")
		return
	}

	parts := strings.SplitN(tail, "/", 2)

	// 特殊路径：/api/databases/test（临时配置测试，无 ID）
	if parts[0] == "test" && r.Method == http.MethodPost {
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
		return
	}

	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "连接 ID 无效")
		return
	}

	if len(parts) == 2 {
		switch parts[1] {
		case "test":
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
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
			return

		case "query":
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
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
			return

		default:
			writeError(w, http.StatusNotFound, "not found")
			return
		}
	}

	switch r.Method {
	case http.MethodPut:
		var body dao.DbConnection
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := validateDbConnection(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		// 密码为 ****** 表示不修改，沿用原密码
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
		maskPassword(c)
		writeOK(w, c)

	case http.MethodDelete:
		if err := dao.DeleteDbConnection(id); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeOK(w, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
