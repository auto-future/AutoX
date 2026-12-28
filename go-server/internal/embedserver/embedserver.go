// Package embedserver 负责 AutoX 内置本地 Embedding HTTP 服务的生命周期管理。
//
// 该能力属于后端公共能力：服务端模式和桌面端模式都通过这里启动/停止，
// 避免桌面端各自维护一套 embedding 启动逻辑。
package embedserver

import (
	"bytes"
	"fmt"
	"io/fs"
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
	minONNXModelSize = 8 * 1024 * 1024 // 内置轻量级 ONNX；低于 8MB 可判定为模型文件缺失或损坏
)

var (
	mu                sync.Mutex
	process           *exec.Cmd
	starting          bool
	modelReady        = false
	embeddedFS        fs.FS
	embeddedModelRoot = "embed/embedding"
)

type modelFile struct {
	localPath string
}

var builtinModelFiles = []modelFile{
	{localPath: "tokenizer.json"},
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

// ConfigureEmbeddedAssets 注册桌面端内嵌的 ONNX embedding 模型资源。
// 传入的 fs.FS 应包含 <root>/multilingual-e5-small/... 目录结构。
func ConfigureEmbeddedAssets(fsys fs.FS, root string) {
	mu.Lock()
	defer mu.Unlock()
	embeddedFS = fsys
	if strings.TrimSpace(root) != "" {
		embeddedModelRoot = strings.Trim(filepath.ToSlash(root), "/")
	}
}

// ensureEmbeddedModel 如果本地模型尚未落盘，则从 exe 内置资源释放到数据目录。
func ensureEmbeddedModel() {
	if IsBuiltinModelDownloaded() {
		return
	}
	if embeddedFS == nil {
		return
	}

	root := strings.Trim(filepath.ToSlash(embeddedModelRoot), "/")
	for _, mf := range builtinModelFiles {
		src := pathJoinSlash(root, defaultModel, filepath.ToSlash(mf.localPath))
		data, err := fs.ReadFile(embeddedFS, src)
		if err != nil {
			log.Printf("[Embedding] 内置资源缺失 %s: %v", src, err)
			return
		}
		if len(data) == 0 {
			log.Printf("[Embedding] 内置资源为空 %s", src)
			return
		}
	}

	modelDir := filepath.Join(config.BGEModelsDir(), defaultModel)
	for _, mf := range builtinModelFiles {
		src := pathJoinSlash(root, defaultModel, filepath.ToSlash(mf.localPath))
		dst := filepath.Join(modelDir, mf.localPath)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			log.Printf("[Embedding] 创建内置模型目录失败 %s: %v", filepath.Dir(dst), err)
			return
		}
		if info, err := os.Stat(dst); err == nil && info.Size() > 0 {
			if mf.localPath != filepath.Join("onnx", "model.onnx") || info.Size() >= minONNXModelSize {
				continue
			}
		}
		data, err := fs.ReadFile(embeddedFS, src)
		if err != nil {
			log.Printf("[Embedding] 读取内置资源失败 %s: %v", src, err)
			return
		}
		tmp := dst + ".embedded.tmp"
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			log.Printf("[Embedding] 写入内置资源失败 %s: %v", dst, err)
			return
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			log.Printf("[Embedding] 替换内置资源失败 %s: %v", dst, err)
			return
		}
	}
	log.Printf("[Embedding] 已从 exe 内置资源释放 ONNX 模型到 %s", modelDir)
}

func pathJoinSlash(parts ...string) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(filepath.ToSlash(p), "/")
		if p != "" && p != "." {
			clean = append(clean, p)
		}
	}
	return strings.Join(clean, "/")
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

	ensureEmbeddedModel()
	if !IsBuiltinModelDownloaded() {
		log.Printf("[Embedding] 内置 ONNX 模型 %s 不可用，跳过本地服务启动", defaultModel)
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
		installCmd := newHiddenPythonCommand(pythonBin, "-m", "pip", "install",
			"--quiet", "--disable-pip-version-check",
			"numpy", "onnxruntime", "uvicorn", "fastapi", "pydantic", "tokenizers")
		var installOutput bytes.Buffer
		installCmd.Stdout = &installOutput
		installCmd.Stderr = &installOutput
		if e := installCmd.Run(); e != nil {
			if detail := strings.TrimSpace(installOutput.String()); detail != "" {
				log.Printf("[Embedding] 安装 Python 依赖失败: %v（embedding 服务不可用）: %s", e, detail)
			} else {
				log.Printf("[Embedding] 安装 Python 依赖失败: %v（embedding 服务不可用）", e)
			}
			return
		}
		log.Printf("[Embedding] Python 依赖安装完成")
	}

	cmd := newHiddenPythonCommand(pythonBin, scriptPath)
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
		log.Printf("[Embedding] Embedding 引擎暂不可用: %s，将在首次调用时自动重试", msg)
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
		config.EmbeddingDir(),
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

	dir := config.EmbeddingDir()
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

// newHiddenPythonCommand 创建不会在桌面版弹出控制台黑窗口的 Python 子进程命令。
func newHiddenPythonCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	proc.HideWindow(cmd)
	return cmd
}

func findPython() string {
	for _, name := range []string{"python", "python3", "py"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		versionCmd := newHiddenPythonCommand(path, "--version")
		out, e := versionCmd.Output()
		if e == nil && strings.Contains(string(out), "Python 3.") {
			return path
		}
	}
	return ""
}

func checkPythonDeps(pythonBin string) bool {
	cmd := newHiddenPythonCommand(pythonBin, "-c", "import numpy, onnxruntime, fastapi, uvicorn, pydantic, tokenizers")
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

MODELS_DIR = os.environ.get("EMBEDDING_MODELS_DIR", os.environ.get("BGE_MODELS_DIR", ""))
MODEL_NAME = os.environ.get("EMBEDDING_MODEL_NAME", os.environ.get("BGE_MODEL_NAME", "multilingual-e5-small"))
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

    # 分批：单批最多 100 条，防止一次性把大批文本 padding 后推理拉爆内存
    MAX_BATCH = 100
    all_vectors = []
    total = len(texts)
    for start in range(0, total, MAX_BATCH):
        batch = texts[start:start + MAX_BATCH]
        input_ids, attention_mask, token_type_ids = encode_texts(batch)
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
        all_vectors.append(vectors)

    if all_vectors:
        vectors = np.concatenate(all_vectors, axis=0)
    else:
        vectors = np.zeros((0, 1), dtype=np.float32)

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