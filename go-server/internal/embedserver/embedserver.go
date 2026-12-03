// Package embedserver 负责 AutoX 内置本地 Embedding HTTP 服务的生命周期管理。
//
// 该能力属于后端公共能力：服务端模式和桌面端模式都通过这里启动/停止，
// 避免桌面端各自维护一套 embedding 启动逻辑。
package embedserver

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/proc"
	"github.com/AutoX/go-server/internal/service"
)

const (
	defaultModel     = "multilingual-e5-small"
	defaultEndpoint  = "http://localhost:8090/v1/embeddings"
	defaultPort      = 8090
	scriptName       = "embedding_server.py"
	minONNXModelSize = 50 * 1024 * 1024 // 完整 multilingual-e5-small ONNX 约 470MB；低于 50MB 基本可判定为下载不完整
)

var (
	mu         sync.Mutex
	process    *exec.Cmd
	starting   bool
	modelReady = false
)

type modelFile struct {
	localPath string
}

var builtinModelFiles = []modelFile{
	{localPath: "config.json"},
	{localPath: "tokenizer.json"},
	{localPath: "tokenizer_config.json"},
	{localPath: filepath.Join("onnx", "model.onnx")},
}

// IsBuiltinModelDownloaded 检查内置模型文件是否已经完整落盘。
func IsBuiltinModelDownloaded() bool {
	modelDir := filepath.Join(config.BGEModelsDir(), defaultModel)
	for _, mf := range builtinModelFiles {
		path := filepath.Join(modelDir, mf.localPath)
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 {
			return false
		}
		if mf.localPath == filepath.Join("onnx", "model.onnx") && info.Size() < minONNXModelSize {
			log.Printf("[Embedding] ONNX 模型文件大小异常: %d bytes，疑似下载不完整", info.Size())
			return false
		}
	}
	return true
}

// StartIfReady 在模型已下载且用户未配置远程 endpoint 时启动本地 Embedding 服务。
// 该方法可重复调用，且不阻塞调用方：实际启动、依赖安装、健康检查均在后台执行。
func StartIfReady() {
	mu.Lock()
	if process != nil && process.Process != nil || starting {
		mu.Unlock()
		return
	}
	starting = true
	mu.Unlock()

	go func() {
		defer func() {
			mu.Lock()
			starting = false
			mu.Unlock()
		}()
		startIfReady()
	}()
}

// startIfReady 执行实际的本地 Embedding 服务启动流程。
func startIfReady() {
	cfgEndpoint := service.GetConfigValueString("bge_endpoint", "")
	if cfgEndpoint != "" && cfgEndpoint != defaultEndpoint {
		log.Printf("[Embedding] 已配置远程 endpoint: %s，跳过本地服务", cfgEndpoint)
		return
	}

	if !IsBuiltinModelDownloaded() {
		log.Printf("[Embedding] 内置模型 %s 尚未下载完成或文件异常，跳过本地服务启动", defaultModel)
		return
	}

	scriptPath, modelsDir, err := prepareScript()
	if err != nil {
		log.Printf("[Embedding] 准备本地服务脚本失败: %v（不影响主功能）", err)
		return
	}

	pythonBin := findPython()
	if pythonBin == "" {
		log.Printf("[Embedding] 未找到 Python 3，本地 embedding 不可用。请安装 Python 3.9+ 并确保在 PATH 中")
		return
	}

	if !checkPythonDeps(pythonBin) {
		log.Printf("[Embedding] 正在安装 Python 依赖...")
		installCmd := exec.Command(pythonBin, "-m", "pip", "install",
			"--quiet", "--disable-pip-version-check",
			"numpy", "onnxruntime", "uvicorn", "fastapi", "pydantic", "tokenizers")
		installCmd.Stdout = os.Stdout
		installCmd.Stderr = os.Stderr
		if e := installCmd.Run(); e != nil {
			log.Printf("[Embedding] 安装 Python 依赖失败: %v（embedding 服务不可用）", e)
			return
		}
		log.Printf("[Embedding] Python 依赖安装完成")
	}

	cmd := exec.Command(pythonBin, scriptPath)
	cmd.Env = append(os.Environ(),
		"BGE_MODELS_DIR="+modelsDir,
		"BGE_MODEL_NAME="+defaultModel,
		"EMBEDDING_PORT="+fmt.Sprintf("%d", defaultPort),
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	proc.DetachBackground(cmd)

	if err := cmd.Start(); err != nil {
		log.Printf("[Embedding] 启动失败: %v", err)
		return
	}

	mu.Lock()
	process = cmd
	modelReady = false
	mu.Unlock()
	log.Printf("[Embedding] 本地服务已启动 (PID: %d, port: %d, script: %s)", cmd.Process.Pid, defaultPort, scriptPath)

	go func() {
		_ = cmd.Wait()
		mu.Lock()
		if process == cmd {
			process = nil
			modelReady = false
		}
		mu.Unlock()
		log.Printf("[Embedding] Python 进程已退出")
	}()

	if waitForReady(30 * time.Second) {
		mu.Lock()
		modelReady = true
		mu.Unlock()
	} else {
		return
	}

	if cfgEndpoint == "" {
		_ = service.SetConfigValue("bge_endpoint", defaultEndpoint)
		_ = service.SetConfigValue("bge_model", defaultModel)
	}
	service.ReloadEmbeddingConfig()

	engine := service.GetEmbeddingEngine()
	ok, msg := engine.CheckHealth()
	if ok {
		log.Printf("[Embedding] %s", msg)
	} else {
		log.Printf("[Embedding] BGE 引擎暂不可用: %s，将在首次调用时自动重试", msg)
	}
}

// Stop 停止本地 Embedding 子进程。
func Stop() {
	mu.Lock()
	cmd := process
	process = nil
	modelReady = false
	mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return
	}
	log.Printf("[Embedding] 正在停止 Python 进程 (PID: %d)...", cmd.Process.Pid)
	proc.KillTree(cmd.Process.Pid)
}

