package memoryeval

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestOfficialDatasetParsersOffline 离线验证 LoCoMo / LongMemEval 官方 JSON 解析器与裁判解析器。
func TestOfficialDatasetParsersOffline(t *testing.T) {
	locomoRaw := `[
		{
			"sample_id": "conv_demo",
			"conversation": {
				"speaker_a": "Caroline",
				"speaker_b": "Melanie",
				"session_2_date_time": "2:00 pm on 10 May, 2023",
				"session_2": [{"speaker": "Caroline", "dia_id": "D2:1", "text": "I started pottery class."}],
				"session_1_date_time": "1:56 pm on 8 May, 2023",
				"session_1": [{"speaker": "Melanie", "dia_id": "D1:1", "text": "Hi Caroline!", "blip_caption": "a sunset painting"}]
			},
			"qa": [
				{"question": "When did Caroline start pottery?", "answer": 2023, "category": 2, "evidence": ["D2:1"]},
				{"question": "What car does Melanie drive?", "adversarial_answer": "Not mentioned", "category": 5, "evidence": []}
			]
		}
	]`
	samples, err := ParseLoCoMoJSON([]byte(locomoRaw))
	if err != nil {
		t.Fatalf("ParseLoCoMoJSON: %v", err)
	}
	if len(samples) != 1 || len(samples[0].Sessions) != 2 {
		t.Fatalf("unexpected locomo parse: %+v", samples)
	}
	if samples[0].Sessions[0].Index != 1 || samples[0].Sessions[1].Index != 2 {
		t.Fatalf("sessions not sorted chronologically: %+v", samples[0].Sessions)
	}
	if !strings.Contains(samples[0].Sessions[0].Turns[0].MessageText(), "sunset painting") {
		t.Fatalf("blip_caption missing: %q", samples[0].Sessions[0].Turns[0].MessageText())
	}
	if samples[0].QA[0].Answer != "2023" || samples[0].QA[1].Answer != "Not mentioned" {
		t.Fatalf("unexpected QA answers: %+v", samples[0].QA)
	}

	lmeRaw := `[
		{
			"question_id": "q_001_abs",
			"question_type": "knowledge-update",
			"question": "Where does the user live now?",
			"answer": "Seattle",
			"answer_session_ids": ["s2"],
			"question_date": "2024/05/01",
			"haystack_session_ids": ["s1", "s2"],
			"haystack_dates": ["2024/01/01", "2024/04/01"],
			"haystack_sessions": [
				[{"role": "user", "content": "I live in Austin."}],
				[{"role": "user", "content": "I moved to Seattle last week.", "has_answer": true}]
			]
		}
	]`
	insts, err := ParseLongMemEvalJSON([]byte(lmeRaw))
	if err != nil {
		t.Fatalf("ParseLongMemEvalJSON: %v", err)
	}
	if len(insts) != 1 || !insts[0].IsAbstention() || string(insts[0].Answer) != "Seattle" {
		t.Fatalf("unexpected longmemeval parse: %+v", insts)
	}

	ok, reason, err := ParseJudgeVerdict("```json\n{\"label\": \"CORRECT\", \"reason\": \"matches gold\"}\n```")
	if err != nil || !ok || reason != "matches gold" {
		t.Fatalf("ParseJudgeVerdict failed: ok=%v reason=%q err=%v", ok, reason, err)
	}
}

// TestLiveOfficialBenchmarks 是带环境变量开关的官方数据集真 API 端到端 LLM-as-a-Judge 评测入口。
//
// 运行示例（PowerShell）：
//
//	$env:SEELEX_EVAL_LIVE="1"
//	$env:SEELEX_EVAL_DATASET="locomo"     # locomo | longmemeval | all
//	$env:SEELEX_EVAL_MAX_SAMPLES="1"      # LoCoMo 样本数（0=全量10组）
//	$env:SEELEX_EVAL_MAX_QA="25"          # 每集最多评测 QA 数（0=全量）
//	go test -v -timeout=20m ./test/memory_eval/... -run TestLiveOfficialBenchmarks -count=1
func TestLiveOfficialBenchmarks(t *testing.T) {
	cfg := LoadLiveEvalConfigFromEnv()
	if !cfg.Enabled {
		t.Skip("skipping live official benchmark (set SEELEX_EVAL_LIVE=1 and API key env to run)")
	}
	client, err := NewLiveLLMClient(cfg)
	if err != nil {
		t.Skipf("skipping live official benchmark: %v", err)
	}

	ctx := context.Background()
	runLoCoMo := cfg.Dataset == "all" || cfg.Dataset == "locomo"
	runLME := cfg.Dataset == "all" || cfg.Dataset == "longmemeval"

	if runLoCoMo {
		path, err := EnsureOfficialDataset(ctx, cfg.CacheDir, "locomo10.json", LoCoMoOfficialURL)
		if err != nil {
			t.Fatalf("download LoCoMo official dataset: %v", err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read LoCoMo cache: %v", err)
		}
		samples, err := ParseLoCoMoJSON(raw)
		if err != nil {
			t.Fatalf("parse LoCoMo: %v", err)
		}
		res, err := RunLoCoMoLive(ctx, client, samples, cfg)
		if err != nil {
			t.Fatalf("RunLoCoMoLive: %v", err)
		}
		t.Log("\n" + RenderLiveComparisonMarkdown(res))
	}

	if runLME {
		path, err := EnsureOfficialDataset(ctx, cfg.CacheDir, "longmemeval_s_cleaned.json", LongMemEvalOfficialURL)
		if err != nil {
			t.Fatalf("download LongMemEval official dataset: %v", err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read LongMemEval cache: %v", err)
		}
		insts, err := ParseLongMemEvalJSON(raw)
		if err != nil {
			t.Fatalf("parse LongMemEval: %v", err)
		}
		res, err := RunLongMemEvalLive(ctx, client, insts, cfg)
		if err != nil {
			t.Fatalf("RunLongMemEvalLive: %v", err)
		}
		t.Log("\n" + RenderLiveComparisonMarkdown(res))
	}
}
