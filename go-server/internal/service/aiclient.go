// Package service 提供业务服务层实现。
package service

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/AutoX/go-server/internal/db"
)

// ======================== AI 配置 ========================

// AIConfig AI 提供商配置
type AIConfig struct {
	APIKey string
	APIURL string
	Model  string
	// InputPrice / OutputPrice 模型单价（每百万 token，可选；0 表示未配置、不计费）
	InputPrice  float64
	OutputPrice float64
}

// ModelPrice 模型计价（每百万 token 单价）
type ModelPrice struct {
	InputPerM  float64 `json:"inputPerM"`
	OutputPerM float64 `json:"outputPerM"`
}

// IsZero 未配置价格（或两者皆为 0）时返回 true，表示不做费用计算。
func (p ModelPrice) IsZero() bool {
	return p.InputPerM <= 0 && p.OutputPerM <= 0
}

// GetAIConfig 从数据库读取激活的 AI 提供商配置，失败时回退到环境变量。
func GetAIConfig() AIConfig {
	if d, err := db.Get(); err == nil {
		activeID := GetConfigValueString("ai_active_provider_id", "")
		var row *providerRow
		if activeID != "" {
			row = scanProviderRow(d, `SELECT api_key, api_url, model, COALESCE(input_price,0), COALESCE(output_price,0) FROM ai_providers WHERE id = ?`, activeID)
		}
		if row == nil {
			row = scanProviderRow(d, `SELECT api_key, api_url, model, COALESCE(input_price,0), COALESCE(output_price,0) FROM ai_providers ORDER BY sort_order LIMIT 1`)
		}
		if row != nil && row.k != "" {
			apiURL, model := row.u, row.m
			if apiURL == "" {
				apiURL = "https://api.openai.com/v1"
			}
			if model == "" {
				model = "gpt-4o"
			}
			return AIConfig{APIKey: row.k, APIURL: apiURL, Model: model, InputPrice: row.inP, OutputPrice: row.outP}
		}
	}
	apiURL := os.Getenv("OPENAI_API_BASE")
	if apiURL == "" {
		apiURL = "https://api.openai.com/v1"
	}
	model := os.Getenv("OPENAI_MODEL")
	if model == "" {
		model = "gpt-4o"
	}
	return AIConfig{APIKey: os.Getenv("OPENAI_API_KEY"), APIURL: apiURL, Model: model}
}

// providerRow 单条 ai_providers 记录的运行时读取结果（含计价）。
type providerRow struct {
	k, u, m   string
	inP, outP float64
}

// scanProviderRow 执行查询并读取一行 provider 配置，失败返回 nil。
func scanProviderRow(d *sql.DB, q string, args ...any) *providerRow {
	var r providerRow
	if err := d.QueryRow(q, args...).Scan(&r.k, &r.u, &r.m, &r.inP, &r.outP); err != nil {
		return nil
	}
	return &r
}

// GetModelPrice 返回当前激活模型的计价（每百万 token 单价）。
// 未配置价格时返回零值（IsZero() == true），调用方据此跳过费用计算。
func GetModelPrice() ModelPrice {
	cfg := GetAIConfig()
	return ModelPrice{InputPerM: cfg.InputPrice, OutputPerM: cfg.OutputPrice}
}

// GetConfigValueString 读取 config 表中的字符串值
func GetConfigValueString(key, def string) string {
	d, err := db.Get()
	if err != nil {
		return def
	}
	var raw string
	if err := d.QueryRow(`SELECT value FROM config WHERE key = ?`, key).Scan(&raw); err != nil {
		return def
	}
	var s string
	if err := json.Unmarshal([]byte(raw), &s); err == nil {
		return s
	}
	return def
}

// GetConfigValueBool 读取 config 表中的布尔值
func GetConfigValueBool(key string, def bool) bool {
	d, err := db.Get()
	if err != nil {
		return def
	}
	var raw string
	if err := d.QueryRow(`SELECT value FROM config WHERE key = ?`, key).Scan(&raw); err != nil {
		return def
	}
	var b bool
	if err := json.Unmarshal([]byte(raw), &b); err == nil {
		return b
	}
	return def
}