// Running 本地服务进程是否仍在运行。
func Running() bool {
	mu.Lock()
	defer mu.Unlock()
	return process != nil && process.Process != nil && modelReady
}

// prepareScript 优先复用已有 embedding_server.py，否则在模型目录生成内置脚本。
func prepareScript() (scriptPath string, modelsDir string, err error) {
	candidates := []string{
		config.BGEModelsDir(),
		config.AppDir,
		config.DataDir,
	}
	if exePath, e := os.Executable(); e == nil {
		candidates = append(candidates, filepath.Dir(exePath))
	}

	seen := make(map[string]bool)
	for _, dir := range candidates {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		script := filepath.Join(dir, scriptName)
		if info, e := os.Stat(script); e == nil && !info.IsDir() {
			content, readErr := os.ReadFile(script)
			isAutoXScript := readErr == nil && (strings.Contains(string(content), "AutoX Local Embedding") || strings.Contains(string(content), "from tokenizers import AutoTokenizer"))
			if isAutoXScript {
				// 旧 AutoX 脚本可能使用错误 API，直接覆盖为当前内置实现；用户自定义脚本保持不动。
				if e := os.WriteFile(script, []byte(builtinPythonServer), 0o644); e != nil {
					log.Printf("[Embedding] 更新本地服务脚本失败，继续尝试现有脚本: %v", e)
				}
			}
			return script, modelsDirFor(dir), nil
		}
	}

	dir := config.BGEModelsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	script := filepath.Join(dir, scriptName)
	if err := os.WriteFile(script, []byte(builtinPythonServer), 0o644); err != nil {
		return "", "", err
	}
	log.Printf("[Embedding] 已生成本地服务脚本: %s", script)
	return script, modelsDirFor(dir), nil
}

func modelsDirFor(dir string) string {
	models := filepath.Join(dir, "models")
	if info, err := os.Stat(models); err == nil && info.IsDir() {
		return models
	}
	return dir
}

func findPython() string {
	for _, name := range []string{"python", "python3", "py"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		out, e := exec.Command(path, "--version").Output()
		if e == nil && strings.Contains(string(out), "Python 3.") {
			return path
		}
	}
	return ""
}

func checkPythonDeps(pythonBin string) bool {
	cmd := exec.Command(pythonBin, "-c", "import numpy, onnxruntime, fastapi, uvicorn, pydantic, tokenizers")
	return cmd.Run() == nil
}

func waitForReady(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	url := fmt.Sprintf("http://localhost:%d/health", defaultPort)

	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				log.Printf("[Embedding] 服务就绪 %s", url)
				return true
			}
		}
		time.Sleep(time.Second)
	}
	log.Printf("[Embedding] 等待服务就绪超时 (%ds)", int(timeout.Seconds()))
	return false
}

