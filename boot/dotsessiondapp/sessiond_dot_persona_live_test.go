package dotsessiondapp

import (
	"context"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/Seele/types"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// sessiond_dot_persona_live_test.go —— 同室多 Dot 人设切换的活体测试（S02+S05）：
// 抓的是**引擎请求体装配面**（arm 进 DurableHistory 的 provider 消息 = 框架下一次
// Chat 的请求体历史），不是内部函数调用的自说自话。

type personaStubArmer struct {
	mu       sync.Mutex
	sessions []string
	views    [][]types.Message
}

func (s *personaStubArmer) PrepareMainSessionHistory(sessionID string, messages []types.Message) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = append(s.sessions, sessionID)
	s.views = append(s.views, append([]types.Message(nil), messages...))
	return true
}

type personaStubPrompts struct {
	mu      sync.Mutex
	prompts []string
}

func (s *personaStubPrompts) PinSessionSystemPrompt(sessionID, prompt string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prompts = append(s.prompts, prompt)
}

type personaStubLegs struct {
	mu       sync.Mutex
	turnIDs  []string
	inputs   []string
	speakers []string
}

func (s *personaStubLegs) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turnIDs = append(s.turnIDs, turnID)
	s.inputs = append(s.inputs, input)
	s.speakers = append(s.speakers, contracthub.TurnSpeakerFromContext(ctx))
	return nil
}

func (s *personaStubArmer) view(index int) []types.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index >= len(s.views) {
		return nil
	}
	return s.views[index]
}

func messagesText(view []types.Message) string {
	var parts []string
	for _, message := range view {
		text := ""
		if message.Content != nil {
			text = *message.Content
		}
		parts = append(parts, message.Role+"|"+text)
	}
	return strings.Join(parts, "\n")
}

// buildPersonaRunner 装一台带真 store（共享分片 + Dot 注册表）的人设执行器。
func buildPersonaRunner(t *testing.T) (*dotPersonaTurnRunner, *personaStubArmer, *personaStubPrompts, *personaStubLegs) {
	t.Helper()
	dataRoot := t.TempDir()
	dots := storedot.New()
	now := time.Now().UTC()
	if err := dots.WriteDotRecord(dataRoot, storedot.DotRecord{
		SchemaVersion: storedot.SchemaVersion, UpdatedAt: now,
		Dot: storedot.Dot{ID: "dot-atlas", Name: "atlas", Status: "unbound",
			CustomPrompt: "A 的专属口径：先结论后细节"},
	}); err != nil {
		t.Fatalf("登记 dot-atlas: %v", err)
	}
	if err := dots.WriteDotRecord(dataRoot, storedot.DotRecord{
		SchemaVersion: storedot.SchemaVersion, UpdatedAt: now,
		Dot: storedot.Dot{ID: "dot-vesper", Name: "vesper", Status: "unbound",
			CustomPrompt:   "V 的专属口径：只管网关与平台",
			RoutingSummary: "网关与平台归 V；结算归 A"},
	}); err != nil {
		t.Fatalf("登记 dot-vesper: %v", err)
	}
	router, err := store.NewRouter(filepath.Join(dataRoot, "sessions-json"))
	if err != nil {
		t.Fatalf("开 store: %v", err)
	}
	t.Cleanup(func() { _ = router.Close() })
	// 共享分片：人类行 + vesper 的发言（含内部工具调用）+ atlas 的发言。
	// 与生产一致的归属载体：RoleName（逻辑角色）；tool 回执行不带归属（适配器
	// 从最近一条 assistant 声明行传播）。
	project := storeroot.ChatSessionProject("cs-group")
	rows := []store.Event{
		{Seq: 1, Role: "user", RoleName: "Alice", Content: "都把导出改快一点", CreatedAt: now},
		{Seq: 2, Role: "assistant", RoleName: "dot-vesper", Content: "收到，我负责网关侧", CreatedAt: now},
		{Seq: 3, Role: "assistant", RoleName: "dot-vesper", Content: "",
			ToolCalls: []store.EventToolCall{{ID: "c9", Name: "dot_chat_grep", Arguments: "{}"}}, CreatedAt: now},
		{Seq: 4, Role: "tool", Content: `{"hits":["内部检索细节"]}`, ToolCallID: "c9", Name: "dot_chat_grep", CreatedAt: now},
		{Seq: 5, Role: "assistant", RoleName: "dot-vesper", Content: "网关已优化", CreatedAt: now},
		{Seq: 6, Role: "assistant", RoleName: "dot-atlas", Content: "结算侧我派人去项目A", CreatedAt: now},
	}
	seq := uint64(0)
	for i := range rows {
		seq++
		rows[i].Seq = seq
	}
	if err := router.SaveCommitWorkspace(project, "cs-group", store.Commit{Events: rows}); err != nil {
		t.Fatalf("落共享分片: %v", err)
	}
	armer := &personaStubArmer{}
	prompts := &personaStubPrompts{}
	legs := &personaStubLegs{}
	runner := &dotPersonaTurnRunner{
		Inner:     legs,
		Runtime:   armer,
		Prompts:   prompts,
		Events:    router,
		Dots:      dots,
		DataRoot:  dataRoot,
		Owner:     sessiondapp.DotIdentity{ID: "dot-atlas", Name: "atlas", CustomPrompt: "A 的专属口径：先结论后细节"},
		OwnerBase: "你是 atlas，一个常驻的 Dot 管家。",
	}
	return runner, armer, prompts, legs
}

