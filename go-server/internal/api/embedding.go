// Package api — Embedding 配置管理与模型下载。
//
// 提供 embedding 服务的 endpoint / model / apiKey 配置读写、连通性测试、
// 内置模型（multilingual-e5-small）自动下载。
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/embedserver"

	"github.com/AutoX/go-server/internal/service"
)

// DefaultBuiltinModel 内置模型名称
const DefaultBuiltinModel = "multilingual-e5-small"

// minONNXModelSize 完整 multilingual-e5-small ONNX 约 470MB；低于 50MB 基本可判定为下载不完整
const minONNXModelSize = 50 * 1024 * 1024

// ======================== 配置读写 ========================

// embeddingConfig Embedding 配置
type embeddingConfig struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	APIKey   string `json:"apiKey"`
}

// handleEmbeddingConfigGet GET /api/config/embedding
func handleEmbeddingConfigGet(w http.ResponseWriter, r *http.Request) {
	cfg := embeddingConfig{
		Endpoint: service.GetConfigValueString("bge_endpoint", ""),
		Model:    service.GetConfigValueString("bge_model", ""),
		APIKey:   service.GetConfigValueString("bge_api_key", ""),
	}
	engine := service.GetEmbeddingEngine()
	writeOK(w, map[string]any{
		"endpoint":  cfg.Endpoint,
		"model":     cfg.Model,
		"apiKey":    cfg.APIKey,
		"available": engine.Available(),
		"dimension": engine.Dimension(),
		"modelsDir": config.BGEModelsDir(),
		"hasModel":  IsBuiltinModelDownloaded(),
		"models": map[string]any{
			DefaultBuiltinModel: map[string]any{
				"downloaded": IsBuiltinModelDownloaded(),
			},
		},
	})
}

// handleEmbeddingConfigPut PUT /api/config/embedding
func handleEmbeddingConfigPut(w http.ResponseWriter, r *http.Request) {
	var body embeddingConfig
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	body.Endpoint = strings.TrimSpace(body.Endpoint)
	body.Model = strings.TrimSpace(body.Model)

	_ = service.SetConfigValue("bge_endpoint", body.Endpoint)
	_ = service.SetConfigValue("bge_model", body.Model)
	_ = service.SetConfigValue("bge_api_key", body.APIKey)

	service.ReloadEmbeddingConfig()

	writeOK(w, map[string]any{"ok": true})
}

