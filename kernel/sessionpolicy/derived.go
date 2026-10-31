package switching

// derived.go —— 「谁是派生会话、派生会话号长什么样」这条判据（目录可见性用）。
//
// 落点说明：会话号的**生成方**在这里（draft.go 的 NewDraftSessionID 与
// DraftSessionIDPrefix），判据跟着生成方走，这样上面两层不必各自认一遍形态：
//   - kernel/session 的目录投影（sessionCatalogProject / catalogRootRows）；
//   - application/session/viewstate 的**活体补行**（WithLiveSessionRowsLocked：
//     进程内已跑起来、还没落盘的会话要立刻在列表里有一行）。
//
// 背景（2026-10-30 用户口径）：子代理的会话（teammate 的角色会话、teamwork 的
// 「一个 Work Item 一个 Session」）会像主会话一样落盘、也像主会话一样跑在进程内，
// 于是两处都会把它当"一个会话"列进**左侧会话列表**——列表里多出条目，点进去又
// 读不到像样的正文（它们是执行面，不是用户开的对话）。用户要的口径是：
// **子代理会话不进左侧列表**，只在工作台的 Work Item 执行会话子页 / 成员入口里
// 按会话号读（ConversationView / WorkItemExecution / TeammateSessionLive 都不走目录）。
//
// 判据只认**会话号形态**，不查绑定、不读存储：
//
//	根会话 = 用户能当「一个会话」打开的一级会话，两种生成形态各只有一处：
//	  ① 连字符：`<前缀>-<UnixNano>-<序号>`（本包的 NewDraftSessionID；
//	     前缀 = DraftSessionIDPrefix）
//	  ② 下划线：`<前缀>_<UnixNano>[_<序号>]`
//	     （application/assembly.newGeneratedSessionID：fork_ / ws_ / sched_；
//	      另有 engine 的 `sess_<UnixNano>`）
//
//	派生会话 = **根会话号后面再接 `-<后缀>`**：
//	  - teamwork 的 Work Item 会话：`<main>-<team>-<role>-wi-<item>`
//	    （teamwork.WorkItemSessionID = derive(main, team, role) + "-wi-" + item）
//	  - teammate 角色会话：`<main>-<team>-<role>`
//
// 为什么用形态而不是绑定解析（此前那条 `ResolveDerivedProject` 的路子）：绑定只回答
// "父会话归哪个项目"，父会话自己没绑定时它答"不知道"，派生会话就漏回目录——未关联
// 格里攒的正是这批。形态判据对"父会话有没有绑定"免疫。
//
// 失败方向是安全的：形态漏判时派生会话退回修复前的样子（在列表里可见），
// 不会因为判据认错而让**根会话**消失——反向误判要求"根会话号里还有 `-`"，
// 而两种根的生成形态都定长，做不到。

import "strings"

// IsDerivedSessionID 报告 sessionID 是不是派生会话（根会话号 + `-<后缀>`）。
//
// 空串恒为 false（没有会话号就没有归属，调用方按普通行处理）。
func IsDerivedSessionID(sessionID string) bool {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return false
	}
	// 由长到短逐段收缩：第一个落在根形态上的前缀就是父会话号。
	for {
		cut := strings.LastIndexByte(id, '-')
		if cut <= 0 {
			return false
		}
		id = id[:cut]
		if isRootSessionID(id) {
			return true
		}
	}
}

// isRootSessionID 报告 id 是否落在两种根会话号形态之一上。
func isRootSessionID(id string) bool {
	if id == "" {
		return false
	}
	if strings.ContainsRune(id, '_') {
		// 下划线形态：<字母前缀>_<数字>[_<数字>]
		parts := strings.Split(id, "_")
		if len(parts) < 2 || len(parts) > 3 || !allLetters(parts[0]) {
			return false
		}
		for _, part := range parts[1:] {
			if !allDigits(part) {
				return false
			}
		}
		return true
	}
	// 连字符形态：<字母前缀>-<数字>-<数字>（恰好三段：序号是最末一段）
	parts := strings.Split(id, "-")
	if len(parts) != 3 || !allLetters(parts[0]) {
		return false
	}
	return allDigits(parts[1]) && allDigits(parts[2])
}

func allLetters(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
