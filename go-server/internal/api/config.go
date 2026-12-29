package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/db"
	"github.com/AutoX/go-server/internal/service"
)

// jsonMarshal JSON 序列化辅助
func jsonMarshal(v any) (string, error) {
	data, err := json.Marshal(v)
	return string(data), err
}

// ======================== AI 配置 ========================

// AIProvider AI 提供商
type AIProvider struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	APIURL string `json:"apiUrl"`
	APIKey string `json:"apiKey"`
	Model  string `json:"model"`
	// InputPrice / OutputPrice 模型单价（每百万 token，可选；0 或未填表示不计费）
	InputPrice  float64 `json:"inputPrice"`
	OutputPrice float64 `json:"outputPrice"`
}

// AIConfigState 完整 AI 配置
type AIConfigState struct {
	Providers        []AIProvider `json:"providers"`
	ActiveProviderID string       `json:"activeProviderId"`
	UseKnowledge     bool         `json:"useKnowledge"`
	UseMCP           bool         `json:"useMCP"`
	GeneralMode      bool         `json:"generalMode"`
	SelectedProject  string       `json:"selectedProjectId,omitempty"`
}

func getAllProviders() []AIProvider {
	d, err := db.Get()
	if err != nil {
		return []AIProvider{}
	}
	rows, err := d.Query(`SELECT id, name, api_url, api_key, model, COALESCE(input_price, 0), COALESCE(output_price, 0) FROM ai_providers ORDER BY sort_order, created_at`)
	if err != nil {
		return []AIProvider{}
	}
	defer rows.Close()

	out := []AIProvider{}
	for rows.Next() {
		var p AIProvider
		if err := rows.Scan(&p.ID, &p.Name, &p.APIURL, &p.APIKey, &p.Model, &p.InputPrice, &p.OutputPrice); err != nil {
			continue
		}
		out = append(out, p)
	}
	return out
}

func defaultAIConfig() AIConfigState {
	return AIConfigState{
		Providers: []AIProvider{{
			ID: "default", Name: "OpenAI",
			APIURL: "https://api.openai.com/v1", APIKey: "", Model: "gpt-4o",
		}},
		ActiveProviderID: "default",
		UseKnowledge:     true,
		UseMCP:           true,
		GeneralMode:      false,
	}
}

func getFullAIConfig() AIConfigState {
	providers := getAllProviders()
	if len(providers) == 0 {
		def := defaultAIConfig()
		saveFullAIConfig(def)
		return def
	}
	activeID := service.GetConfigValueString("ai_active_provider_id", "")
	if activeID == "" {
		activeID = providers[0].ID
	}
	return AIConfigState{
		Providers:        providers,
		ActiveProviderID: activeID,
		UseKnowledge:     service.GetConfigValueBool("ai_use_knowledge", true),
		UseMCP:           service.GetConfigValueBool("ai_use_mcp", true),
		GeneralMode:      service.GetConfigValueBool("ai_general_mode", false),
		SelectedProject:  service.GetConfigValueString("ai_selected_project_id", ""),
	}
}