const builtinPythonServer = `import os
import sys
import numpy as np
import onnxruntime as ort
import uvicorn
from fastapi import FastAPI
from pydantic import BaseModel
from typing import Any, Optional
from tokenizers import Tokenizer

MODELS_DIR = os.environ.get("BGE_MODELS_DIR", "")
MODEL_NAME = os.environ.get("BGE_MODEL_NAME", "multilingual-e5-small")
PORT = int(os.environ.get("EMBEDDING_PORT", "8090"))

MODEL_DIR = os.path.join(MODELS_DIR, MODEL_NAME)
if not os.path.isdir(MODEL_DIR):
    alt = os.path.join(MODELS_DIR, "models", MODEL_NAME)
    if os.path.isdir(alt):
        MODEL_DIR = alt

ONNX_PATH = os.path.join(MODEL_DIR, "onnx", "model.onnx")
TOKENIZER_PATH = os.path.join(MODEL_DIR, "tokenizer.json")
for required in (ONNX_PATH, TOKENIZER_PATH):
    if not os.path.isfile(required):
        print("[Embedding] model file not found: " + required, file=sys.stderr, flush=True)
        sys.exit(1)

print("[Embedding] loading tokenizer: " + TOKENIZER_PATH, file=sys.stderr, flush=True)
tokenizer = Tokenizer.from_file(TOKENIZER_PATH)
print("[Embedding] loading onnx model: " + ONNX_PATH, file=sys.stderr, flush=True)
session = ort.InferenceSession(ONNX_PATH, providers=["CPUExecutionProvider"])
input_names = {i.name for i in session.get_inputs()}

app = FastAPI(title="AutoX Local Embedding")

class EmbeddingRequest(BaseModel):
    model: Optional[str] = None
    input: Any = None

def encode_texts(texts):
    encodings = tokenizer.encode_batch(texts, add_special_tokens=True)
    max_len = max(len(e.ids) for e in encodings) if encodings else 0
    input_ids = np.zeros((len(encodings), max_len), dtype=np.int64)
    attention_mask = np.zeros((len(encodings), max_len), dtype=np.int64)
    token_type_ids = np.zeros((len(encodings), max_len), dtype=np.int64)
    for i, enc in enumerate(encodings):
        n = len(enc.ids)
        input_ids[i, :n] = enc.ids
        attention_mask[i, :n] = enc.attention_mask
        token_type_ids[i, :n] = enc.type_ids
    return input_ids, attention_mask, token_type_ids

@app.get("/health")
def health():
    return {"status": "ok", "model": MODEL_NAME}

@app.post("/v1/embeddings")
def embeddings(req: EmbeddingRequest):
    texts = req.input
    if isinstance(texts, str):
        texts = [texts]
    if not isinstance(texts, list):
        texts = [str(texts)]
    texts = [str(x) for x in texts]
    if not texts:
        return {"object": "list", "model": MODEL_NAME, "data": []}

    input_ids, attention_mask, token_type_ids = encode_texts(texts)
    values = {
        "input_ids": input_ids,
        "attention_mask": attention_mask,
        "token_type_ids": token_type_ids,
    }
    feeds = {name: values[name] for name in input_names if name in values}
    outputs = session.run(None, feeds)
    hidden = np.asarray(outputs[0])
    mask = np.asarray(attention_mask, dtype=np.float32)[:, :, None]
    summed = (hidden * mask).sum(axis=1)
    counts = np.clip(mask.sum(axis=1), 1e-9, None)
    vectors = summed / counts
    norms = np.linalg.norm(vectors, axis=1, keepdims=True)
    norms = np.clip(norms, 1e-9, None)
    vectors = vectors / norms

    data = []
    for index, vector in enumerate(vectors):
        data.append({
            "object": "embedding",
            "index": index,
            "embedding": vector.astype(np.float32).tolist(),
        })
    return {"object": "list", "model": MODEL_NAME, "data": data}

if __name__ == "__main__":
    print("[Embedding] serving on port " + str(PORT), file=sys.stderr, flush=True)
    uvicorn.run(app, host="127.0.0.1", port=PORT, log_level="warning")
`
