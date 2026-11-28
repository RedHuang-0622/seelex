package sessiondapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/dream"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

// dot_dream_test.go —— D2 的判据（docs/arch/dots-v2-session-centric-im.md §3.2 D2）：
// 对 Dot 执行 `/dream --scope=dot` 不再被报错拦截；Dream 周期把巩固产物落进
// `dots/<dot_id>/dots_memory/`（Dot 独占记忆）与 `dots/<dot_id>/dream/`（独占巩固状态）。
//
// 现状缺陷：dream_wiring.go 的 parseDreamArgs 显式拒绝 `dot` 作用域
// （"暂只支持 project 或 global"），resolveDreamTarget 也没有 dot 分支。
//
// 主观会话摘要（SubjectiveDreamDigest）按裁决 1 跟 Dot 所有权表走，其落盘面
// （store/dot 的 session_ownership）属里程碑 M1 的交付；本测试的摘要断言在 M1
// 落地所有权包后于同一用例内补齐（文档 §4.1 M1 第 2 条）。

// stubDreamSource 是 dream.SessionSource 的最小桩：一份含人类发言的会话。
type stubDreamSource struct{ transcript dream.SessionTranscript }

func (s stubDreamSource) ListCandidates(context.Context, dream.Target) ([]dream.SessionMeta, error) {
	return []dream.SessionMeta{s.transcript.Meta}, nil
}

func (s stubDreamSource) ReadTranscript(context.Context, dream.Target, string) (dream.SessionTranscript, error) {
	return s.transcript, nil
}

func (s stubDreamSource) HasActiveOrPending(context.Context, dream.Target) (int, time.Time, error) {
	return 0, time.Time{}, nil
}

// stubDreamCompleter 返回可被确定性归并的候选 JSON（带 Evidence，防 missing_evidence 拒收）。
type stubDreamCompleter struct{ calls int }

func (f *stubDreamCompleter) Complete(context.Context, dream.CompletionRequest) (dream.CompletionResponse, error) {
	f.calls++
	reply := `[{"id":"dot-fact-1","kind":"fact","confidence":"observed","salience":0.9,` +
		`"title":"用户偏好","body":"回复保持简短，先给结论",` +
		`"tags":["preference"],` +
		`"evidence":[{"session_id":"s-dot-conv","from_turn":1,"to_turn":1,"quote":"回复保持简短"}]}]`
	return dream.CompletionResponse{Text: reply, InputTokens: 100, OutputTokens: 50}, nil
}

