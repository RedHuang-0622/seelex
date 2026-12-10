package dotsessiondapp

import (
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"strings"
	"testing"

	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
)

// sessiond_dot_pending_test.go —— D4 宿主归并判据：缓冲里有静默期消息时，
// 回合输入前缀归并块（随回合一起落正式分片，LLM 完整理解前文）；空缓冲
// 字节不变；幂等（归并后缓冲清空）。
func TestMergePendingChatContextPrefixesInput(t *testing.T) {
	dataRoot := t.TempDir()
	store := chatstore.New()
	if err := store.AppendPendingContext(dataRoot, "cs-group", chatstore.PendingContextEntry{
		SenderName: "Alice", Text: "大家先把登录页超时改成 30 分钟",
	}); err != nil {
		t.Fatalf("入账: %v", err)
	}
	if err := store.AppendPendingContext(dataRoot, "cs-group", chatstore.PendingContextEntry{
		SenderName: "Bob", Text: "收到",
	}); err != nil {
		t.Fatalf("入账 2: %v", err)
	}
	merged, err := mergePendingChatContext(dataRoot, "cs-group", "@Dot-总管 结合上面那条安排人改了")
	if err != nil {
		t.Fatalf("归并: %v", err)
	}
	if !strings.Contains(merged, "群聊静默期消息") || !strings.Contains(merged, "Alice：大家先把登录页超时改成 30 分钟") {
		t.Fatalf("归并块缺静默期消息：%s", merged)
	}
	if !strings.HasSuffix(merged, "@Dot-总管 结合上面那条安排人改了") {
		t.Fatalf("本次消息必须在归并块之后：%s", merged)
	}
	// 幂等：归并即清空，再来一次字节不变。
	again, err := mergePendingChatContext(dataRoot, "cs-group", "第二条消息")
	if err != nil || again != "第二条消息" {
		t.Fatalf("空缓冲必须字节不变（幂等）：%q err=%v", again, err)
	}
}

// TestDotSessionSystemPromptNeverContainsOwnershipDigests —— 零注入门禁（§5）：
// 主观 DreamDigest 的字节绝不出现在 Dot 会话的系统提示词或对话前缀里。
// 摘要的唯一出口是工具结果（dot_session_digest_lookup / inspect），消费方按需读取。
func TestDotSessionSystemPromptNeverContainsOwnershipDigests(t *testing.T) {
	digest := "私聊敲定登录超时=30分钟，token 刷新口径悬而未决"
	base := "你是 atlas，一个常驻的 Dot 管家。"
	dot := sessiondapp.DotIdentity{
		ID: "dot-1", Name: "atlas",
		CustomPrompt:   "回复保持简短",
		RoutingSummary: "结算走项目A，平台走项目B",
	}
	prompt := sessiondapp.ComposeDotStewardPrompt(base, dot)
	if strings.Contains(prompt, digest) {
		t.Fatal("主观摘要字节泄漏进系统提示词（零注入门禁红线）")
	}
	if !strings.Contains(prompt, "回复保持简短") || !strings.Contains(prompt, "结算走项目A") {
		t.Fatalf("身份包合成被破坏：%s", prompt)
	}
	// 提示词词法面确实不含任何摘要注入通道：compose 只吃 (base, sessiondapp.DotIdentity)，
	// DigestContentHash/SubjectiveDreamDigest 不在入参形状里——结构性保证。
}
