package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"sort"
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

// VectorSearch 向量检索 Top-K（过滤 score<=0）
func VectorSearch(query []float64, items []struct {
	ID        string
	Embedding []float64
}, topK int) []VectorHit {
	hits := make([]VectorHit, 0, len(items))
	for _, it := range items {
		if len(it.Embedding) == 0 {
			continue
		}
		score := CosineSimilarity(query, it.Embedding)
		if score > 0 {
			hits = append(hits, VectorHit{ID: it.ID, Score: score})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if topK > 0 && len(hits) > topK {
		hits = hits[:topK]
	}
	return hits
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

// Embed 单条文本向量化
func (e *BGEEngine) Embed(text string) []float64 {
	vecs, err := e.embedBatchHTTP([]string{text})
	if err != nil {
		e.mu.Lock()
		e.available = false
		e.mu.Unlock()
		fmt.Printf("[Embedding] BGE 调用失败: %v\n", err)
		return nil
	}
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return nil
	}
	e.mu.Lock()
	e.dimension = len(vecs[0])
	e.available = true
	e.mu.Unlock()
	return vecs[0]
}

// EmbedBatch 批量向量化
func (e *BGEEngine) EmbedBatch(texts []string) [][]float64 {
	if len(texts) == 0 {
		return [][]float64{}
	}

	// 分批调用（每批最多 32 条）
	const batchSize = 32
	out := make([][]float64, 0, len(texts))

	for i := 0; i < len(texts); i += batchSize {
		end := i + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch := texts[i:end]
		vecs, err := e.embedBatchHTTP(batch)
		if err != nil {
			e.mu.Lock()
			e.available = false
			e.mu.Unlock()
			fmt.Printf("[Embedding] BGE 批量调用失败 (batch %d-%d): %v\n", i, end, err)
			for range batch {
				out = append(out, nil)
			}
			continue
		}
		for _, v := range vecs {
			if len(v) > 0 {
				e.mu.Lock()
				e.dimension = len(v)
				e.available = true
				e.mu.Unlock()
			}
			out = append(out, v)
		}
	}

	return out
}

// embedBatchHTTP 调用 BGE 服务批量向量化
func (e *BGEEngine) embedBatchHTTP(texts []string) ([][]float64, error) {
	if len(texts) == 0 {
		return [][]float64{}, nil
	}

	// 截断过长文本（BGE 最大 512 tokens，粗略按字符截断）
	truncated := make([]string, len(texts))
	for i, t := range texts {
		if len(t) > 2000 {
			t = t[:2000]
		}
		truncated[i] = t
	}

	e.mu.RLock()
	endpoint := e.endpoint
	model := e.model
	apiKey := e.apiKey
	e.mu.RUnlock()

	reqBody := embeddingRequest{Model: model, Input: truncated}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest("POST", endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := e.client.Do(req)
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

// checkHealth 检测 BGE embedding 服务连通性，返回 (是否可用, 描述信息)
func (e *BGEEngine) checkHealth() (bool, string) {
	// 尝试调用 Embed 一个简单测试文本
	vec := e.Embed("ping")
	if vec != nil && len(vec) > 0 {
		dim := e.Dimension()
		return true, fmt.Sprintf("BGE 服务可用 (endpoint=%s, model=%s, dimension=%d)", e.endpoint, e.model, dim)
	}
	return false, fmt.Sprintf("无法连接 BGE 服务 (endpoint=%s, model=%s)", e.endpoint, e.model)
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