// SetConfigValue 写入 config 表
func SetConfigValue(key string, value any) error {
	d, err := db.Get()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = d.Exec(`INSERT INTO config (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, string(raw), time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	return err
}

// ======================== URL 规范化 ========================

// NormalizeBaseURL 规范化 API 地址：自动补全 /v1
func NormalizeBaseURL(url string) string {
	trimmed := strings.TrimRight(url, "/")
	if strings.HasSuffix(trimmed, "/v1") {
		return trimmed
	}
	if strings.HasSuffix(trimmed, "/chat/completions") {
		return strings.TrimSuffix(trimmed, "/chat/completions") + "/v1"
	}
	return trimmed + "/v1"
}

// ======================== 消息与工具类型 ========================

// ChatMessage 对话消息（content 可为 string 或多模态数组）
type ChatMessage struct {
	Role       string     `json:"role"`
	Content    any        `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolCall 模型返回的工具调用
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

// FunctionCall 函数调用内容
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolSpec OpenAI function calling 工具定义
type ToolSpec struct {
	Type     string      `json:"type"`
	Function FunctionDef `json:"function"`
}

// FunctionDef 函数定义
type FunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Usage token 用量
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// Cost 本次用量折算的费用（按模型单价计算）。
	// 仅在后端算过费用的地方（任务账本累加 / done 事件下发）有值；
	// 模型未配置单价时恒为 0，前端据此决定是否展示金额。
	Cost float64 `json:"cost,omitempty"`
}

// ChatResponse 非流式响应
type ChatResponse struct {
	Content string
	Usage   *Usage
}

// ======================== HTTP 客户端 ========================

// LLMClient 大模型 HTTP 客户端（纯 HTTP，不依赖 SDK）
type LLMClient struct {
	APIKey  string
	BaseURL string
	Model   string
	HTTP    *http.Client
}

// NewLLMClient 创建客户端
func NewLLMClient(cfg AIConfig) *LLMClient {
	return &LLMClient{
		APIKey:  cfg.APIKey,
		BaseURL: NormalizeBaseURL(cfg.APIURL),
		Model:   cfg.Model,
		HTTP:    &http.Client{Timeout: 10 * time.Minute},
	}
}

// buildThinkingParams 构建禁用深度思考模式的额外参数
func buildThinkingParams(model string) map[string]any {
	lower := strings.ToLower(model)
	params := map[string]any{
		"enable_thinking":  false,
		"reasoning_effort": "none",
		"thinking":        map[string]any{"type": "disabled"},
	}
	if strings.Contains(lower, "qwen") || strings.Contains(lower, "deepseek") {
		params["chat_template_kwargs"] = map[string]any{"enable_thinking": false}
	}
	return params
}

// APIError 大模型接口错误
type APIError struct {
	Status  int
	Message string
	Body    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("LLM API 错误 (HTTP %d): %s", e.Status, e.Message)
}

// isRetryable 判断错误是否可重试
func isRetryable(err error) bool {
	// context 取消 / 超时：不可恢复，不重试
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case 429, 502, 503, 504, 529:
			return true
		}
		return false
	}
	// 网络类错误可重试
	return true
}

// WithRetry 带重试执行（429/5xx/连接错误）
func WithRetry(label string, fn func() error) error {
	delays := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}
	var lastErr error
	for attempt := 0; attempt <= len(delays); attempt++ {
		lastErr = fn()
		if lastErr == nil {
			return nil
		}
		if !isRetryable(lastErr) || attempt >= len(delays) {
			return lastErr
		}
		fmt.Printf("[LLM] ↻ %s 重试 %d/%d: %v\n", label, attempt+1, len(delays), lastErr)
		time.Sleep(delays[attempt])
	}
	return lastErr
}

// Chat 非流式对话
func (c *LLMClient) Chat(ctx context.Context, messages []ChatMessage) (*ChatResponse, error) {
	return c.chatWithLimit(ctx, messages, 32768)
}

// ChatWithMaxTokens 非流式对话，可自定义 max_tokens（用于只需极短输出的判定类调用）。
func (c *LLMClient) ChatWithMaxTokens(ctx context.Context, messages []ChatMessage, maxTokens int) (*ChatResponse, error) {
	if maxTokens <= 0 {
		maxTokens = 32768
	}
	return c.chatWithLimit(ctx, messages, maxTokens)
}