// handleEmbeddingTest 测试 Embedding 服务连通性
func handleEmbeddingTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint string `json:"endpoint"`
		Model    string `json:"model"`
		APIKey   string `json:"apiKey"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	endpoint := strings.TrimSpace(body.Endpoint)
	if endpoint == "" {
		endpoint = service.GetConfigValueString("bge_endpoint", "")
	}
	if endpoint == "" {
		endpoint = "http://localhost:8090/v1/embeddings"
	}
	model := strings.TrimSpace(body.Model)
	if model == "" {
		model = service.GetConfigValueString("bge_model", "")
	}
	// 仅当使用内置本地服务时才回退默认模型名
	if model == "" && endpoint == "http://localhost:8090/v1/embeddings" {
		model = DefaultBuiltinModel
	}
	apiKey := body.APIKey
	if apiKey == "" {
		apiKey = service.GetConfigValueString("bge_api_key", "")
	}

	reqBody, _ := json.Marshal(map[string]any{
		"model": model,
		"input": []string{"连通性测试"},
	})

	req, err := http.NewRequest("POST", endpoint, bytes.NewReader(reqBody))
	if err != nil {
		writeOK(w, map[string]any{
			"ok":    false,
			"error": "构建请求失败: " + err.Error(),
		})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := &http.Client{Timeout: 15 * time.Second}
	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start).Milliseconds()

	if err != nil {
		writeOK(w, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("连接服务失败: %v (%dms)", err, elapsed),
		})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		var errBody map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		writeOK(w, map[string]any{
			"ok":     false,
			"status": resp.StatusCode,
			"error":  fmt.Sprintf("HTTP %d (%dms)", resp.StatusCode, elapsed),
			"body":   errBody,
		})
		return
	}

	var embResp struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&embResp)

	dimension := 0
	if len(embResp.Data) > 0 && len(embResp.Data[0].Embedding) > 0 {
		dimension = len(embResp.Data[0].Embedding)
	}

	writeOK(w, map[string]any{
		"ok":        true,
		"status":    resp.StatusCode,
		"elapsedMs": elapsed,
		"dimension": dimension,
	})
}

// ======================== 模型下载 ========================

// mirrorSource 镜像源定义
type mirrorSource struct {
	Name    string
	URLFunc func(org, model, file string) string
}

// modelFile 模型文件（远程路径 → 本地路径映射）
type modelFile struct {
	remotePath string
	localPath  string
}

var mirrors = []mirrorSource{
	{"ModelScope", func(org, model, file string) string {
		return fmt.Sprintf("https://modelscope.cn/models/%s/%s/resolve/master/%s", org, model, file)
	}},
	{"HF-Mirror", func(org, model, file string) string {
		return fmt.Sprintf("https://hf-mirror.com/%s/%s/resolve/main/%s", org, model, file)
	}},
	{"HuggingFace", func(org, model, file string) string {
		return fmt.Sprintf("https://huggingface.co/%s/%s/resolve/main/%s", org, model, file)
	}},
}

// 内置模型文件列表
var builtinModelFiles = []modelFile{
	{"config.json", "config.json"},
	{"tokenizer.json", "tokenizer.json"},
	{"tokenizer_config.json", "tokenizer_config.json"},
	{"onnx/model.onnx", "onnx/model.onnx"},
}

// 下载状态
var (
	downloadMu     sync.Mutex
	downloadStatus = struct {
		Running bool   `json:"running"`
		Done    bool   `json:"done"`
		Model   string `json:"model"`
		File    string `json:"file"`
		Total   int64  `json:"total"`
		Current int64  `json:"current"`
		Error   string `json:"error"`
	}{}
)

// handleEmbeddingDownloadModel 触发模型下载
func handleEmbeddingDownloadModel(w http.ResponseWriter, r *http.Request) {
	downloadMu.Lock()
	if downloadStatus.Running {
		downloadMu.Unlock()
		writeOK(w, map[string]any{"ok": false, "running": true, "error": "下载正在进行中"})
		return
	}
	downloadStatus.Running = true
	downloadStatus.Done = false
	downloadStatus.Error = ""
	downloadStatus.Model = DefaultBuiltinModel
	downloadMu.Unlock()

	go downloadBuiltinModel()

	writeOK(w, map[string]any{"ok": true, "model": DefaultBuiltinModel, "running": true})
}

// handleEmbeddingDownloadStatus 查询下载进度
func handleEmbeddingDownloadStatus(w http.ResponseWriter, r *http.Request) {
	downloadMu.Lock()
	status := downloadStatus
	downloadMu.Unlock()

	writeOK(w, status)
}

// downloadBuiltinModel 后台下载内置模型
func downloadBuiltinModel() {
	modelDir := filepath.Join(config.BGEModelsDir(), DefaultBuiltinModel)
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		updateDownloadStatus(true, false, "", 0, 0, "创建目录失败: "+err.Error())
		return
	}

	for _, mf := range builtinModelFiles {
		localPath := filepath.Join(modelDir, mf.localPath)

		// 跳过已存在且完整的文件；损坏/过小文件必须重新下载
		if info, err := os.Stat(localPath); err == nil && info.Size() > 0 {
			if mf.localPath != "onnx/model.onnx" || info.Size() >= minONNXModelSize {
				updateDownloadStatus(false, false, mf.localPath, 0, 0, "")
				continue
			}
			log.Printf("[Embedding] 检测到损坏的模型文件，将重新下载: %s (%d bytes)", localPath, info.Size())
		}

		// 确保子目录存在
		if dir := filepath.Dir(localPath); dir != modelDir {
			_ = os.MkdirAll(dir, 0o755)
		}

		// 尝试各镜像源
		downloaded := false
		for _, mirror := range mirrors {
			url := mirror.URLFunc("intfloat", DefaultBuiltinModel, mf.remotePath)
			updateDownloadStatus(false, false, fmt.Sprintf("[%s] %s", mirror.Name, mf.localPath), 0, 0, "")

			if err := downloadFile(localPath, url); err != nil {
				log.Printf("[Embedding] %s 下载 %s 失败: %v", mirror.Name, mf.remotePath, err)
				continue
			}
			downloaded = true
			break
		}

		if !downloaded {
			updateDownloadStatus(true, false, mf.localPath, 0, 0,
				fmt.Sprintf("下载 %s 失败（所有镜像均不可用）", mf.remotePath))
			return
		}
	}

	updateDownloadStatus(false, true, "下载完成", 0, 0, "")
	log.Printf("[Embedding] 内置模型 %s 下载完成", DefaultBuiltinModel)

	// 下载完成后自动设置 endpoint（如果还没配置的话）
	if ep := service.GetConfigValueString("bge_endpoint", ""); ep == "" {
		_ = service.SetConfigValue("bge_endpoint", "http://localhost:8090/v1/embeddings")
		_ = service.SetConfigValue("bge_model", DefaultBuiltinModel)
		service.ReloadEmbeddingConfig()
	}
	embedserver.StartIfReady()

}

func downloadFile(destPath, url string) error {
	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	updateDownloadStatus(false, false, "", total, 0, "")

	tmpPath := destPath + ".tmp"
	_ = os.Remove(tmpPath)
	out, err := os.Create(tmpPath)
	if err != nil {
		return err
	}

	var written int64
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := out.Write(buf[:n]); writeErr != nil {
				_ = out.Close()
				_ = os.Remove(tmpPath)
				return writeErr
			}
			written += int64(n)
			updateDownloadStatus(false, false, "", total, written, "")
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = out.Close()
			_ = os.Remove(tmpPath)
			return readErr
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if total > 0 && written != total {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("下载不完整: 期望 %d bytes，实际 %d bytes", total, written)
	}
	if strings.HasSuffix(strings.ToLower(destPath), filepath.Join("onnx", "model.onnx")) && written < minONNXModelSize {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("ONNX 模型文件大小异常: %d bytes", written)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	return nil
}

func updateDownloadStatus(isErr, done bool, file string, total, current int64, errMsg string) {
	downloadMu.Lock()
	defer downloadMu.Unlock()
	if file != "" {
		downloadStatus.File = file
	}
	if total > 0 {
		downloadStatus.Total = total
	}
	downloadStatus.Current = current
	if errMsg != "" {
		downloadStatus.Error = errMsg
		downloadStatus.Running = false
	}
	if isErr {
		downloadStatus.Running = false
		downloadStatus.Error = errMsg
	}
	if done {
		downloadStatus.Done = true
		downloadStatus.Running = false
	}
}

// IsBuiltinModelDownloaded 检查内置模型是否已下载完成
func IsBuiltinModelDownloaded() bool {
	modelDir := filepath.Join(config.BGEModelsDir(), DefaultBuiltinModel)
	for _, mf := range builtinModelFiles {
		path := filepath.Join(modelDir, mf.localPath)
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 {
			return false
		}
		if mf.localPath == "onnx/model.onnx" && info.Size() < minONNXModelSize {
			return false
		}
	}
	return true
}

// EnsureBuiltinModel 确保内置模型已下载（首次启动时调用）
func EnsureBuiltinModel() error {
	if IsBuiltinModelDownloaded() {
		return nil
	}
	log.Printf("[Embedding] 内置模型 %s 未下载，开始自动下载...", DefaultBuiltinModel)

	downloadMu.Lock()
	if downloadStatus.Running {
		downloadMu.Unlock()
		return fmt.Errorf("下载已在进行中")
	}
	downloadStatus.Running = true
	downloadStatus.Done = false
	downloadStatus.Model = DefaultBuiltinModel
	downloadMu.Unlock()

	downloadBuiltinModel()

	downloadMu.Lock()
	errMsg := downloadStatus.Error
	downloadMu.Unlock()

	if errMsg != "" {
		return fmt.Errorf("%s", errMsg)
	}
	return nil
}
