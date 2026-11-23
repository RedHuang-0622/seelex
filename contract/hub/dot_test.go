package hub

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// v26（Dot-IM 面）的契约断言：形状只有 contract 一份，板与驱动各自解码。
// 每条断言都对应 plan.md 的一个契约缺口（C-1/C-2/C-3）。

// TestDotEditParamsOpVocabulary 钉住 op 词表与逐 op 必填格（未知 op 显式拒绝）。
func TestDotEditParamsOpVocabulary(t *testing.T) {
	valid := []DotEditParams{
		{Op: DotOpCreate, Spec: &dto.DotSpec{Name: "atlas", Plugin: "atlas"}},
		{Op: DotOpDelete, ID: "dot-1"},
		{Op: DotOpBind, ID: "dot-1", Channel: &dto.DotChannel{Platform: "telegram", ChatID: "42"}},
		{Op: DotOpUnbind, ID: "dot-1"},
	}
	for _, params := range valid {
		if err := params.Validate(); err != nil {
			t.Fatalf("%s 应合法，却报：%v", params.Op, err)
		}
	}
	invalid := []DotEditParams{
		{Op: "rename", ID: "dot-1"},
		{Op: DotOpCreate},
		{Op: DotOpDelete},
		{Op: DotOpBind, ID: "dot-1"},
		{Op: DotOpBind, ID: "dot-1", Channel: &dto.DotChannel{Platform: "telegram"}},
		{Op: DotOpUnbind},
	}
	for _, params := range invalid {
		if err := params.Validate(); err == nil {
			t.Fatalf("%+v 应被拒绝，却通过了", params)
		}
	}
}

// TestDotHostInputDotOptional 钉住 C-1：HostInput.dot 是可选段——不带它 = v25 行为
// 逐字不变（零值语义），带它时引用（不是内容）随回合过界。
func TestDotHostInputDotOptional(t *testing.T) {
	legacy := []byte(`{"text":"帮我重构 store 分片逻辑"}`)
	var plain HostInput
	if err := json.Unmarshal(legacy, &plain); err != nil {
		t.Fatalf("旧形状解码失败：%v", err)
	}
	if plain.Dot != nil || plain.Text != "帮我重构 store 分片逻辑" {
		t.Fatalf("不带 dot 段的旧行为被改变：%+v", plain)
	}

	wire := []byte(`{"text":"看看这张图","dot":{"dot_id":"dot-1","channel":{"platform":"telegram","chat_id":"42"},"reply_to":"m-9","media":[{"ref":"media:abc","kind":"image","mime":"image/png","name":"shot.png"}]}}`)
	var full HostInput
	if err := json.Unmarshal(wire, &full); err != nil {
		t.Fatalf("dot 段解码失败：%v", err)
	}
	if full.Dot == nil || full.Dot.DotID != "dot-1" || full.Dot.ReplyTo != "m-9" {
		t.Fatalf("dot 段字段丢失：%+v", full.Dot)
	}
	if full.Dot.Channel == nil || full.Dot.Channel.Platform != "telegram" {
		t.Fatalf("渠道段丢失：%+v", full.Dot.Channel)
	}
	if len(full.Dot.Media) != 1 || full.Dot.Media[0].Ref != "media:abc" {
		t.Fatalf("媒体引用丢失：%+v", full.Dot.Media)
	}
}

// TestHostRegisterPinnedOptional 钉住 C-3：pinned 是可选 bool，缺省 false = 旧行为；
// true 时随 register 过界（判据接线在板侧 handleHostRegister，复用 PinReasons）。
func TestHostRegisterPinnedOptional(t *testing.T) {
	var legacy HostRegisterParams
	if err := json.Unmarshal([]byte(`{"upid":{"session":"s-1","pid":1,"started_at":"2026-11-21T00:00:00Z"}}`), &legacy); err != nil {
		t.Fatalf("旧形状解码失败：%v", err)
	}
	if legacy.Pinned {
		t.Fatal("不带 pinned 字段的旧宿主不得被读成 pinned")
	}
	var pinned HostRegisterParams
	if err := json.Unmarshal([]byte(`{"upid":{"session":"s-1","pid":1,"started_at":"2026-11-21T00:00:00Z"},"pinned":true}`), &pinned); err != nil {
		t.Fatalf("pinned 解码失败：%v", err)
	}
	if !pinned.Pinned {
		t.Fatal("pinned=true 没有被读到")
	}
}

// TestDotListRoundTrip 钉住 C-2：DotView 的 wire 形状（Name 展示、ref 复用
// ConversationSessionRef、Status 词表）。
func TestDotListRoundTrip(t *testing.T) {
	result := DotListResult{
		Dots: []dto.DotView{
			{
				ID:     "dot-1",
				Name:   "atlas",
				Plugin: "atlas",
				Channel: &dto.DotChannel{
					Platform: "telegram", ChatID: "42", Title: "值班群",
				},
				Status: dto.DotStatusBound,
				MasterSessionRef: &dto.ConversationSessionRef{
					Kind: dto.ConversationMain, SessionID: "s-master",
				},
			},
			{
				ID: "dot-2", Name: "scout", Status: dto.DotStatusBound,
				MasterSessionRef: &dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: "s-cold"},
				// 任务运行看板（v26 增量）：master 运行态随行投影。
				MasterState: &dto.DotMasterState{
					State: "active", BusyReasons: []string{"subsession_alive", "turn_active"},
					Subsessions: 2, LastActiveAt: "2026-11-21T04:00:00Z",
				},
			},
		},
		PinnedLimit: 8,
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("编码失败：%v", err)
	}
	var back DotListResult
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if len(back.Dots) != 2 || back.Dots[0].Name != "atlas" || back.PinnedLimit != 8 {
		t.Fatalf("往返不一致：%+v", back)
	}
	if back.Dots[1].MasterState == nil ||
		back.Dots[1].MasterState.State != "active" ||
		len(back.Dots[1].MasterState.BusyReasons) != 2 ||
		back.Dots[1].MasterState.Subsessions != 2 {
		t.Fatalf("master 运行态投影丢失：%+v", back.Dots[1].MasterState)
	}
	if back.Dots[0].MasterSessionRef == nil ||
		back.Dots[0].MasterSessionRef.Kind != dto.ConversationMain ||
		back.Dots[0].MasterSessionRef.SessionID != "s-master" {
		t.Fatalf("master 引用丢失：%+v", back.Dots[0])
	}
	if !dto.IsKnownDotStatus(string(back.Dots[1].Status)) {
		t.Fatalf("状态词表外：%q", back.Dots[1].Status)
	}
	// 防裸 id 回归（GUI QA 三轮教训）：wire 里必须有 name（展示名遮蔽 id）。
	if !strings.Contains(string(data), `"name":"atlas"`) {
		t.Fatalf("投影缺展示名：%s", data)
	}
}
