package dotsessiondapp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/kernel/dream"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storedream "github.com/RedHuang-0622/seelex/store/dream"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

type stubDreamSource struct {
	transcript dream.SessionTranscript
}

func (s stubDreamSource) ListCandidates(context.Context, dream.Target) ([]dream.SessionMeta, error) {
	return []dream.SessionMeta{s.transcript.Meta}, nil
}

func (s stubDreamSource) ReadTranscript(context.Context, dream.Target, string) (dream.SessionTranscript, error) {
	return s.transcript, nil
}

func (s stubDreamSource) HasActiveOrPending(context.Context, dream.Target) (int, time.Time, error) {
	return 0, time.Time{}, nil
}

type dotDigestChatFunc func(ctx context.Context, system, user string) (string, error)

func (f dotDigestChatFunc) CompleteDigest(ctx context.Context, system, user string) (string, error) {
	return f(ctx, system, user)
}

func TestDreamRefreshesDotSubjectiveOwnershipDigest(t *testing.T) {
	dataRoot := t.TempDir()
	baseDir := storememory.DotBaseDir(dataRoot, "dot-1")
	target := dream.Target{
		Scope:   storememory.ScopeDot,
		DotID:   "dot-1",
		BaseDir: baseDir,
	}
	if err := storedream.SaveStateAtomic(baseDir, storememory.ScopeDot, storedream.State{
		ProcessedSessions: map[string]storedream.SessionMark{
			"s-dot-conv": {ContentHash: "hash-v1", HeadSeq: 2},
		},
	}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	dotStore := storedot.New()
	stubQC := dotDigestChatFunc(func(context.Context, string, string) (string, error) {
		return "从后端管家视角：登录超时定为 30 分钟；token 刷新口径待定", nil
	})
	if err := RefreshDotOwnershipDigests(context.Background(), stubDreamSource{transcript: dream.SessionTranscript{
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
	if !strings.Contains(rows[0].SubjectiveDreamDigest, "30 分钟") {
		t.Fatalf("主观摘要未落盘：%q", rows[0].SubjectiveDreamDigest)
	}
}
