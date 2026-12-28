package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ======================== 向量操作 ========================

// CosineSimilarity 余弦相似度
func CosineSimilarity(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

// VectorHit 向量检索命中
type VectorHit struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
}

// ======================== BGE 向量引擎（HTTP 调用） ========================

// BGEEngine 通过 OpenAI 兼容的 /v1/embeddings 接口调用 BGE 向量模型。
type BGEEngine struct {
	mu        sync.RWMutex
	dimension int
	endpoint  string
	model     string
	apiKey    string
	client    *http.Client
	available bool // 最近一次调用是否成功
	lastFail  time.Time // 最近一次调用失败时间（用于失败熔断）
}

const (
	// embedQueryTimeout 单条 query 向量化超时（searchMemory 的 queryVector 走这里）。
	// 服务不可用时能快速失败并降级为纯关键词检索，不再卡住整个搜索。
	embedQueryTimeout = 8 * time.Second

	// embedBatchTimeout 单批批量向量化超时。
	embedBatchTimeout = 30 * time.Second

	// embedMaxBatch 批量向量化单批最大条数上限。
	// 硬性要求：临时向量化 / 批量向量化必须分批，单批恒不超过 100 条，
	// 防止一次性把大批文本 padding 到最长序列后推理导致内存暴涨。
	embedMaxBatch = 100

	// embedFailCooldown 失败熔断冷却时间：失败后这段时间内不再尝试 HTTP，直接降级。
	embedFailCooldown = 30 * time.Second
)

// inCooldown 是否处于失败熔断期。
func (e *BGEEngine) inCooldown() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return !e.lastFail.IsZero() && time.Since(e.lastFail) < embedFailCooldown
}

// markFailure 记录一次失败（进入熔断期）。
func (e *BGEEngine) markFailure() {
	e.mu.Lock()
	e.available = false
	e.lastFail = time.Now()
	e.mu.Unlock()
}

// markSuccess 记录一次成功（清除熔断并更新维度）。
func (e *BGEEngine) markSuccess(dim int) {
	e.mu.Lock()
	if dim > 0 {
		e.dimension = dim
	}
	e.available = true
	e.lastFail = time.Time{}
	e.mu.Unlock()
}

// NewBGEEngine 创建 BGE 引擎（从数据库配置读取，没有则回退环境变量）
func NewBGEEngine(endpoint, model, apiKey string) *BGEEngine {
	if endpoint == "" {
		endpoint = GetConfigValueString("bge_endpoint", "")
	}
	if endpoint == "" {
		endpoint = os.Getenv("BGE_ENDPOINT")
	}
	if endpoint == "" {
		endpoint = "http://localhost:8090/v1/embeddings"
	}
	if model == "" {
		model = GetConfigValueString("bge_model", "")
	}
	if model == "" {
		model = os.Getenv("BGE_MODEL")
	}
	// 仅当使用内置本地服务时才回退默认模型名，外部 endpoint 不强制
	if model == "" && endpoint == "http://localhost:8090/v1/embeddings" {
		model = "multilingual-e5-small"
	}
	if apiKey == "" {
		apiKey = GetConfigValueString("bge_api_key", "")
	}
	if apiKey == "" {
		apiKey = os.Getenv("BGE_API_KEY")
	}
	return &BGEEngine{
		dimension: 0,
		endpoint:  endpoint,
		model:     model,
		apiKey:    apiKey,
		client:    &http.Client{Timeout: 60 * time.Second},
	}
}

// Name 引擎名称
func (e *BGEEngine) Name() string { return "BGE" }

// Dimension 向量维度（首次成功调用后确定）
func (e *BGEEngine) Dimension() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.dimension
}

// Built 是否已就绪（BGE 无需构建词汇表，始终返回 true）
func (e *BGEEngine) Built() bool { return true }

// Fit BGE 无需构建词汇表，空操作（保留以兼容调用方）
func (e *BGEEngine) Fit(texts []string) {}

// SetEndpoint 运行时更新 endpoint（配置页保存后调用）
func (e *BGEEngine) SetEndpoint(endpoint string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.endpoint = endpoint
}

// SetModel 运行时更新模型名
func (e *BGEEngine) SetModel(model string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.model = model
}

// Available 最近一次调用是否成功
func (e *BGEEngine) Available() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.available
}

// embeddingRequest OpenAI 兼容请求体
type embeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