func TestDreamRefreshesDotMemoryAndSubjectiveOwnershipDigest(t *testing.T) {
	// ① `/dream --scope=dot` 不再被拦截（D2 的直接现象）。
	parsed, err := parseDreamArgs([]string{"--scope=dot"})
	if err != nil {
		t.Fatalf("Dot 对话的 /dream 不应被拒（D2 现状=parseDreamArgs 显式拦截）: %v", err)
	}
	if parsed.scope != storememory.ScopeDot {
		t.Fatalf("dot 作用域被改写：%q", parsed.scope)
	}

	// ② dot 作用域目标 = dots/<dot_id>（ctx 携带 Dot 对话标记是唯一 dotID 来源）。
	dataRoot := t.TempDir()
	ctx := toolmemory.WithDotConversation(context.Background(), "dot-1")
	target, err := resolveDreamTarget(ctx, storememory.ScopeDot, nil, nil, dataRoot)
	if err != nil {
		t.Fatalf("resolveDreamTarget 应支持 dot 作用域: %v", err)
	}
	if want := filepath.ToSlash(storememory.DotBaseDir(dataRoot, "dot-1")); filepath.ToSlash(target.BaseDir) != want {
		t.Fatalf("dot 作用域落点不符：got=%s want=%s", target.BaseDir, want)
	}
	if target.Scope != storememory.ScopeDot {
		t.Fatalf("target.Scope = %q", target.Scope)
	}

	// ③ Dream 周期真跑（真实 ledger/store 适配器落盘）：记忆落到 dots_memory/。
	coord := dream.NewCoordinator(
		stubDreamSource{transcript: dream.SessionTranscript{
			Meta: dream.SessionMeta{SessionID: "s-dot-conv", HeadSeq: 2},
			Events: []dream.SessionEvent{
				{Seq: 1, Role: "user", Text: "回复保持简短，先给结论"},
				{Seq: 2, Role: "assistant", Text: "好的，记住了"},
			},
		}},
		dreamMemoryLedgerAdapter{},
		dreamStoreAdapter{},
		&stubDreamCompleter{},
		dream.OSPathChecker{},
	)
	cfg := dto.DreamConfig{Enabled: true}
	report, decision, err := coord.RunCycle(ctx, target, dto.DreamTriggerManual, cfg)
	if err != nil {
		t.Fatalf("dot 作用域 Dream 周期不应失败: %v", err)
	}
	if !decision.Allow {
		t.Fatalf("gate 应放行（manual + 1 个待巩固会话）: reason=%s", decision.Reason)
	}
	if report.Scope != storememory.ScopeDot {
		t.Fatalf("报告作用域 = %q", report.Scope)
	}
	if len(report.Added) == 0 {
		t.Fatalf("应有记忆条目落盘（added=%v skipped=%v）", report.Added, report.Skipped)
	}
	ledger := storememory.LedgerPath(storememory.DotBaseDir(dataRoot, "dot-1"), storememory.ScopeDot)
	raw, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatalf("Dot 专属记忆账本应存在于 %s: %v", ledger, err)
	}
	if !strings.Contains(string(raw), "dot-fact-1") {
		t.Fatalf("账本内容缺巩固条目：%s", raw)
	}
	if _, err := os.Stat(filepath.Join(storememory.DotBaseDir(dataRoot, "dot-1"), "dream")); errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Dot 独占巩固状态目录 dream/ 应落盘（dots/<id>/dream/）")
	}

	// ④ 裁决 1（D2 摘要断言）：周期尾按 Dot 职责视角刷新主观所有权摘要——
	//    落 store/dot 的 session_ownership；摘要脏判据随之翻净（Dream 刷新即出池）。
	dotStore := storedot.New()
	stubQC := digestChatFunc(func(context.Context, string, string) (string, error) {
		return "从后端管家视角：登录超时定为 30 分钟；token 刷新口径待定", nil
	})
	if err := RefreshDotOwnershipDigests(ctx, stubDreamSource{transcript: dream.SessionTranscript{
		Meta: dream.SessionMeta{SessionID: "s-dot-conv", HeadSeq: 2},
		Events: []dream.SessionEvent{
			{Seq: 1, Role: "user", Text: "登录超时改成 30 分钟"},
		},
	}}, stubQC, dotStore, dataRoot, "dot-1", target); err != nil {
		t.Fatalf("RefreshDotOwnershipDigests: %v", err)
	}
	rows, err := dotStore.ListOwnership(dataRoot, "dot-1")
	if err != nil {
		t.Fatalf("ListOwnership: %v", err)
	}
	if len(rows) != 1 || rows[0].SessionID != "s-dot-conv" {
		t.Fatalf("主观所有权摘要行缺失：%+v", rows)
	}
	if !strings.Contains(rows[0].SubjectiveDreamDigest, "后端管家视角") {
		t.Fatalf("主观摘要未按 Dot 视角落盘：%+v", rows[0])
	}
	if rows[0].DigestContentHash == "" || rows[0].DigestWatermarkSeq == 0 {
		t.Fatalf("摘要缺脏判据坐标（hash/水位）：%+v", rows[0])
	}
	// Dream 刷新后立即移出脏池：lookup 返回与 DigestHash 相同的指纹 → 不再候选。
	hot := storedot.SelectHotDirtySessions(rows, func(string) (string, uint64, bool) {
		return rows[0].DigestContentHash, rows[0].DigestWatermarkSeq, true
	}, time.Now().UTC(), storedot.DefaultDirtyTTL, storedot.DefaultMaxDirtyLRU)
	if len(hot) != 0 {
		t.Fatalf("已巩固会话仍在脏池（S11 逃逸判据）：%+v", hot)
	}
}
