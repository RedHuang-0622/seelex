package dotsessiondapp

import (
	"context"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// storedotRecord 造一条最小 Dot 注册记录（Status=unbound：注册表准入判据）。
func storedotRecord(id, name string) storedot.DotRecord {
	return storedot.DotRecord{SchemaVersion: storedot.SchemaVersion, Dot: storedot.Dot{
		ID: id, Name: name, Status: "unbound", CustomPrompt: name + " 的职责口径",
	}}
}

// callToolCtx 用指定 ctx 调一个已注册工具（stubRuntime.call 固定 Background，
// 而渠道上下文必须随 ctx 进 im_send 的入房判定）。
func callToolCtx(t *testing.T, runtime *stubRuntime, ctx context.Context, name, argument string) (string, error) {
	t.Helper()
	handler, ok := runtime.tools[name]
	if !ok {
		t.Fatalf("工具 %q 未注册", name)
	}
	return handler(ctx, argument)
}

// sessiond_dot_relay_test.go —— 多 @ 协商接力的活体测试（S06/S07）：
//   - S06：同条消息 @ 多位 Dot，范围模糊时前棒在群里 @ 对方商定边界，后棒读到
//     协商内容后再开工（内容经静默缓冲入房 → 逐棒归并，不进 system prompt）；
//   - S07：领导 Dot 拆解并 @ 成员，未 @ 的成员全程静默。

// relayStubLegs 是会"发消息"的替身：指定棒次调用接力收集器并/或把协商内容入房
// （与 im_send 工具的入房行为同一形状——工具面另有 TestIMSendRoomsIntoChatContext）。
type relayStubLegs struct {
	personaStubLegs
	dataRoot string
	// actions[dotID] 在该棒跑完后执行（模拟该 Dot 的 im_send 外发）。
	actions map[string]func(ctx context.Context, sessionID, input string)
}

func (s *relayStubLegs) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	speaker := contracthub.TurnSpeakerFromContext(ctx)
	if err := s.personaStubLegs.RunTurn(ctx, sessionID, turnID, input, emit); err != nil {
		return err
	}
	if action, ok := s.actions[speaker]; ok {
		action(ctx, sessionID, input)
	}
	return nil
}

// roomMessage 模拟 im_send 入房（与工具同一通道：chatstore 静默缓冲）。
func roomMessage(t *testing.T, dataRoot, sessionID, sender, text string, mentions ...dto.MentionRef) func(context.Context, string, string) {
	t.Helper()
	return func(ctx context.Context, sessionID, _ string) {
		if err := chatstore.New().AppendPendingContext(dataRoot, sessionID, chatstore.PendingContextEntry{
			SenderName: sender, Text: text,
		}); err != nil {
			t.Fatalf("入房: %v", err)
		}
		if len(mentions) > 0 {
			if sink := dotRelaySinkFromContext(ctx); sink != nil {
				sink(mentions)
			}
		}
	}
}

// TestIMSendRoomsIntoChatContext —— im_send 在聊天会话回合里必须入房（外发消息
// 进共享上下文），并把结构化 @ 交给接力收集器；非聊天会话回合不入房（外联渠道
// 语义逐字不变）。
func TestIMSendRoomsIntoChatContext(t *testing.T) {
	dataRoot := t.TempDir()
	runtime := newStubRuntime()
	sink := &stubSink{}
	registerIMSendToolOn(runtime, sink, "cs-group", sessiondapp.DotIdentity{ID: "dot-1", Name: "atlas"}, dataRoot)

	var relayed [][]dto.MentionRef
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	ctx = withDotRelayCollector(ctx, func(mentions []dto.MentionRef) { relayed = append(relayed, mentions) })
	if _, err := callToolCtx(t, runtime, ctx, "im_send", `{"text":"我负责结算域，vesper 你负责网关域","mentions":[{"target_kind":"dot","target_id":"dot-vesper"}]}`); err != nil {
		t.Fatalf("im_send: %v", err)
	}
	rows, err := chatstore.New().DrainPendingContext(dataRoot, "cs-group")
	if err != nil {
		t.Fatalf("读缓冲: %v", err)
	}
	if len(rows) != 1 || rows[0].SenderName != "atlas" || !strings.Contains(rows[0].Text, "你负责网关域") {
		t.Fatalf("im_send 必须入房（发者+正文可归并）: %+v", rows)
	}
	if len(relayed) != 1 || relayed[0][0].TargetID != "dot-vesper" {
		t.Fatalf("结构化 @ 必须交给接力收集器: %+v", relayed)
	}

	// 非聊天会话回合（无渠道上下文）：不入房。
	if _, err := callToolCtx(t, runtime, context.Background(), "im_send", `{"text":"外联渠道消息"}`); err != nil {
		t.Fatalf("im_send(外联): %v", err)
	}
	if rows, _ := chatstore.New().DrainPendingContext(dataRoot, "cs-group"); len(rows) != 0 {
		t.Fatalf("非聊天会话回合不得入房: %+v", rows)
	}
}