// TestSharedSessionPersonaSwitchesPerMention —— S02+S05 活体：一条投递 @ 两位
// Dot，按 @ 序串行跑两棒；每棒的人设（系统提示词）与请求体历史（投影视角）按
// 该棒 Dot 重映射，工具正文不出现在别人的视角里。
func TestSharedSessionPersonaSwitchesPerMention(t *testing.T) {
	runner, armer, prompts, legs := buildPersonaRunner(t)
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID:         "dot-atlas",
		SenderName:    "Alice",
		ChatSessionID: "cs-group",
		WakeDots:      []string{"dot-atlas", "dot-vesper"},
	})
	if err := runner.RunTurn(ctx, "cs-group", "t-100", "都把导出改快一点", func(contracthub.HostEvent) {}); err != nil {
		t.Fatalf("串行接力: %v", err)
	}

	// S05：按 @ 序串行两棒；棒次号与每棒人设主体随行。
	if strings.Join(legs.turnIDs, ",") != "t-100,t-100#p2" {
		t.Fatalf("子回合号应区分棒次: %v", legs.turnIDs)
	}
	if strings.Join(legs.speakers, ",") != "dot-atlas,dot-vesper" {
		t.Fatalf("每棒的人设主体应随 ctx 透传: %v", legs.speakers)
	}
	if len(prompts.prompts) != 2 {
		t.Fatalf("每棒都要切人设（合成提示词 %d 次）: %v", len(prompts.prompts), prompts.prompts)
	}
	if !strings.Contains(prompts.prompts[0], "A 的专属口径") || !strings.Contains(prompts.prompts[0], "你是 atlas") {
		t.Fatalf("第 1 棒应合成 owner 人设（身份包底座 + 自定义段）: %s", prompts.prompts[0])
	}
	if !strings.Contains(prompts.prompts[1], "V 的专属口径") || !strings.Contains(prompts.prompts[1], "网关与平台归 V") {
		t.Fatalf("第 2 棒应以 vesper 人设运行（dot.json 的自定义段 + 路由说明）: %s", prompts.prompts[1])
	}
	if strings.Contains(prompts.prompts[1], "A 的专属口径") {
		t.Fatalf("人设串台：vesper 的提示词里混进了 atlas 的自定义段: %s", prompts.prompts[1])
	}

	// S02：第 1 棒（atlas 视角）的请求体历史——自己的行保持 assistant，
	// vesper 的行折叠为 user [发言人: dot-vesper]，工具正文零出现。
	atlasView := messagesText(armer.view(0))
	if !strings.Contains(atlasView, "assistant|结算侧我派人去项目A") {
		t.Fatalf("atlas 自己的历史必须保持 assistant：%s", atlasView)
	}
	if !strings.Contains(atlasView, "[发言人: dot-vesper] 收到，我负责网关侧") {
		t.Fatalf("vesper 的发言必须折叠为带标注的 user 行：%s", atlasView)
	}
	if strings.Contains(atlasView, "内部检索细节") || strings.Contains(atlasView, "|tool|") {
		t.Fatalf("别人的工具正文/回执行泄漏进视角（S02 红线）：%s", atlasView)
	}
	if !strings.Contains(atlasView, "[发言人: Alice] 都把导出改快一点") {
		t.Fatalf("人类行应保留并带发言人标注：%s", atlasView)
	}

	// S02：第 2 棒（vesper 视角）——自己的行（含工具链）保持 assistant；
	// atlas 的行折叠为 user。
	vesperView := messagesText(armer.view(1))
	if !strings.Contains(vesperView, "assistant|收到，我负责网关侧") || !strings.Contains(vesperView, "assistant|网关已优化") {
		t.Fatalf("vesper 自己的历史必须保持 assistant：%s", vesperView)
	}
	if !strings.Contains(vesperView, "assistant|") || !strings.Contains(vesperView, "tool|") {
		t.Fatalf("vesper 自己的工具链（声明+回执）必须完整保留：%s", vesperView)
	}
	if !strings.Contains(vesperView, "[发言人: dot-atlas] 结算侧我派人去项目A") {
		t.Fatalf("atlas 的发言在 vesper 视角必须折叠为带标注的 user 行：%s", vesperView)
	}

	// S05：接力棒输入自带原文与棒次交代。
	if !strings.Contains(legs.inputs[1], "[多 @ 接力]") || !strings.Contains(legs.inputs[1], "第 2/2 棒") {
		t.Fatalf("接力棒输入缺接力框：%s", legs.inputs[1])
	}
	if !strings.Contains(legs.inputs[1], "都把导出改快一点") {
		t.Fatalf("接力棒输入必须自带原文（每棒自含）：%s", legs.inputs[1])
	}

	// arm 的目标会话必须一直是本会话（投影只影响本回合请求）。
	if strings.Join(armer.sessions, ",") != "cs-group,cs-group" {
		t.Fatalf("投影 arm 目标会话漂移: %v", armer.sessions)
	}
}