func saveFullAIConfig(cfg AIConfigState) error {
	d, err := db.Get()
	if err != nil {
		return err
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM ai_providers`); err != nil {
		tx.Rollback()
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO ai_providers (id, name, api_url, api_key, model, input_price, output_price, sort_order) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	for i, p := range cfg.Providers {
		if _, err := stmt.Exec(p.ID, p.Name, p.APIURL, p.APIKey, p.Model, p.InputPrice, p.OutputPrice, i); err != nil {
			stmt.Close()
			tx.Rollback()
			return err
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		return err
	}

	_ = service.SetConfigValue("ai_active_provider_id", cfg.ActiveProviderID)
	_ = service.SetConfigValue("ai_use_knowledge", cfg.UseKnowledge)
	_ = service.SetConfigValue("ai_use_mcp", cfg.UseMCP)
	_ = service.SetConfigValue("ai_general_mode", cfg.GeneralMode)
	if cfg.SelectedProject != "" {
		_ = service.SetConfigValue("ai_selected_project_id", cfg.SelectedProject)
	}
	return nil
}

func handleAIConfigGet(w http.ResponseWriter, r *http.Request) {
	writeOK(w, getFullAIConfig())
}

func handleAIConfigPut(w http.ResponseWriter, r *http.Request) {
	var cfg AIConfigState
	if err := readJSON(r, &cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if cfg.Providers == nil {
		writeError(w, http.StatusBadRequest, "缺少 providers 数组")
		return
	}
	if err := saveFullAIConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

func handleProvidersList(w http.ResponseWriter, r *http.Request) {
	writeOK(w, getAllProviders())
}

func handleProvidersCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string  `json:"name"`
		APIURL      string  `json:"apiUrl"`
		APIKey      string  `json:"apiKey"`
		Model       string  `json:"model"`
		InputPrice  float64 `json:"inputPrice"`
		OutputPrice float64 `json:"outputPrice"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	d, err := db.Get()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := fmt.Sprintf("p_%x%x", time.Now().UnixMilli(), time.Now().UnixNano()%10000)
	var count int
	_ = d.QueryRow(`SELECT COUNT(*) FROM ai_providers`).Scan(&count)

	name := body.Name
	if name == "" {
		name = "新提供商"
	}
	apiURL := body.APIURL
	if apiURL == "" {
		apiURL = "https://api.openai.com/v1"
	}
	model := body.Model
	if model == "" {
		model = "gpt-4o"
	}
	if _, err := d.Exec(`INSERT INTO ai_providers (id, name, api_url, api_key, model, input_price, output_price, sort_order) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, name, apiURL, body.APIKey, model, body.InputPrice, body.OutputPrice, count); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true, "id": id, "providers": getAllProviders()})
}

func handleProviderUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "缺少提供商 ID")
		return
	}
	d, err := db.Get()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var body struct {
		Name        *string  `json:"name"`
		APIURL      *string  `json:"apiUrl"`
		APIKey      *string  `json:"apiKey"`
		Model       *string  `json:"model"`
		InputPrice  *float64 `json:"inputPrice"`
		OutputPrice *float64 `json:"outputPrice"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := d.Exec(`UPDATE ai_providers SET
		name = COALESCE(?, name),
		api_url = COALESCE(?, api_url),
		api_key = COALESCE(?, api_key),
		model = COALESCE(?, model),
		input_price = COALESCE(?, input_price),
		output_price = COALESCE(?, output_price),
		updated_at = ?
		WHERE id = ?`,
		body.Name, body.APIURL, body.APIKey, body.Model, body.InputPrice, body.OutputPrice,
		time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "提供商不存在")
		return
	}
	writeOK(w, map[string]any{"ok": true, "providers": getAllProviders()})
}

func handleProviderDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "缺少提供商 ID")
		return
	}
	d, err := db.Get()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	res, err := d.Exec(`DELETE FROM ai_providers WHERE id = ?`, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "提供商不存在")
		return
	}
	if service.GetConfigValueString("ai_active_provider_id", "") == id {
		remaining := getAllProviders()
		if len(remaining) > 0 {
			_ = service.SetConfigValue("ai_active_provider_id", remaining[0].ID)
		}
	}
	writeOK(w, map[string]any{"ok": true, "providers": getAllProviders()})
}

