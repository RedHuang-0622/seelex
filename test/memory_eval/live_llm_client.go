package memoryeval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
)

// LiveEvalConfig 描述由环境变量控制的真 API 端到端评测配置。
// 绝不读取任何本地 accounts.yaml，所有凭据仅经环境变量注入。
type LiveEvalConfig struct {
	Enabled      bool
	APIKey       string
	BaseURL      string
	Model        string
	JudgeModel   string
	Dataset      string // "locomo", "longmemeval", "all"
	MaxSamples   int    // LoCoMo 最大对话数（默认 1，设为 0 表示全部 10 组）
	MaxQA        int    // 每个数据集最多评测 QA 数（默认 40，设为 0 表示全量）
	MaxSessions  int    // 每个样本最多导入 session 数（0 表示全部）
	CacheDir     string // 官方 JSON 本地缓存目录（默认 os.TempDir()/seelex-memory-eval-cache）
	Timeout      time.Duration
	ProviderName string
}

// LoadLiveEvalConfigFromEnv 从环境变量加载评测配置。
// 只有显式设置 SEELEX_EVAL_LIVE=1/true 时 Enabled 才为 true。
func LoadLiveEvalConfigFromEnv() LiveEvalConfig {
	enabled := parseEnvBool(os.Getenv("SEELEX_EVAL_LIVE"))
	apiKey := strings.TrimSpace(os.Getenv("SEELEX_EVAL_API_KEY"))
	baseURL := strings.TrimSpace(os.Getenv("SEELEX_EVAL_BASE_URL"))
	model := strings.TrimSpace(os.Getenv("SEELEX_EVAL_MODEL"))
	judgeModel := strings.TrimSpace(os.Getenv("SEELEX_EVAL_JUDGE_MODEL"))
	provider := "custom"

	if apiKey == "" {
		if k := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); k != "" {
			apiKey = k
			provider = "openai"
			if baseURL == "" {
				baseURL = strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
			}
			if baseURL == "" {
				baseURL = "https://api.openai.com/v1"
			}
			if model == "" {
				model = "gpt-4o-mini"
			}
		} else if k := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY")); k != "" {
			apiKey = k
			provider = "deepseek"
			if baseURL == "" {
				baseURL = "https://api.deepseek.com/v1"
			}
			if model == "" {
				model = "deepseek-chat"
			}
		}
	}
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if model == "" {
		model = "gpt-4o-mini"
	}
	if judgeModel == "" {
		judgeModel = model
	}

	dataset := strings.ToLower(strings.TrimSpace(os.Getenv("SEELEX_EVAL_DATASET")))
	if dataset == "" {
		dataset = "all"
	}
	maxSamples := parseEnvInt("SEELEX_EVAL_MAX_SAMPLES", 1)
	maxQA := parseEnvInt("SEELEX_EVAL_MAX_QA", 30)
	maxSessions := parseEnvInt("SEELEX_EVAL_MAX_SESSIONS", 0)
	cacheDir := strings.TrimSpace(os.Getenv("SEELEX_EVAL_CACHE_DIR"))
	if cacheDir == "" {
		cacheDir = os.TempDir() + string(os.PathSeparator) + "seelex-memory-eval-cache"
	}

	return LiveEvalConfig{
		Enabled:      enabled,
		APIKey:       apiKey,
		BaseURL:      baseURL,
		Model:        model,
		JudgeModel:   judgeModel,
		Dataset:      dataset,
		MaxSamples:   maxSamples,
		MaxQA:        maxQA,
		MaxSessions:  maxSessions,
		CacheDir:     cacheDir,
		Timeout:      90 * time.Second,
		ProviderName: provider,
	}
}

func parseEnvBool(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "1" || s == "true" || s == "yes" || s == "on"
}

func parseEnvInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return def
	}
	return n
}

// ChatMessage 是 OpenAI-compatible chat completions 消息结构。
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatUsage 记录单次 LLM 调用的 token 消耗与热缓存命中情况。
type ChatUsage struct {
	PromptTokens     int
	CachedTokens     int
	CompletionTokens int
	Latency          time.Duration
}

// LiveLLMClient 是零外部依赖的 OpenAI-compatible 客户端，
// 同时实现 consolidate.WarmReplayPort 以直接驱动真实 Consolidator。
type LiveLLMClient struct {
	cfg    LiveEvalConfig
	client *http.Client

	mu                 sync.Mutex
	totalCalls         int
	totalPromptTokens  int
	totalCachedTokens  int
	totalOutputTokens  int
	consolidateCalls   int
	consolidateCached  int
	consolidatePrompt  int
	answerCalls        int
	answerPromptTokens int
	judgeCalls         int
}

// NewLiveLLMClient 构造真 API 评测客户端。
func NewLiveLLMClient(cfg LiveEvalConfig) (*LiveLLMClient, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("live eval API key is empty (set SEELEX_EVAL_API_KEY, OPENAI_API_KEY, or DEEPSEEK_API_KEY)")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	return &LiveLLMClient{
		cfg:    cfg,
		client: &http.Client{Timeout: timeout},
	}, nil
}

// LLMUsageSnapshot 汇总整个评测过程中的 token 与缓存统计。
type LLMUsageSnapshot struct {
	TotalCalls         int     `json:"total_calls"`
	TotalPromptTokens  int     `json:"total_prompt_tokens"`
	TotalCachedTokens  int     `json:"total_cached_tokens"`
	TotalOutputTokens  int     `json:"total_output_tokens"`
	ConsolidateCalls   int     `json:"consolidate_calls"`
	ConsolidatePrompt  int     `json:"consolidate_prompt_tokens"`
	ConsolidateCached  int     `json:"consolidate_cached_tokens"`
	AnswerCalls        int     `json:"answer_calls"`
	AnswerPromptTokens int     `json:"answer_prompt_tokens"`
	JudgeCalls         int     `json:"judge_calls"`
	OverallCacheRatio  float64 `json:"overall_cache_ratio"`
}

