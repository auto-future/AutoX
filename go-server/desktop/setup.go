//
// 桌面端首次启动配置向导。
// 首次运行时展示独立配置页，用户依次配置数据目录、LLM 提供商、下载 Embedding 模型后进入主界面。
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"github.com/AutoX/go-server/internal/api"
	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/embedserver"
	"github.com/AutoX/go-server/internal/service"
)

// setupPageHTML 初始配置页面（独立 HTML，构建时内嵌）
//
//go:embed setup.html
var setupPageHTML []byte

// isFirstRun 是否首次运行（未标记 setup 完成）
func isFirstRun() bool {
	return service.GetConfigValueString("desktop_setup_done", "") != "true"
}

// handleSetupStatus 返回桌面端初始化状态（供 setup 页和主 SPA 使用）
func handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"firstRun":   isFirstRun(),
		"dataDir":    config.DataDir,
		"hasModel":   api.IsBuiltinModelDownloaded(),
		"modelsDir":  config.BGEModelsDir(),
		"appDir":     config.AppDir,
		"appVersion": Version,
	})
}

// handleSetupComplete 标记初始配置完成，启动 Embedding 服务
func handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	_ = service.SetConfigValue("desktop_setup_done", "true")
	log.Printf("[Setup] 初始配置完成")

	// 模型下载完成后由后端公共逻辑启动本地 Embedding 服务
	embedserver.StartIfReady()

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleSetupReset 重置初始配置标记（从设置页重新进入配置向导）
func handleSetupReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	_ = service.SetConfigValue("desktop_setup_done", "")
	log.Printf("[Setup] 已重置配置标记")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// serveSetupPage 提供初始配置页面（独立 HTML，不依赖 SPA）
func (a *app) serveSetupPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	// 注入服务端地址，让页面中的 fetch 使用正确的 origin
	html := string(setupPageHTML)
	html = replaceFirst(html, "{{SERVER_ADDR}}", a.addr)
	html = replaceFirst(html, "{{APP_VERSION}}", Version)
	html = replaceFirst(html, "{{DATA_DIR}}", jsStringEscape(config.DataDir))
	html = replaceFirst(html, "{{HAS_MODEL}}", fmt.Sprintf("%v", api.IsBuiltinModelDownloaded()))
	html = replaceFirst(html, "{{MODELS_DIR}}", jsStringEscape(config.BGEModelsDir()))
	_, _ = w.Write([]byte(html))
}

// jsStringEscape 将 Go 字符串转义为可在 JavaScript 单引号字符串中安全使用的形式
// 主要处理反斜杠（Windows 路径分隔符），避免被 JS 解释为转义序列
func jsStringEscape(s string) string {
	result := ""
	for _, ch := range s {
		switch ch {
		case '\\':
			result += "\\\\"
		case '\n':
			result += "\\n"
		case '\r':
			result += "\\r"
		case '\t':
			result += "\\t"
		case '\'':
			result += "\\'"
		default:
			result += string(ch)
		}
	}
	return result
}

func replaceFirst(s, old, new string) string {
	i := 0
	for i < len(s) {
		j := indexOf(s[i:], old)
		if j < 0 {
			break
		}
		return s[:i+j] + new + s[i+j+len(old):]
	}
	return s
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// writeJSON / writeError — setup 包内联实现（避免与 api 包循环依赖）
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