// chatWithLimit 非流式对话的统一实现。
func (c *LLMClient) chatWithLimit(ctx context.Context, messages []ChatMessage, maxTokens int) (*ChatResponse, error) {
	body := map[string]any{
		"model":       c.Model,
		"messages":    messages,
		"temperature": 1.0,
		"top_p ":      0.95,
		"max_tokens":  maxTokens,
		"tool_choice": "none",
	}
	for k, v := range buildThinkingParams(c.Model) {
		body[k] = v
	}

	raw, err := c.post(ctx, body)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Choices []struct {
			Message struct {
				Content *string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *Usage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("解析响应失败: %w", err)
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("响应中没有 choices")
	}
	out := &ChatResponse{Usage: resp.Usage}
	if resp.Choices[0].Message.Content != nil {
		out.Content = *resp.Choices[0].Message.Content
	}
	return out, nil
}

// StreamChunk 流式响应块
type StreamChunk struct {
	Content      string
	FinishReason string
	Usage        *Usage
	Done         bool
}

// StreamOptions 流式对话可选参数
type StreamOptions struct {
	Temperature float64        // 温度，默认 0.3
	MaxTokens   int            // 最大 token，默认 32768
	ToolChoice  string         // tool_choice 值，如 "none"，默认不设置
	ExtraBody   map[string]any // 额外的请求体字段
}

// DefaultStreamOptions 返回默认流式选项
func DefaultStreamOptions() StreamOptions {
	return StreamOptions{
		Temperature: 0.3,
		MaxTokens:   32768,
	}
}

// ChatStream 流式对话，通过回调逐块返回（使用默认参数）
func (c *LLMClient) ChatStream(ctx context.Context, messages []ChatMessage, onChunk func(StreamChunk) error) error {
	return c.ChatStreamWithOptions(ctx, messages, DefaultStreamOptions(), onChunk)
}

// ChatStreamWithOptions 流式对话，支持自定义参数
func (c *LLMClient) ChatStreamWithOptions(ctx context.Context, messages []ChatMessage, opts StreamOptions, onChunk func(StreamChunk) error) error {
	body := map[string]any{
		"model":          c.Model,
		"messages":       messages,
		"temperature":    opts.Temperature,
		"max_tokens":     opts.MaxTokens,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if opts.ToolChoice != "" {
		body["tool_choice"] = opts.ToolChoice
	}
	for k, v := range buildThinkingParams(c.Model) {
		body[k] = v
	}
	for k, v := range opts.ExtraBody {
		body[k] = v
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &APIError{Status: resp.StatusCode, Message: extractErrorMessage(b), Body: string(b)}
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	// doneSent 记录是否已把「流结束」信号交给上层。
	//
	// 很多 OpenAI 兼容网关（代理、中转、部分自建服务）在流末尾不会发送
	// `data: [DONE]`，而是直接关闭连接。此时 scanner 正常退出；若不做兜底补发
	// Done，上层 agentLoop 的 chunk.Done 分支永远不执行：
	//   - 最后一个未闭合的 step 块不会被解析执行；
	//   - 本轮 assistant 消息不会被写回上下文，导致出现连续 user 消息，
	//     工具执行结果被上游网关丢弃（表现为「工具结果没返回给 LLM」）。
	doneSent := false
	defer func() {
		if !doneSent {
			_ = onChunk(StreamChunk{Done: true})
		}
	}()

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			doneSent = true
			return onChunk(StreamChunk{Done: true})
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *Usage `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		out := StreamChunk{Usage: chunk.Usage}
		if len(chunk.Choices) > 0 {
			out.Content = chunk.Choices[0].Delta.Content
			if chunk.Choices[0].FinishReason != nil {
				out.FinishReason = *chunk.Choices[0].FinishReason
			}
		}
		if out.Content == "" && out.Usage == nil && out.FinishReason == "" {
			continue
		}
		if err := onChunk(out); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// post 发送 JSON 请求并返回响应体
func (c *LLMClient) post(ctx context.Context, body map[string]any) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Status: resp.StatusCode, Message: extractErrorMessage(raw), Body: string(raw)}
	}
	return raw, nil
}

// extractErrorMessage 从错误响应中提取可读信息
func extractErrorMessage(raw []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &e); err == nil {
		if e.Error.Message != "" {
			return e.Error.Message
		}
		if e.Message != "" {
			return e.Message
		}
	}
	s := string(raw)
	return s
}