package memoryeval

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// LoCoMoOfficialURL 是 snap-research/locomo 官方 locomo10.json 原始文件地址。
	LoCoMoOfficialURL = "https://raw.githubusercontent.com/snap-research/locomo/main/data/locomo10.json"
	// LongMemEvalOfficialURL 是 xiaowu0162/longmemeval-cleaned 官方 longmemeval_s_cleaned.json 下载地址。
	LongMemEvalOfficialURL = "https://huggingface.co/datasets/xiaowu0162/longmemeval-cleaned/resolve/main/longmemeval_s_cleaned.json"
)

// LoCoMoSample 是 snap-research/locomo locomo10.json 中单组多会话样本的解析结果。
type LoCoMoSample struct {
	SampleID string
	SpeakerA string
	SpeakerB string
	Sessions []LoCoMoSession
	QA       []LoCoMoQA
}

// LoCoMoSession 是 LoCoMo 对话中按编号排序后的单个会话。
type LoCoMoSession struct {
	Index    int
	Key      string
	DateTime string
	Turns    []LoCoMoTurn
}

// LoCoMoTurn 是 LoCoMo 单条发言。
type LoCoMoTurn struct {
	Speaker     string `json:"speaker"`
	DiaID       string `json:"dia_id"`
	Text        string `json:"text"`
	Content     string `json:"content"`
	BlipCaption string `json:"blip_caption"`
}

// MessageText 返回发言正文（兼容官方 locomo10.json 的 text/content 字段并附带图片描述）。
func (t LoCoMoTurn) MessageText() string {
	body := strings.TrimSpace(t.Text)
	if body == "" {
		body = strings.TrimSpace(t.Content)
	}
	if capText := strings.TrimSpace(t.BlipCaption); capText != "" {
		if body != "" {
			body += " [image: " + capText + "]"
		} else {
			body = "[image: " + capText + "]"
		}
	}
	return body
}

// LoCoMoQA 是 LoCoMo 单道评测题。
type LoCoMoQA struct {
	Question string
	Answer   string
	Category int // 1=multi-hop, 2=temporal, 3=open-domain, 4=single-hop, 5=adversarial
	Evidence []string
}

// LoCoMoCategoryName 将 LoCoMo category 数字映射为标准类别名。
func LoCoMoCategoryName(cat int) string {
	switch cat {
	case 1:
		return "multi-hop"
	case 2:
		return "temporal"
	case 3:
		return "open-domain"
	case 4:
		return "single-hop"
	case 5:
		return "adversarial"
	default:
		return fmt.Sprintf("cat-%d", cat)
	}
}

// LongMemEvalInstance 是 LongMemEval (longmemeval_s_cleaned.json) 单道评测实例。
type LongMemEvalInstance struct {
	QuestionID        string                 `json:"question_id"`
	QuestionType      string                 `json:"question_type"`
	Question          string                 `json:"question"`
	Answer            flexibleString         `json:"answer"`
	AnswerSessionIDs  []string               `json:"answer_session_ids"`
	QuestionDate      string                 `json:"question_date"`
	HaystackSessions  [][]LongMemEvalMessage `json:"haystack_sessions"`
	HaystackSessionID []string               `json:"haystack_session_ids"`
	HaystackDates     []string               `json:"haystack_dates"`
}

// IsAbstention 返回是否为 LongMemEval 拒答题（question_id 以 _abs 结尾）。
func (inst LongMemEvalInstance) IsAbstention() bool {
	return strings.HasSuffix(inst.QuestionID, "_abs")
}

// LongMemEvalMessage 是 LongMemEval 会话中的单条消息。
type LongMemEvalMessage struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	HasAnswer bool   `json:"has_answer,omitempty"`
}

// flexibleString 兼容 JSON 字段可能是 string / number / bool 的情况（LoCoMo/LongMemEval 年份答案常见 int）。
type flexibleString string