// embeddingResponse OpenAI 兼容响应体
type embeddingResponse struct {
	Data []struct {
		Embedding []float64 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Embed 单条文本向量化（query 场景，超时较短，且带失败熔断）
func (e *BGEEngine) Embed(text string) []float64 {
	if e.inCooldown() {
		return nil
	}
	vecs, err := e.embedBatchHTTP([]string{text}, embedQueryTimeout)
	if err != nil {
		e.markFailure()
		fmt.Printf("[Embedding] BGE 调用失败: %v\n", err)
		return nil
	}
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return nil
	}
	e.markSuccess(len(vecs[0]))
	return vecs[0]
}

// EmbedBatch 批量向量化
func (e *BGEEngine) EmbedBatch(texts []string) [][]float64 {
	if len(texts) == 0 {
		return [][]float64{}
	}

	// 熔断：Embedding 服务刚失败过，直接全部降级为 nil（避免每批都等一次超时）
	if e.inCooldown() {
		return make([][]float64, len(texts))
	}

	// 分批调用（单批最多 embedMaxBatch 条，恒不大于 100），单批独立超时。
	// 分批上限被硬性控制在 <=100，防止一次性把大批文本 padding 后推理拉爆内存。
	const batchSize = embedMaxBatch
	out := make([][]float64, 0, len(texts))

	for i := 0; i < len(texts); i += batchSize {
		end := i + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch := texts[i:end]
		vecs, err := e.embedBatchHTTP(batch, embedBatchTimeout)
		if err != nil {
			e.markFailure()
			fmt.Printf("[Embedding] BGE 批量调用失败 (batch %d-%d): %v\n", i, end, err)
			// 失败即中止后续批次：服务不可用时继续逐批等待毫无意义（每批都要等满超时）
			for range texts[len(out):] {
				out = append(out, nil)
			}
			return out
		}
		for _, v := range vecs {
			if len(v) > 0 {
				e.markSuccess(len(v))
			}
			out = append(out, v)
		}
	}

	return out
}

// embedBatchHTTP 调用 BGE 服务批量向量化
func (e *BGEEngine) embedBatchHTTP(texts []string, timeout time.Duration) ([][]float64, error) {
	if timeout <= 0 {
		timeout = embedBatchTimeout
	}
	if len(texts) == 0 {
		return [][]float64{}, nil
	}

	// 不再截断：完整文本交给向量化服务（若超出模型上限，由服务端显式报错）
	fullTexts := texts

	e.mu.RLock()
	endpoint := e.endpoint
	model := e.model
	apiKey := e.apiKey
	e.mu.RUnlock()

	reqBody := embeddingRequest{Model: model, Input: fullTexts}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := e.client.Do(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var parsed embeddingResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("解析 BGE 响应失败: %w", err)
	}
	if parsed.Error != nil {
		return nil, fmt.Errorf("BGE 服务返回错误: %s", parsed.Error.Message)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("BGE 服务 HTTP %d", resp.StatusCode)
	}

	// 按 index 排序还原顺序
	out := make([][]float64, len(texts))
	for _, d := range parsed.Data {
		if d.Index >= 0 && d.Index < len(out) {
			out[d.Index] = d.Embedding
		}
	}
	return out, nil
}

// CheckHealth 同步检测 BGE embedding 服务连通性，返回 (是否可用, 描述信息)。
// 与 checkHealth 的区别：本方法更新 available/dimension 状态，供本地服务启动完成后刷新引擎状态。
func (e *BGEEngine) CheckHealth() (bool, string) {
	vec := e.Embed("ping")
	if len(vec) > 0 {
		dim := e.Dimension()
		e.mu.RLock()
		endpoint, model := e.endpoint, e.model
		e.mu.RUnlock()
		return true, fmt.Sprintf("BGE 服务可用 (endpoint=%s, model=%s, dimension=%d)", endpoint, model, dim)
	}
	e.mu.RLock()
	endpoint, model := e.endpoint, e.model
	e.mu.RUnlock()
	return false, fmt.Sprintf("无法连接 BGE 服务 (endpoint=%s, model=%s)", endpoint, model)
}

// checkHealth 检测 BGE embedding 服务连通性，返回 (是否可用, 描述信息)
func (e *BGEEngine) checkHealth() (bool, string) {
	return e.CheckHealth()
}

// ======================== 引擎单例 ========================

var (
	engineOnce sync.Once
	engine     *BGEEngine
)

// GetEmbeddingEngine 获取主向量引擎（中文模型）
func GetEmbeddingEngine() *BGEEngine {
	engineOnce.Do(func() {
		engine = NewBGEEngine("", "", "")
		logEmbeddingStartup(engine)
	})
	return engine
}

// logEmbeddingStartup 打印 Embedding 引擎启动信息并做连通性检测
func logEmbeddingStartup(e *BGEEngine) {
	fmt.Printf("[Embedding] 引擎已初始化: endpoint=%s, model=%s\n", e.endpoint, e.model)

	// 异步做连通性检测，避免阻塞启动流程
	go func() {
		ok, msg := e.checkHealth()
		if ok {
			fmt.Printf("[Embedding] 连通性检测成功: %s\n", msg)
		} else {
			fmt.Printf("[Embedding] 连通性检测失败: %s\n", msg)
			fmt.Printf("[Embedding]   提示: 请确保 Embedding 服务已启动，或在设置页配置远程 endpoint\n")
		}
	}()
}

// ReloadEmbeddingConfig 重新加载 Embedding 配置（配置页保存后调用）
func ReloadEmbeddingConfig() {
	e := GetEmbeddingEngine()
	endpoint := GetConfigValueString("bge_endpoint", "")
	if endpoint == "" {
		endpoint = os.Getenv("BGE_ENDPOINT")
		if endpoint == "" {
			endpoint = "http://localhost:8090/v1/embeddings"
		}
	}
	model := GetConfigValueString("bge_model", "")
	if model == "" {
		model = os.Getenv("BGE_MODEL")
		if model == "" && endpoint == "http://localhost:8090/v1/embeddings" {
			model = "multilingual-e5-small"
		}
	}
	apiKey := GetConfigValueString("bge_api_key", "")
	if apiKey == "" {
		apiKey = os.Getenv("BGE_API_KEY")
	}
	e.SetEndpoint(endpoint)
	e.SetModel(model)
	e.mu.Lock()
	e.apiKey = apiKey
	e.mu.Unlock()
}

// IsAIEmbedding 当前是否为 AI 向量模式（BGE 恒为 true）
func IsAIEmbedding() bool { return true }

// IsCJK 判断是否为中日韩字符
func IsCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r)
}

// 保留 strings 引用（避免未使用告警，供未来扩展）
var _ = strings.TrimSpace