func handleActiveProvider(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ActiveProviderID string `json:"activeProviderId"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.ActiveProviderID == "" {
		writeError(w, http.StatusBadRequest, "缺少 activeProviderId")
		return
	}
	if err := service.SetConfigValue("ai_active_provider_id", body.ActiveProviderID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

// ======================== 系统设置 ========================

// SystemConfigState 系统设置（工作区默认目录 + 数据存储根目录 + 数据库存储位置）
type SystemConfigState struct {
	AppDir  string `json:"appDir"`
	DataDir string `json:"dataDir"`
	DBPath  string `json:"dbPath"`
	// DefaultWorkspace 工作区默认目录：仅控制 AI 助手左侧「工作区」面板默认打开的目录
	DefaultWorkspace string `json:"defaultWorkspace"`
	// DataRoot 数据存储默认根目录：文件读写工具未指定路径时的默认根目录
	DataRoot string `json:"dataRoot"`
	// ToolResultLLM 是否启用 LLM 对工具结果做结构化识别（tool_result step）
	ToolResultLLM     bool   `json:"toolResultLLM"`
	BootstrapPath      string `json:"bootstrapPath"`
	DataDirFromEnv     bool   `json:"dataDirFromEnv"`
	DataDirNeedRestart bool   `json:"dataDirNeedRestart"`
}

func getSystemConfig() SystemConfigState {
	boot := config.LoadBootstrap()
	needRestart := false
	if boot.DataDir != "" {
		if abs, err := filepath.Abs(boot.DataDir); err == nil {
			needRestart = abs != config.DataDir
		}
	}
	return SystemConfigState{
		AppDir:           config.AppDir,
		DataDir:          config.DataDir,
		DBPath:           config.DBPath(),
		DefaultWorkspace: config.DefaultWorkspace,
		DataRoot:         config.DataRoot,
		ToolResultLLM:    config.ToolResultLLM,
		BootstrapPath:    config.BootstrapPath(),
		// 仅当「引导配置未指定 DataDir」且「环境变量存在」时，环境变量才真正生效。
		// 若用户已在设置页配置了数据目录，配置优先，环境变量被忽略，此时不再提示。
		DataDirFromEnv:     boot.DataDir == "" && os.Getenv("ACM_DATA_DIR") != "",
		DataDirNeedRestart: needRestart,
	}
}

func handleSystemConfigGet(w http.ResponseWriter, r *http.Request) {
	writeOK(w, getSystemConfig())
}

func handleSystemConfigPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DefaultWorkspace *string `json:"defaultWorkspace"`
		DataRoot         *string `json:"dataRoot"`
		DataDir          *string `json:"dataDir"`
		ToolResultLLM    *bool   `json:"toolResultLLM"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	boot := config.LoadBootstrap()
	needRestart := false
	dataDirChanged := false
	newDataDir := ""

	if body.DefaultWorkspace != nil {
		ws := strings.TrimSpace(*body.DefaultWorkspace)
		if ws != "" {
			abs, err := filepath.Abs(ws)
			if err != nil {
				writeError(w, http.StatusBadRequest, "默认工作目录路径无效: "+err.Error())
				return
			}
			info, err := os.Stat(abs)
			if err != nil || !info.IsDir() {
				writeError(w, http.StatusBadRequest, "默认工作目录不存在或不是目录: "+abs)
				return
			}
			ws = abs
		}
		boot.DefaultWorkspace = ws
		config.DefaultWorkspace = ws
	}

	if body.DataRoot != nil {
		dr := strings.TrimSpace(*body.DataRoot)
		if dr != "" {
			abs, err := filepath.Abs(dr)
			if err != nil {
				writeError(w, http.StatusBadRequest, "数据存储根目录路径无效: "+err.Error())
				return
			}
			info, err := os.Stat(abs)
			if err != nil || !info.IsDir() {
				writeError(w, http.StatusBadRequest, "数据存储根目录不存在或不是目录: "+abs)
				return
			}
			dr = abs
		}
		boot.DataRoot = dr
		config.SetDataRoot(dr)
	}

	if body.DataDir != nil {
		dir := strings.TrimSpace(*body.DataDir)
		if dir == "" {
			// 空值表示恢复默认（<AppDir>/.data）
			boot.DataDir = ""
			newDataDir = filepath.Join(config.AppDir, ".data")
		} else {
			abs, err := filepath.Abs(dir)
			if err != nil {
				writeError(w, http.StatusBadRequest, "数据库存储位置无效: "+err.Error())
				return
			}
			// 校验可写：创建目录并写测试文件
			if err := os.MkdirAll(abs, 0o755); err != nil {
				writeError(w, http.StatusBadRequest, "无法创建目录: "+err.Error())
				return
			}
			probe := filepath.Join(abs, ".acm-write-test")
			if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
				writeError(w, http.StatusBadRequest, "目录不可写: "+err.Error())
				return
			}
			_ = os.Remove(probe)
			boot.DataDir = abs
			newDataDir = abs
		}
		dataDirChanged = true
	}

	if body.ToolResultLLM != nil {
		boot.ToolResultLLM = body.ToolResultLLM
		config.SetToolResultLLM(*body.ToolResultLLM)
	}

	if err := config.SaveBootstrap(boot); err != nil {
		writeError(w, http.StatusInternalServerError, "保存配置失败: "+err.Error())
		return
	}

	// 数据目录变更：立即切换运行时数据目录并重连数据库，无需重启即可生效。
	// （初始配置向导阶段尚无进行中的查询，切换安全；设置页修改同理。）
	if dataDirChanged {
		config.SetDataDir(newDataDir)
		if err := db.Reload(); err != nil {
			writeError(w, http.StatusInternalServerError, "切换数据目录失败: "+err.Error())
			return
		}
		needRestart = false
	}

	state := getSystemConfig()
	state.DataDirNeedRestart = needRestart
	writeOK(w, map[string]any{
		"ok":          true,
		"needRestart": needRestart,
		"config":      state,
	})
}

func handleAIOptions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UseKnowledge      *bool   `json:"useKnowledge"`
		UseMCP            *bool   `json:"useMCP"`
		GeneralMode       *bool   `json:"generalMode"`
		SelectedProjectID *string `json:"selectedProjectId"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.UseKnowledge != nil {
		_ = service.SetConfigValue("ai_use_knowledge", *body.UseKnowledge)
	}
	if body.UseMCP != nil {
		_ = service.SetConfigValue("ai_use_mcp", *body.UseMCP)
	}
	if body.GeneralMode != nil {
		_ = service.SetConfigValue("ai_general_mode", *body.GeneralMode)
	}
	if body.SelectedProjectID != nil {
		_ = service.SetConfigValue("ai_selected_project_id", *body.SelectedProjectID)
	}
	writeOK(w, map[string]any{"ok": true})
}