// TestGroupNegotiationRelayWithRoster —— S06 活体：同条消息 @ 两位 Dot（范围
// 模糊），第 1 棒提出职责切分并 @ 对方（入房），第 2 棒的输入里必须读到切分
// 提议后再开工；名录经工具结果可达、绝不进 system prompt。
func TestGroupNegotiationRelayWithRoster(t *testing.T) {
	runner, _, prompts, _ := buildPersonaRunner(t)
	dataRoot := runner.DataRoot
	legs := &relayStubLegs{
		personaStubLegs: personaStubLegs{},
		dataRoot:        dataRoot,
		actions: map[string]func(context.Context, string, string){
			// 第 1 棒（atlas）：对照名录提出切分，@ vesper 商定边界（入房）。
			"dot-atlas": roomMessage(t, dataRoot, "cs-group", "atlas",
				"按名录切分：结算归我（atlas），网关与平台归 vesper。@vesper 请按此边界开工",
				dto.MentionRef{TargetKind: dto.MentionTargetDot, TargetID: "dot-vesper"}),
		},
	}
	runner.Inner = legs
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-atlas", ChatSessionID: "cs-group",
		WakeDots: []string{"dot-atlas", "dot-vesper"},
	})
	if err := runner.RunTurn(ctx, "cs-group", "t-200", "把全链路导出慢的问题搞定", func(contracthub.HostEvent) {}); err != nil {
		t.Fatalf("协商接力: %v", err)
	}
	if strings.Join(legs.speakers, ",") != "dot-atlas,dot-vesper" {
		t.Fatalf("两棒各以被点名 Dot 的人设跑: %v", legs.speakers)
	}
	// 第 2 棒的输入 = 接力框 + 第 1 棒的切分提议（逐棒归并）——后棒开工前必须
	// 知道前棒认领了什么，才不会重复派工。
	second := legs.inputs[1]
	if !strings.Contains(second, "[多 @ 接力]") || !strings.Contains(second, "第 2/2 棒") {
		t.Fatalf("第 2 棒缺接力框: %s", second)
	}
	if !strings.Contains(second, "结算归我（atlas）") || !strings.Contains(second, "网关与平台归 vesper") {
		t.Fatalf("第 2 棒必须读到第 1 棒的切分提议（协商闭环）: %s", second)
	}

	// 名录可达性：dot_roster 工具结果里有同事职责边界；人设提示词里没有。
	runtime := newStubRuntime()
	registerDotRosterTool(runtime, runner.Dots, dataRoot)
	raw, err := runtime.call(t, "dot_roster", "{}")
	if err != nil {
		t.Fatalf("dot_roster: %v", err)
	}
	if !strings.Contains(raw, "dot-vesper") || !strings.Contains(raw, "网关与平台归 V") {
		t.Fatalf("名录必须含 RoutingSummary 职责边界: %s", raw)
	}
	if strings.Contains(raw, "task_dispatch") || strings.Contains(raw, "SubjectiveDreamDigest") {
		t.Fatalf("名录不得携带私有面（记忆/任务进度）: %s", raw)
	}
	// 零注入：atlas 的人设提示词里不得出现 vesper 的职责边界（名录只走工具结果）；
	// vesper 自己 dot.json 的 RoutingSummary 属于其人设（S16 合成面），不算泄漏。
	if strings.Contains(prompts.prompts[0], "网关与平台归 V") {
		t.Fatalf("roster 字节泄漏进 system prompt（零注入红线）: %s", prompts.prompts[0])
	}
	if !strings.Contains(prompts.prompts[1], "网关与平台归 V") {
		t.Fatalf("vesper 自身的路由说明应合成进其人设: %s", prompts.prompts[1])
	}
}

