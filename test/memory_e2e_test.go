package test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	boot "github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

// memory_e2e_test.go — 长期记忆的端到端：模型**真的**通过工具面把项目记忆与全局记忆
// 写进两条不同的 `.seelex` 落点，并且**只**经由工具面（不是装配注入）。
//
// 这条用例走的是产品那条链：模型发起 memory_write → 框架分发 → 权限面放行 → handler
// （boot.RegisterMemoryTools 的适配器）→ scope 解析成 `<…>/.seelex` → store/memory 的
// 追加式账本 + 确定性渲染件。
//
// 三个断言各有分工：
//  1. 两个作用域落到**两个不同目录**（项目根 vs agent 数据根）——这是用户口径的落点；
//  2. 渲染件 `MEMORY.md` 真的出现在盘上（人能直接读，外部 agent 也能读）；
//  3. 第一个 provider 请求里**没有**记忆正文——记忆是按需读的工具面，不是前缀注入。
//     这一条同时钉住"没动纪元法"：上下文里的相关记忆纪元表（memory_update）与这份
//     长期记忆是两条独立的路，本用例不参与它、也不影响它。

const (
	memoryE2EProjectMarker = "项目记忆端到端标记 a71c"
	memoryE2EGlobalMarker  = "全局记忆端到端标记 b93f"
)

func memoryE2EWriteArgs(scope, id, title, body string) string {
	encoded, err := json.Marshal(map[string]string{
		"scope": scope, "id": id, "title": title, "body": body,
	})
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func TestLongTermMemoryEndToEndThroughToolFace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	projectRoot := t.TempDir()
	// agent 数据根与项目根**故意分开**：这一条要证明两个作用域真的落在两处。
	dataRoot := filepath.Join(t.TempDir(), ".seelex")

	provider := newProjectBoardE2EServer(t)
	accountsPath := projectBoardAccountsFor(t, provider.URL, projectRoot)
	harness := newFullChainHarnessWithLimits(t, accountsPath, projectRoot, 30*time.Second, true, limit.Limits{})

	// 项目作用域的落点来自**会话绑定的工作区根**：先绑一个真实工作区，
	// 再断言生产解析器给出的就是它（没绑定就没有落点）。
	viewStateSnapshot := viewSnapshot(t, harness.components.Session.Snapshot)
	viewSession := viewStateSnapshot.Session.ID
	workspace, err := harness.workspaces.Create("memory-e2e", projectRoot, "")
	if err != nil {
		t.Fatalf("建工作区: %v", err)
	}
	harness.workspaces.BindSession(viewSession, workspace.ID)
	if root := harness.components.Execution.ProjectBoard.ProjectRootFor(viewSession); strings.TrimSpace(root) != projectRoot {
		t.Fatalf("会话没有绑定到预期项目根：%q（want %q）", root, projectRoot)
	}

	// 按生产装配挂记忆工具面（本用例要打的正是这四把）。
	boot.RegisterMemoryTools(harness.runtime, harness.app, dataRoot)

	provider.setScript(
		projectBoardE2EScript{
			tool: "memory_write",
			args: memoryE2EWriteArgs("project", "e2e-project", "项目约定", memoryE2EProjectMarker),
		},
		projectBoardE2EScript{
			tool: "memory_write",
			args: memoryE2EWriteArgs("global", "e2e-global", "全局偏好", memoryE2EGlobalMarker),
		},
		projectBoardE2EScript{},
	)
	if err := harness.components.Conversation.Submission.Submit(ctx,
		"请把两条记忆分别写进项目作用域与全局作用域，然后只回复『好』。"); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := harness.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("turn did not become idle: %v", err)
	}
	settledSnapshot := viewSnapshot(t, harness.components.Session.Snapshot)
	if snapshot := settledSnapshot; snapshot.Chat.Error != "" {
		t.Fatalf("turn failed: %s", snapshot.Chat.Error)
	}

	// ① 两个作用域各自落到自己的目录。
	projectBase := filepath.Join(projectRoot, ".seelex")
	projectKnown := storememory.MarkdownPath(projectBase, storememory.ScopeProject)
	globalKnown := storememory.MarkdownPath(dataRoot, storememory.ScopeGlobal)
	projectMarkdown, err := os.ReadFile(projectKnown)
	if err != nil {
		t.Fatalf("项目记忆渲染件没落盘（%s）: %v", projectKnown, err)
	}
	if !strings.Contains(string(projectMarkdown), memoryE2EProjectMarker) {
		t.Fatalf("项目记忆渲染件里没有正文:\n%s", projectMarkdown)
	}
	globalMarkdown, err := os.ReadFile(globalKnown)
	if err != nil {
		t.Fatalf("全局记忆渲染件没落盘（%s）: %v", globalKnown, err)
	}
	if !strings.Contains(string(globalMarkdown), memoryE2EGlobalMarker) {
		t.Fatalf("全局记忆渲染件里没有正文:\n%s", globalMarkdown)
	}
	// 串味检查：项目那份里不许出现全局标记，反之亦然。
	if strings.Contains(string(projectMarkdown), memoryE2EGlobalMarker) {
		t.Fatal("全局记忆串进了项目作用域")
	}
	if strings.Contains(string(globalMarkdown), memoryE2EProjectMarker) {
		t.Fatal("项目记忆串进了全局作用域")
	}

	// ② 账本是追加式的：两条各一行。
	for _, ledger := range []string{
		storememory.LedgerPath(projectBase, storememory.ScopeProject),
		storememory.LedgerPath(dataRoot, storememory.ScopeGlobal),
	} {
		data, err := os.ReadFile(ledger)
		if err != nil {
			t.Fatalf("账本没落盘（%s）: %v", ledger, err)
		}
		if rows := strings.Count(strings.TrimSpace(string(data)), "\n") + 1; rows != 1 {
			t.Fatalf("%s 行数 = %d, want 1", ledger, rows)
		}
	}

	// ③ 记忆不是前缀注入：第一个请求里不该有正文；最后一个请求里带着工具回执。
	bodies := provider.recorded()
	if len(bodies) < 3 {
		t.Fatalf("记录到 %d 个 provider 请求，希望 >= 3（两次工具轮 + 终答轮）", len(bodies))
	}
	if strings.Contains(string(bodies[0]), memoryE2EProjectMarker) {
		t.Fatal("第一个请求里就带着记忆正文：记忆不该被装配注入（它按需读）")
	}
	last := string(bodies[len(bodies)-1])
	// 请求体里的工具结果是被转义过的 JSON（`\"action\":\"add\"`），所以这里只认
	// 不带引号的字段名——检查的是"回执真的回到了模型可见的上下文"。
	if !strings.Contains(last, "action") || !strings.Contains(last, "seq") {
		t.Fatalf("工具回执没有回到模型可见的请求里（端到端断了）：%s", clipForFailure(last, 600))
	}
}
