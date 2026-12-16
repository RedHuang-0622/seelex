package agentprofile

// dispatch_input_test.go —— 「role 一律写 id」这条裁决的**读入口**判据（用户裁决 2026-12）。
//
// 派发档案里那一格（Launch.Profile / spec 的 role_name）必须是 Agent Profile id。
// ResolveDispatchInput 先按 id 解析，认不出才按显示名找一次——后一条只为把 2026-12
// 之前写成显示名的老档案照常拉起来（不迁移数据，靠下一次启动自愈成 id）。
//
// 反向验证：把 ResolveDispatchInput 的"按 id 优先"改成"按名字优先"或干脆只认名字，
// 本文件的 id 用例会红；把同名不猜的判据去掉，同名用例会红。

import (
	"errors"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestResolveDispatchInputAcceptsProfileID(t *testing.T) {
	reg, err := NewRegistry(builtinAgentsDir(t), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	for _, id := range []string{"backend-coding", "general-purpose", "code-reviewer"} {
		p, resolveErr := reg.ResolveDispatchInput(id)
		if resolveErr != nil {
			t.Fatalf("ResolveDispatchInput(%q): %v", id, resolveErr)
		}
		if p.ID != id {
			t.Fatalf("ResolveDispatchInput(%q) 返回了别的 profile：%q", id, p.ID)
		}
	}
}

func TestResolveDispatchInputAcceptsLegacyDisplayName(t *testing.T) {
	reg, err := NewRegistry(builtinAgentsDir(t), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	// 老档案里存的是显示名（2026-12 之前 hub 往 spec 里写 resolved.Name）：
	// 认回同一个 profile，调用方拿到的仍是 id。
	for name, wantID := range map[string]string{
		"Backend Coding":           "backend-coding",
		"  backend coding  ":       "backend-coding", // 名字比对做 trim + 忽略大小写
		"General Purpose Subagent": "general-purpose",
		"Frontend Taste & Coding":  "frontend-taste-review-coding",
	} {
		p, resolveErr := reg.ResolveDispatchInput(name)
		if resolveErr != nil {
			t.Fatalf("ResolveDispatchInput(%q): %v", name, resolveErr)
		}
		if p.ID != wantID {
			t.Fatalf("ResolveDispatchInput(%q) 认成了 %q，want %q", name, p.ID, wantID)
		}
	}
}

func TestResolveDispatchInputKeepsUnknownError(t *testing.T) {
	reg, err := NewRegistry(builtinAgentsDir(t), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	for _, raw := range []string{"no-such-profile", "", "   ", "后端编码"} {
		if _, resolveErr := reg.ResolveDispatchInput(raw); !errors.Is(resolveErr, ErrProfileNotFound) {
			t.Fatalf("ResolveDispatchInput(%q) 应报 ErrProfileNotFound，实得 %v", raw, resolveErr)
		}
	}
}

func TestResolveDispatchInputDoesNotPickMainProfileByName(t *testing.T) {
	reg, err := NewRegistry(builtinAgentsDir(t), "", "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	// main 档不是子代理：按 id 与按名字都必须拒（名字那一路跳过 kind=main）。
	if _, idErr := reg.ResolveDispatchInput("main-agent"); !errors.Is(idErr, ErrProfileNotDispatchable) {
		t.Fatalf("main-agent 按 id 应报 ErrProfileNotDispatchable，实得 %v", idErr)
	}
	if _, nameErr := reg.ResolveDispatchInput("Main Agent"); !errors.Is(nameErr, ErrProfileNotFound) {
		t.Fatalf("Main Agent 按名字不该被认成可派发子代理，实得 %v", nameErr)
	}
}

func TestResolveDispatchInputRefusesAmbiguousDisplayName(t *testing.T) {
	userDir := t.TempDir()
	reg, err := NewRegistry(builtinAgentsDir(t), userDir, "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	for _, id := range []string{"dup-role-a", "dup-role-b"} {
		profile := dto.AgentProfile{ID: id, Name: "Same Display Name", Kind: KindSubagent, SystemPrompt: "同一工种"}
		if _, createErr := reg.Create(profile); createErr != nil {
			t.Fatalf("Create(%s): %v", id, createErr)
		}
	}
	// 同名多个 profile 时**不猜**：回"找不到"，不把子代理派成另一个工种。
	if _, resolveErr := reg.ResolveDispatchInput("Same Display Name"); !errors.Is(resolveErr, ErrProfileNotFound) {
		t.Fatalf("同名显示名应拒绝（ErrProfileNotFound），实得 %v", resolveErr)
	}
	// 而 id 一路照常可用。
	if p, idErr := reg.ResolveDispatchInput("dup-role-b"); idErr != nil || p.ID != "dup-role-b" {
		t.Fatalf("ResolveDispatchInput(dup-role-b) 应正常解析，实得 %+v err=%v", p, idErr)
	}
}