// UsageSnapshot 返回当前累计统计快照。
func (c *LiveLLMClient) UsageSnapshot() LLMUsageSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	ratio := 0.0
	if c.totalPromptTokens > 0 {
		ratio = float64(c.totalCachedTokens) / float64(c.totalPromptTokens)
	}
	return LLMUsageSnapshot{
		TotalCalls:         c.totalCalls,
		TotalPromptTokens:  c.totalPromptTokens,
		TotalCachedTokens:  c.totalCachedTokens,
		TotalOutputTokens:  c.totalOutputTokens,
		ConsolidateCalls:   c.consolidateCalls,
		ConsolidatePrompt:  c.consolidatePrompt,
		ConsolidateCached:  c.consolidateCached,
		AnswerCalls:        c.answerCalls,
		AnswerPromptTokens: c.answerPromptTokens,
		JudgeCalls:         c.judgeCalls,
		OverallCacheRatio:  ratio,
	}
}

type chatCompletionReq struct {
	Model          string          `json:"model"`
	Messages       []ChatMessage   `json:"messages"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatCompletionResp struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptCacheHitToken int `json:"prompt_cache_hit_tokens"` // DeepSeek / compatible
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"` // OpenAI
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// Chat 执行一次 chat/completions 调用（含 429/5xx 指数退避重试）。
func (c *LiveLLMClient) Chat(ctx context.Context, model string, msgs []ChatMessage, maxTokens int, jsonMode bool, roleTag string) (string, ChatUsage, error) {
	if model == "" {
		model = c.cfg.Model
	}
	reqBody := chatCompletionReq{
		Model:       model,
		Messages:    msgs,
		Temperature: 0,
		MaxTokens:   maxTokens,
	}
	if jsonMode {
		reqBody.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", ChatUsage{}, err
	}

	endpoint := c.cfg.BaseURL + "/chat/completions"
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(1<<uint(attempt-1)) * 1500 * time.Millisecond
			select {
			case <-ctx.Done():
				return "", ChatUsage{}, ctx.Err()
			case <-time.After(backoff):
			}
		}

		start := time.Now()
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return "", ChatUsage{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)

		resp, err := c.client.Do(httpReq)
		if err != nil {
			lastErr = err
			continue
		}
		raw, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		latency := time.Since(start)
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("http %d: %s", resp.StatusCode, truncateForLog(string(raw), 240))
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", ChatUsage{Latency: latency}, fmt.Errorf("http %d: %s", resp.StatusCode, truncateForLog(string(raw), 320))
		}

		var parsed chatCompletionResp
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return "", ChatUsage{Latency: latency}, fmt.Errorf("decode response: %w (body=%s)", err, truncateForLog(string(raw), 240))
		}
		if parsed.Error != nil && parsed.Error.Message != "" {
			return "", ChatUsage{Latency: latency}, fmt.Errorf("api error: %s", parsed.Error.Message)
		}
		if len(parsed.Choices) == 0 {
			return "", ChatUsage{Latency: latency}, errors.New("empty choices in chat completion response")
		}

		cached := parsed.Usage.PromptCacheHitToken
		if parsed.Usage.PromptTokensDetails != nil && parsed.Usage.PromptTokensDetails.CachedTokens > cached {
			cached = parsed.Usage.PromptTokensDetails.CachedTokens
		}
		usage := ChatUsage{
			PromptTokens:     parsed.Usage.PromptTokens,
			CachedTokens:     cached,
			CompletionTokens: parsed.Usage.CompletionTokens,
			Latency:          latency,
		}
		c.recordUsage(roleTag, usage)
		return strings.TrimSpace(parsed.Choices[0].Message.Content), usage, nil
	}
	return "", ChatUsage{}, fmt.Errorf("chat completion failed after retries: %w", lastErr)
}

func (c *LiveLLMClient) recordUsage(roleTag string, u ChatUsage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.totalCalls++
	c.totalPromptTokens += u.PromptTokens
	c.totalCachedTokens += u.CachedTokens
	c.totalOutputTokens += u.CompletionTokens
	switch roleTag {
	case "consolidate":
		c.consolidateCalls++
		c.consolidatePrompt += u.PromptTokens
		c.consolidateCached += u.CachedTokens
	case "answer":
		c.answerCalls++
		c.answerPromptTokens += u.PromptTokens
	case "judge":
		c.judgeCalls++
	}
}

// Replay 实现 consolidate.WarmReplayPort，将 Consolidator 的提取请求转发至真实 LLM。
func (c *LiveLLMClient) Replay(ctx context.Context, req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 2048
	}
	msgs := []ChatMessage{
		{Role: "system", Content: req.SystemPrompt},
		{Role: "user", Content: req.UserPrompt},
	}
	text, usage, err := c.Chat(ctx, c.cfg.Model, msgs, maxTokens, true, "consolidate")
	if err != nil {
		return consolidate.WarmReplayResponse{}, err
	}
	return consolidate.WarmReplayResponse{
		Text:         text,
		InputTokens:  usage.PromptTokens,
		OutputTokens: usage.CompletionTokens,
		WarmCacheHit: usage.CachedTokens > 0,
	}, nil
}

func truncateForLog(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

var _ consolidate.WarmReplayPort = (*LiveLLMClient)(nil)
