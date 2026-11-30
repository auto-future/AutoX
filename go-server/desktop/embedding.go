//
// 桌面端自动下载内置模型并启动本地 Python embedding HTTP 服务。
// 如果用户已在设置页配置了远程 endpoint，则跳过本地启动。
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/AutoX/go-server/internal/api"
	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/proc"
	"github.com/AutoX/go-server/internal/service"
)

// embeddingProcess 当前运行的 Python embedding 子进程
var embeddingProcess *exec.Cmd

// embeddingServerStarted 是否已启动过 embedding 服务（防止重复启动）
var embeddingServerStarted bool

// StartEmbeddingServerIfReady 检查模型是否已就绪，如果是则启动本地 Embedding 服务。
// 供 setup 完成后和 main.go 非首次启动时调用。
func StartEmbeddingServerIfReady() {
	if embeddingServerStarted {
		return
	}
	// 用户已配置远程 endpoint，不需要本地服务
	cfgEndpoint := service.GetConfigValueString("bge_endpoint", "")
	if cfgEndpoint != "" && cfgEndpoint != "http://localhost:8090/v1/embeddings" {
		log.Printf("[Embedding] 用户已配置远程 endpoint: %s，跳过本地服务", cfgEndpoint)
		return
	}
	// 检查模型是否已下载
	if !api.IsBuiltinModelDownloaded() {
		log.Printf("[Embedding] 内置模型尚未下载，跳过本地服务启动")
		return
	}
	// 启动本地服务
	embeddingServerStarted = true
	if err := startEmbeddingServerInner(config.DataDir, cfgEndpoint); err != nil {
		log.Printf("[Desktop] Embedding 服务启动失败: %v（不影响主功能）", err)
	}
}

// startEmbeddingServerInner 内部实现：查找 Python + 脚本，启动子进程

func startEmbeddingServerInner(dataDir string, cfgEndpoint string) error {
	scriptPath, modelsDir := findEmbeddingFiles(dataDir)
	if scriptPath == "" {
		log.Printf("[Embedding] 未找到 embedding_server.py，本地 embedding 不可用")
		log.Printf("[Embedding]   提示: 将 embedding_server.py 放在数据目录下可启用本地服务")
		log.Printf("[Embedding]   或在设置页配置远程 Embedding endpoint")
		return nil
	}

	pythonBin := findPython()
	if pythonBin == "" {
		log.Printf("[Embedding] 未找到 Python 3，本地 embedding 不可用。请安装 Python 3.9+ 并确保在 PATH 中")
		return nil
	}

	if !checkPythonDeps(pythonBin) {
		log.Printf("[Embedding] 正在安装 Python 依赖...")
		installCmd := exec.Command(pythonBin, "-m", "pip", "install",
			"--quiet", "--disable-pip-version-check",
			"numpy", "onnxruntime", "uvicorn", "fastapi", "pydantic", "tokenizers")
		installCmd.Stdout = os.Stdout
		installCmd.Stderr = os.Stderr
		if e := installCmd.Run(); e != nil {
			log.Printf("[Embedding] 安装依赖失败: %v（embedding 服务不可用）", e)
			return nil
		}
		log.Printf("[Embedding] Python 依赖安装完成")
	}

	cmd := exec.Command(pythonBin, scriptPath)
	cmd.Env = append(os.Environ(),
		"BGE_MODELS_DIR="+modelsDir,
		"EMBEDDING_PORT=8090",
	)
	proc.DetachBackground(cmd)

	if err := cmd.Start(); err != nil {
		log.Printf("[Embedding] 启动失败: %v", err)
		return nil
	}

	embeddingProcess = cmd
	log.Printf("[Embedding] Python embedding 服务已启动 (PID: %d, port: 8090)", cmd.Process.Pid)

	go func() {
		_ = cmd.Wait()
		log.Printf("[Embedding] Python 进程已退出")
	}()

	waitForEmbeddingReady(8090, 30*time.Second)

	// 自动设置 endpoint（如果还没配置的话）
	if cfgEndpoint == "" {
		_ = service.SetConfigValue("bge_endpoint", "http://localhost:8090/v1/embeddings")
		_ = service.SetConfigValue("bge_model", api.DefaultBuiltinModel)
		service.ReloadEmbeddingConfig()
	}

	// 打印 BGE 引擎连通性检测结果
	eng := service.GetEmbeddingEngine()
	if eng.Available() {
		log.Printf("[Embedding] BGE 引擎连通性检测成功 (dimension=%d)", eng.Dimension())
	} else {
		log.Printf("[Embedding] BGE 引擎暂不可用，将在首次调用时自动重试")
	}

	return nil
}

// stopEmbeddingServer 停止 Python embedding 子进程。
func stopEmbeddingServer() {
	if embeddingProcess == nil || embeddingProcess.Process == nil {
		return
	}
	log.Printf("[Embedding] 正在停止 Python 进程 (PID: %d)...", embeddingProcess.Process.Pid)
	proc.KillTree(embeddingProcess.Process.Pid)
	embeddingProcess = nil
}

// findEmbeddingFiles 查找 embedding_server.py 和 models/。
func findEmbeddingFiles(dataDir string) (scriptPath, modelsDir string) {
	// 1. DataRoot 下的 bge-models/ 目录（默认位置）
	bgeDir := config.BGEModelsDir()
	if s, m := checkEmbeddingDir(bgeDir); s != "" {
		log.Printf("[Embedding] 从 bge-models 目录加载: %s", bgeDir)
		return s, m
	}

	// 2. exe 同级目录
	if exePath, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exePath)
		if s, m := checkEmbeddingDir(exeDir); s != "" {
			log.Printf("[Embedding] 从 exe 目录加载: %s", exeDir)
			return s, m
		}
	}

	// 3. 数据目录
	if s, m := checkEmbeddingDir(dataDir); s != "" {
		log.Printf("[Embedding] 从数据目录加载: %s", dataDir)
		return s, m
	}

	return "", ""
}

func checkEmbeddingDir(dir string) (scriptPath, modelsDir string) {
	script := filepath.Join(dir, "embedding_server.py")
	models := filepath.Join(dir, "models")
	if _, err := os.Stat(script); err != nil {
		return "", ""
	}
	if info, err := os.Stat(models); err != nil || !info.IsDir() {
		return "", ""
	}
	return script, models
}

func findPython() string {
	candidates := []string{"python", "python3", "py"}
	for _, name := range candidates {
		path, err := exec.LookPath(name)
		if err == nil {
			out, e := exec.Command(path, "--version").Output()
			if e == nil && containsStr(string(out), "Python 3.") {
				return path
			}
		}
	}
	return ""
}

func containsStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func checkPythonDeps(pythonBin string) bool {
	cmd := exec.Command(pythonBin, "-c", "import onnxruntime, fastapi, tokenizers")
	return cmd.Run() == nil
}

func waitForEmbeddingReady(port int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	url := fmt.Sprintf("http://localhost:%d/health", port)

	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				log.Printf("[Embedding] 服务就绪 %s", url)
				return
			}
		}
		time.Sleep(1 * time.Second)
	}
	log.Printf("[Embedding] 等待服务就绪超时 (%ds)", int(timeout.Seconds()))
}