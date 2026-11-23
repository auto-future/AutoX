package service

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 变更日志服务 ========================

// LogChangeParams 记录变更的参数
type LogChangeParams struct {
	FilePath       string
	ChangeType     string // create | update | delete | rename
	Description    string
	OldCode        string
	NewCode        string
	SessionID      string
	MessageID      *int64
	ExecutionLogID *int64
}

// LogChange 记录一次文件变更
func LogChange(p LogChangeParams) (int64, error) {
	fileName := filepath.Base(p.FilePath)

	id, err := dao.CreateChangeLog(dao.ChangeLogParams{
		FilePath:       p.FilePath,
		FileName:       fileName,
		RelativePath:   fileName,
		ChangeType:     p.ChangeType,
		Description:    p.Description,
		SessionID:      p.SessionID,
		MessageID:      p.MessageID,
		ExecutionLogID: p.ExecutionLogID,
		Operator:       "ai",
	})
	if err != nil {
		return 0, err
	}

	var oldPtr, newPtr *string
	if p.OldCode != "" {
		oldPtr = &p.OldCode
	}
	if p.NewCode != "" {
		newPtr = &p.NewCode
	}
	if err := dao.SaveChangeLogContent(id, oldPtr, newPtr); err != nil {
		return id, err
	}

	desc := p.Description
	if len([]rune(desc)) > 80 {
		desc = string([]rune(desc)[:80])
	}
	fmt.Printf("[ChangeLog] %s %s: %s\n", p.ChangeType, fileName, desc)
	return id, nil
}

// SearchChangeLog 搜索变更记录并格式化为文本（供智能体使用）
func SearchChangeLog(query string, limit int, startTime, endTime string) string {
	keywords := dao.SplitKeywords(query)
	logs, err := dao.SearchChangeLogs(keywords, limit)
	if err != nil {
		return "搜索修改记录失败: " + err.Error()
	}

	if len(logs) == 0 {
		all, _ := dao.ListChangeLogs(dao.ChangeLogQuery{StartTime: startTime, EndTime: endTime, Limit: 1000})
		if len(all) == 0 {
			return "暂无修改记录。"
		}
		hint := ""
		if startTime != "" || endTime != "" {
			st, et := startTime, endTime
			if st == "" {
				st = "不限"
			}
			if et == "" {
				et = "不限"
			}
			hint = fmt.Sprintf("（时间范围: %s ~ %s）", st, et)
		}
		return fmt.Sprintf("未找到与\"%s\"相关的修改记录%s。共 %d 条记录。", query, hint, len(all))
	}

	typeLabel := map[string]string{
		"create": "新建", "update": "修改", "delete": "删除", "rename": "重命名",
	}

	var b strings.Builder
	fmt.Fprintf(&b, "找到 %d 条相关修改记录：\n", len(logs))
	for i, log := range logs {
		label := typeLabel[log.ChangeType]
		if label == "" {
			label = log.ChangeType
		}
		fmt.Fprintf(&b, "\n--- [%d] %s %s ---\n", i+1, label, log.RelativePath)
		fmt.Fprintf(&b, "文件: %s\n", log.FileName)
		fmt.Fprintf(&b, "时间: %s\n", log.CreatedAt)
		fmt.Fprintf(&b, "说明: %s\n", orDefault(log.Description, "无"))

		detail, err := dao.GetChangeLogDetail(log.ID)
		if err == nil && detail != nil {
			if s, ok := detail.OldCode.(string); ok && s != "" {
				fmt.Fprintf(&b, "旧代码:\n```\n%s\n```\n", truncate(s, 200))
			}
			if s, ok := detail.NewCode.(string); ok && s != "" {
				fmt.Fprintf(&b, "新代码:\n```\n%s\n```\n", truncate(s, 200))
			}
		}
	}
	return b.String()
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}

// NowISO 返回本地时间的 ISO8601 字符串
func NowISO() string {
	return time.Now().Format("2006-01-02T15:04:05.000Z")
}