// TestCoordinatorSplitsAndMentionsMembers —— S07 活体：领导 Dot 被唤醒后拆解并
// @ 成员（接力），未 @ 的驻群 Dot 全程静默（零棒次）。
func TestCoordinatorSplitsAndMentionsMembers(t *testing.T) {
	runner, _, _, _ := buildPersonaRunner(t)
	dataRoot := runner.DataRoot
	// 注册一个从未被点名的第三方成员（静默判据的对照面）。
	if err := runner.Dots.WriteDotRecord(dataRoot, storedotRecord("dot-quiet", "quiet")); err != nil {
		t.Fatalf("登记第三方: %v", err)
	}
	legs := &relayStubLegs{
		personaStubLegs: personaStubLegs{},
		dataRoot:        dataRoot,
		actions: map[string]func(context.Context, string, string){
			// 领导（atlas）拆解并 @ 成员；dot-quiet 全程不被点名。
			"dot-atlas": roomMessage(t, dataRoot, "cs-group", "atlas",
				"拆解：vesper 负责网关改造，quiet 负责的模块本次不动",
				dto.MentionRef{TargetKind: dto.MentionTargetDot, TargetID: "dot-vesper"}),
		},
	}
	runner.Inner = legs
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-atlas", ChatSessionID: "cs-group",
		WakeDots: []string{"dot-atlas"}, // 只有领导被唤醒
	})
	if err := runner.RunTurn(ctx, "cs-group", "t-300", "综合目标：把导出链路整条提速", func(contracthub.HostEvent) {}); err != nil {
		t.Fatalf("领导接力: %v", err)
	}
	if strings.Join(legs.speakers, ",") != "dot-atlas,dot-vesper" {
		t.Fatalf("领导 + 被 @ 成员两棒: %v", legs.speakers)
	}
	for _, input := range legs.inputs {
		if strings.Contains(input, "quiet 负责的模块本次不动") && legs.inputs[0] == input {
			continue // 领导棒自身的输入不含拆解内容
		}
	}
	second := legs.inputs[1]
	if !strings.Contains(second, "[协商接力]") || !strings.Contains(second, "拆解：vesper 负责网关改造") {
		t.Fatalf("成员棒必须读到领导拆解（[协商接力] 框 + 拆解内容）: %s", second)
	}
	if strings.Contains(second, "t-300 的") {
		t.Fatalf("协商接力框不得携带无关内容: %s", second)
	}
	// 未 @ 成员全程静默：任何一棒都不属于 dot-quiet。
	for _, speaker := range legs.speakers {
		if speaker == "dot-quiet" {
			t.Fatal("未被 @ 的成员不得开棒（未 @ 不揽活铁律的活体面）")
		}
	}
}

// TestRelayLegsCappedAtMaxA2ATurns —— 协商封顶（S06 的 MaxA2ATurns 兜底）：
// 每棒都 @ 一个新 Dot 时，棒次在 maxDotRelayLegs 处停火。
func TestRelayLegsCappedAtMaxA2ATurns(t *testing.T) {
	runner, _, _, _ := buildPersonaRunner(t)
	// 预注册一串可被无限点名的 Dot。
	for i := 0; i < maxDotRelayLegs+3; i++ {
		id := "dot-chain-" + string(rune('a'+i))
		if err := runner.Dots.WriteDotRecord(runner.DataRoot, storedotRecord(id, id)); err != nil {
			t.Fatalf("登记 %s: %v", id, err)
		}
	}
	legs := &relayStubLegs{
		personaStubLegs: personaStubLegs{},
		dataRoot:        runner.DataRoot,
	}
	legs.actions = map[string]func(context.Context, string, string){
		"dot-atlas": func(ctx context.Context, sessionID, input string) {
			if sink := dotRelaySinkFromContext(ctx); sink != nil {
				sink([]dto.MentionRef{{TargetKind: dto.MentionTargetDot, TargetID: "dot-chain-a"}})
			}
		},
	}
	for i := 0; i < maxDotRelayLegs; i++ {
		from := "dot-chain-" + string(rune('a'+i))
		to := "dot-chain-" + string(rune('a'+i+1))
		legs.actions[from] = func(ctx context.Context, sessionID, input string) {
			if sink := dotRelaySinkFromContext(ctx); sink != nil {
				sink([]dto.MentionRef{{TargetKind: dto.MentionTargetDot, TargetID: to}})
			}
		}
	}
	runner.Inner = legs
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-atlas", ChatSessionID: "cs-group",
		WakeDots: []string{"dot-atlas"},
	})
	if err := runner.RunTurn(ctx, "cs-group", "t-400", "连环协商", func(contracthub.HostEvent) {}); err != nil {
		t.Fatalf("封顶接力: %v", err)
	}
	if len(legs.speakers) != maxDotRelayLegs {
		t.Fatalf("棒次必须在 maxDotRelayLegs=%d 封顶，实际 %d：%v", maxDotRelayLegs, len(legs.speakers), legs.speakers)
	}
	// 首棒是 atlas（初唤醒），封顶时链上跑到第 maxDotRelayLegs-1 个。
	if legs.speakers[maxDotRelayLegs-1] != "dot-chain-"+string(rune('a'+maxDotRelayLegs-2)) {
		t.Fatalf("封顶前的最后一棒应是链上第 %d 个: %v", maxDotRelayLegs-1, legs.speakers)
	}
}
