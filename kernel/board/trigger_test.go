package board

// HEADER-trigger_test.go

import (
	"testing"
)

// project_board_hook_modes_test.go — 钉住触发档名的**词表唯一性**（M3 装配侧）。
//
// 两处要说同一件事：
//   - `ProjectBoardHookModes()` 是**装配期校验**用的词表（配置里拼错的名字要让启动
//     显式失败，而不是被 TriggerFor 的默认档兜成"看起来生效"）；
//   - `projectBoardTriggerTable` 是**运行时判据**（档名 → 命中集合）。
//
// 两者一旦分家，就会出现"配置里能写、运行时不认"（或反过来）这种只能靠读代码才能
// 发现的缝。这条用例把"恰好同一个集合"钉成不变量。

func TestProjectBoardHookModeVocabularyMatchesTable(t *testing.T) {
	modes := ProjectBoardHookModes()
	if len(modes) == 0 {
		t.Fatal("触发档名词表为空")
	}
	seen := make(map[string]struct{}, len(modes))
	for _, mode := range modes {
		if _, duplicated := seen[mode]; duplicated {
			t.Fatalf("档名 %q 在词表里出现两次", mode)
		}
		seen[mode] = struct{}{}
		if _, ok := projectBoardTriggerTable[mode]; !ok {
			t.Fatalf("档名 %q 在词表里，运行时判据表里却没有", mode)
		}
	}
	if len(seen) != len(projectBoardTriggerTable) {
		t.Fatalf("词表 %d 项、判据表 %d 项，二者必须恰好同一个集合（%v）",
			len(seen), len(projectBoardTriggerTable), modes)
	}

	// 装配期校验的判据就是这份词表：缺省档（空串）**不在**词表里（它由装配门补成
	// todo_list），而词表里的每一档都必须能被 TriggerFor 认下。
	if _, ok := seen[""]; ok {
		t.Fatal("空串是「未配置」，不是词表里的档名")
	}
	for _, mode := range modes {
		trigger := TriggerFor(mode)
		switch mode {
		case ProjectBoardHookModeOff:
			if !trigger.Off() {
				t.Fatal("off 档必须什么都不触发")
			}
		default:
			if trigger.Off() {
				t.Fatalf("%s 档不该是空触发面", mode)
			}
		}
	}

	// 默认档（缺省与未知都落到它）必须命中最典型的那两个动作、且不命中任意工具。
	defaultTrigger := TriggerFor("")
	if !defaultTrigger.Matches("todo_add") || !defaultTrigger.Matches("task_complete") {
		t.Fatal("缺省档（todo_list）必须命中 todo/task 族")
	}
	if defaultTrigger.Matches("read_file") {
		t.Fatal("缺省档不该命中普通读工具（否则等于 tool_complete 档）")
	}
}

// 团队看板的变更面必须在默认档里（2026-10-30 现场实测的必然事件）。
//
// 投影的唯一写入口是 `ProjectBoardSyncer.OnToolComplete`，它对不在触发面里的工具名
// **直接返回、不标脏**。默认档此前只收 todo/task 族，于是 `team_work` / `team_dispatch`
// 改了活之后 teamwork.jsonl 一行都不追加——实测 mtime 不动、行数不变，等 5 秒也不会，
// 直到下一次 todo_* 把它撞醒。用户看到的就是"派出活之后面板没更新"。
//
// 这条用例钉两头：
//  1. **变更面**（team_* 里会改看板的那些）必须命中；
//  2. **读面**（team_context / team_items / team_join / team_message）不得命中——
//     收进来只会制造无谓唤醒，靠指纹去重兜住等于用去重掩盖错配。
func TestDefaultTriggerCoversTeamworkMutations(t *testing.T) {
	defaultTrigger := TriggerFor("")
	for _, name := range []string{
		"goal_plan", "goal_work", "goal_item", "goal_milestone", "subagent_dispatch",
		"subagent_accept", "subagent_fail", "subagent_recover", "goal_close",
	} {
		if !defaultTrigger.Matches(name) {
			t.Fatalf("默认档漏掉团队变更动作 %q：看板会静默停在旧状态（必然事件，不是抖动）", name)
		}
	}
	for _, name := range []string{"subagent_context", "subagent_items", "goal_join", "subagent_message"} {
		if defaultTrigger.Matches(name) {
			t.Fatalf("%q 是团队读面，不该进触发面（无谓唤醒）", name)
		}
	}
}