// TestPersonaRunnerPassesThroughWithoutWakeDots —— 无仲裁列表的投递（直聊旧路径）
// 逐字直通：不切人设、不投影、不派生子回合。
func TestPersonaRunnerPassesThroughWithoutWakeDots(t *testing.T) {
	runner, armer, prompts, legs := buildPersonaRunner(t)
	if err := runner.RunTurn(context.Background(), "s-direct", "t-1", "普通直聊回合", func(contracthub.HostEvent) {}); err != nil {
		t.Fatalf("直通: %v", err)
	}
	if len(legs.turnIDs) != 1 || legs.turnIDs[0] != "t-1" || len(legs.inputs) != 1 || legs.inputs[0] != "普通直聊回合" {
		t.Fatalf("无 WakeDots 必须逐字直通: %+v", legs)
	}
	if len(prompts.prompts) != 0 || len(armer.sessions) != 0 {
		t.Fatalf("直通路径不得切人设/不得投影: prompts=%d arms=%d", len(prompts.prompts), len(armer.sessions))
	}
}

// TestPersonaRunnerFailsClosedOnUnknownDot —— 唤醒了注册表里不存在的 Dot：
// 显式失败（第 1 棒前），绝不以宿主默认人设冒名顶替。
func TestPersonaRunnerFailsClosedOnUnknownDot(t *testing.T) {
	runner, _, _, legs := buildPersonaRunner(t)
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		ChatSessionID: "cs-group",
		WakeDots:      []string{"dot-ghost"},
	})
	err := runner.RunTurn(ctx, "cs-group", "t-2", "hi", func(contracthub.HostEvent) {})
	if err == nil || !strings.Contains(err.Error(), "不在注册表中") {
		t.Fatalf("未知 Dot 必须显式失败: %v", err)
	}
	if len(legs.turnIDs) != 0 {
		t.Fatalf("失败棒不得留下子回合: %v", legs.turnIDs)
	}
}