func (f *flexibleString) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*f = flexibleString(s)
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(data, &num); err == nil {
		*f = flexibleString(num.String())
		return nil
	}
	*f = flexibleString(trimmed)
	return nil
}

// EnsureOfficialDataset 下载并缓存官方数据集 JSON，若缓存已存在直接复用。
func EnsureOfficialDataset(ctx context.Context, cacheDir, filename, url string) (string, error) {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", fmt.Errorf("create eval cache dir: %w", err)
	}
	target := filepath.Join(cacheDir, filename)
	if st, err := os.Stat(target); err == nil && st.Size() > 1024 {
		return target, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "seelex-memory-eval/1.0")
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("download %s: http %d", url, resp.StatusCode)
	}

	tmp := target + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return target, nil
}

// ParseLoCoMoJSON 解析官方 locomo10.json 字节流。
func ParseLoCoMoJSON(data []byte) ([]LoCoMoSample, error) {
	var rawSamples []struct {
		SampleID     string                     `json:"sample_id"`
		Conversation map[string]json.RawMessage `json:"conversation"`
		QA           []struct {
			Question          string         `json:"question"`
			Answer            flexibleString `json:"answer"`
			AdversarialAnswer flexibleString `json:"adversarial_answer"`
			Category          int            `json:"category"`
			Evidence          []string       `json:"evidence"`
		} `json:"qa"`
	}
	if err := json.Unmarshal(data, &rawSamples); err != nil {
		return nil, fmt.Errorf("parse locomo json: %w", err)
	}

	out := make([]LoCoMoSample, 0, len(rawSamples))
	for idx, rs := range rawSamples {
		sample := LoCoMoSample{
			SampleID: rs.SampleID,
		}
		if sample.SampleID == "" {
			sample.SampleID = fmt.Sprintf("conv_%d", idx+1)
		}
		if rawA, ok := rs.Conversation["speaker_a"]; ok {
			_ = json.Unmarshal(rawA, &sample.SpeakerA)
		}
		if rawB, ok := rs.Conversation["speaker_b"]; ok {
			_ = json.Unmarshal(rawB, &sample.SpeakerB)
		}

		// 收集 session_1, session_2, ... 按编号排序
		var sessions []LoCoMoSession
		for k, v := range rs.Conversation {
			if !strings.HasPrefix(k, "session_") || strings.HasSuffix(k, "_date_time") {
				continue
			}
			numStr := strings.TrimPrefix(k, "session_")
			n, err := strconv.Atoi(numStr)
			if err != nil {
				continue
			}
			var turns []LoCoMoTurn
			if err := json.Unmarshal(v, &turns); err != nil {
				continue
			}
			var dt string
			if rawDT, ok := rs.Conversation[k+"_date_time"]; ok {
				_ = json.Unmarshal(rawDT, &dt)
			}
			sessions = append(sessions, LoCoMoSession{
				Index:    n,
				Key:      k,
				DateTime: strings.TrimSpace(dt),
				Turns:    turns,
			})
		}
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].Index < sessions[j].Index })
		sample.Sessions = sessions

		sample.QA = make([]LoCoMoQA, 0, len(rs.QA))
		for _, q := range rs.QA {
			ans := strings.TrimSpace(string(q.Answer))
			if ans == "" && q.Category == 5 {
				ans = strings.TrimSpace(string(q.AdversarialAnswer))
			}
			sample.QA = append(sample.QA, LoCoMoQA{
				Question: strings.TrimSpace(q.Question),
				Answer:   ans,
				Category: q.Category,
				Evidence: q.Evidence,
			})
		}
		out = append(out, sample)
	}
	return out, nil
}

// ParseLongMemEvalJSON 解析官方 longmemeval_s_cleaned.json 字节流。
func ParseLongMemEvalJSON(data []byte) ([]LongMemEvalInstance, error) {
	var out []LongMemEvalInstance
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("parse longmemeval json: %w", err)
	}
	return out, nil
}
