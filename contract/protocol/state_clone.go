package model

// state_clone.go —— Snapshot / RuntimeState / 看板视图的深拷贝族（从 state.go 整块搬出，只搬不改）。
//
// 为什么单独成文件：state.go 已超 `contract/architecture_test.go` 的行数冻结预算（1352 > 1233），
// 而这一族是内聚的纯复制逻辑、与契约字段声明无耦合——按"长大先拆"把整块挪出来，
// 不改任何函数体、不改预算表。

import (
	"encoding/json"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// CloneSnapshot returns an independent copy suitable for concurrent readers.
func CloneSnapshot(snapshot Snapshot) Snapshot {
	copySnapshot := snapshot
	copySnapshot.Session.ForkedFrom = CloneSessionForkRef(snapshot.Session.ForkedFrom)
	copySnapshot.Sessions = append([]SessionInfo(nil), snapshot.Sessions...)
	if snapshot.SessionWorkspaces != nil {
		copySnapshot.SessionWorkspaces = make(map[string]string, len(snapshot.SessionWorkspaces))
		for sessionID, workspaceID := range snapshot.SessionWorkspaces {
			copySnapshot.SessionWorkspaces[sessionID] = workspaceID
		}
	}
	if snapshot.CurrentWorkspace != nil {
		workspace := *snapshot.CurrentWorkspace
		copySnapshot.CurrentWorkspace = &workspace
	}
	copySnapshot.Conversation = append([]Message(nil), snapshot.Conversation...)
	copySnapshot.ReadFiles = append([]ReadFileRef(nil), snapshot.ReadFiles...)
	copySnapshot.ReviewRequest = dto.CloneReviewRequest(snapshot.ReviewRequest)
	if snapshot.Task != nil {
		task := *snapshot.Task
		task.ContextCompactions = append([]ContextCompaction(nil), snapshot.Task.ContextCompactions...)
		copySnapshot.Task = &task
	}
	if copySnapshot.Conversation == nil {
		copySnapshot.Conversation = []Message{} // 确保 JSON 序列化为 [] 而非 null
	}
	// 标量字段 (HistoryOffset, TotalMessages, HasMoreHistory) 已值拷贝
	for index := range copySnapshot.Conversation {
		if copySnapshot.Conversation[index].Tool != nil {
			tool := *copySnapshot.Conversation[index].Tool
			copySnapshot.Conversation[index].Tool = &tool
		}
	}
	copySnapshot.Runtime = CloneRuntimeState(snapshot.Runtime)
	if snapshot.Interaction != nil {
		interaction := *snapshot.Interaction
		interaction.Options = append([]InteractionOption(nil), snapshot.Interaction.Options...)
		copySnapshot.Interaction = &interaction
	}
	return copySnapshot
}

// CloneSessionForkRef 返回会话血缘的独立副本。
func CloneSessionForkRef(ref *SessionForkRef) *SessionForkRef {
	if ref == nil {
		return nil
	}
	copyRef := *ref
	return &copyRef
}

// CloneRuntimeState returns an independent copy of mutable runtime slices.
func CloneRuntimeState(runtime RuntimeState) RuntimeState {
	copyRuntime := runtime
	copyRuntime.VisibleTools = append([]Tool(nil), runtime.VisibleTools...)
	copyRuntime.Skills = append([]SkillInfo(nil), runtime.Skills...)
	copyRuntime.Plugins = append([]PluginInfo(nil), runtime.Plugins...)
	copyRuntime.Accounts = append([]AccountInfo(nil), runtime.Accounts...)
	copyRuntime.PermissionProfiles = append([]dto.PermissionProfileInfo(nil), runtime.PermissionProfiles...)
	copyRuntime.TodoItems = append([]dto.TodoItem(nil), runtime.TodoItems...)
	copyRuntime.ActiveSkills = append([]string(nil), runtime.ActiveSkills...)
	if runtime.ContextCache != nil {
		cache := *runtime.ContextCache
		cache.LastChanged = append([]string(nil), runtime.ContextCache.LastChanged...)
		copyRuntime.ContextCache = &cache
	}
	if runtime.GoalGovernance != nil {
		goalView := *runtime.GoalGovernance
		copyRuntime.GoalGovernance = &goalView
	}
	copyRuntime.ScheduledTasks = append([]dto.ScheduledTaskStatus(nil), runtime.ScheduledTasks...)
	copyRuntime.ScheduledCommands = append([]dto.ScheduledCommandInfo(nil), runtime.ScheduledCommands...)
	copyRuntime.InputSuggestions = append([]dto.Suggestion(nil), runtime.InputSuggestions...)
	if runtime.Plan != nil {
		planCopy := *runtime.Plan
		planCopy.Nodes = clonePlanNodes(runtime.Plan.Nodes)
		planCopy.Edges = append([]dto.PlanEdge(nil), runtime.Plan.Edges...)
		copyRuntime.Plan = &planCopy
	}
	copyRuntime.SubAgentTree = cloneSubAgentTree(runtime.SubAgentTree)
	copyRuntime.SubagentLists = cloneRawMessages(runtime.SubagentLists)
	copyRuntime.WorkTable = CloneWorkItems(runtime.WorkTable)
	copyRuntime.Boards = CloneBoardSnapshots(runtime.Boards)
	copyRuntime.WorkTableBatches = CloneWorkTableBatches(runtime.WorkTableBatches)
	copyRuntime.TeamworkBoard = CloneTeamworkBoardView(runtime.TeamworkBoard)
	return copyRuntime
}

// CloneTeamworkBoardView 深拷贝团队看板投影：切片**与元素内嵌的切片**都要独立。
// 快照是并发读者的共享值，浅拷贝会让前端读到一半的写（work_items[].depends_on /
// milestones[].depends_on 这类内嵌切片最容易被漏掉——外层切片换新、内层仍指向同一
// 底层数组）。
func CloneTeamworkBoardView(view *dto.TeamworkBoardView) *dto.TeamworkBoardView {
	if view == nil {
		return nil
	}
	cloned := *view
	cloned.Members = append([]dto.TeamworkMemberView(nil), view.Members...)
	for index, member := range view.Members {
		// 装配两格也要独立：Plugins 是内嵌切片（同 depends_on 那一类），Assembly 是
		// **指针**（浅拷贝就是两个读者共享同一条读数，其中一人改一下两边都变）。
		cloned.Members[index].Plugins = append([]string(nil), member.Plugins...)
		if member.Assembly != nil {
			assembly := *member.Assembly
			assembly.Plugins = append([]string(nil), member.Assembly.Plugins...)
			assembly.PluginFaceMissing = append([]string(nil), member.Assembly.PluginFaceMissing...)
			cloned.Members[index].Assembly = &assembly
		}
	}
	if view.Milestones != nil {
		cloned.Milestones = make([]dto.TeamworkMilestoneView, len(view.Milestones))
		for index, milestone := range view.Milestones {
			cloned.Milestones[index] = milestone
			cloned.Milestones[index].DependsOn = append([]string(nil), milestone.DependsOn...)
			cloned.Milestones[index].Required = append([]string(nil), milestone.Required...)
		}
	}
	if view.WorkItems != nil {
		cloned.WorkItems = make([]dto.TeamworkWorkItemView, len(view.WorkItems))
		for index, item := range view.WorkItems {
			cloned.WorkItems[index] = item
			cloned.WorkItems[index].DependsOn = append([]string(nil), item.DependsOn...)
		}
	}
	cloned.Jobs = append([]dto.TeamworkJobView(nil), view.Jobs...)
	cloned.Events = append([]dto.TeamworkEventView(nil), view.Events...)
	return &cloned
}

// CloneWorkTableBatches 深拷贝批次头（Counts map 必须独立，避免并发读者
// 与写入者共享同一 map）。
func CloneWorkTableBatches(batches []WorkTableBatch) []WorkTableBatch {
	if len(batches) == 0 {
		return nil
	}
	cloned := append([]WorkTableBatch(nil), batches...)
	for index := range cloned {
		if batches[index].Counts != nil {
			counts := make(map[string]int, len(batches[index].Counts))
			for key, value := range batches[index].Counts {
				counts[key] = value
			}
			cloned[index].Counts = counts
		}
	}
	return cloned
}

// cloneSubAgentTree 深拷贝子代理树投影（快照克隆不改旧快照的契约）。
func cloneSubAgentTree(nodes []dto.SubAgentTreeNode) []dto.SubAgentTreeNode {
	if len(nodes) == 0 {
		return nil
	}
	cloned := append([]dto.SubAgentTreeNode(nil), nodes...)
	for index := range cloned {
		cloned[index].Children = cloneSubAgentTree(nodes[index].Children)
	}
	return cloned
}

// cloneRawMessages 深拷贝原样 JSON 切片：外层切片与每段底层字节都必须独立
// （快照是并发读者的共享值，浅拷贝会让克隆方与源快照共用同一段字节）。
func cloneRawMessages(values []json.RawMessage) []json.RawMessage {
	if len(values) == 0 {
		return nil
	}
	cloned := make([]json.RawMessage, len(values))
	for index, value := range values {
		cloned[index] = append(json.RawMessage(nil), value...)
	}
	return cloned
}

func clonePlanNodes(nodes []PlanNode) []PlanNode {
	if len(nodes) == 0 {
		return nil
	}
	cloned := append([]PlanNode(nil), nodes...)
	for index := range cloned {
		cloned[index].Children = clonePlanNodes(nodes[index].Children)
		if nodes[index].Events != nil {
			cloned[index].Events = append([]PlanNodeEventInfo(nil), nodes[index].Events...)
		}
		if nodes[index].ToolEvents != nil {
			cloned[index].ToolEvents = append([]SubagentToolEvent(nil), nodes[index].ToolEvents...)
		}
	}
	return cloned
}
