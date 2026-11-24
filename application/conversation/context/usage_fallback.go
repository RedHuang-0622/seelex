package context

import (
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelcontext "github.com/RedHuang-0622/seelex/kernel/context"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

const fallbackBoardRowEnvelopeTokens = 4

// UsageFallbackInput supplies the restored session inputs needed to compute a
// ContextUsageView when no turn has been assembled in the current process yet.
type UsageFallbackInput struct {
	SessionID    string
	SystemPrompt string
	Tools        []model.Tool
	History      []contract.EngineMessage
	Runtime      any
	Tasks        *task_context.Coordinator
	BoardReader  interface {
		BoardsSnapshot(sessionID string) []model.BoardSnapshot
	}
}

// ComputeContextUsageView computes a ContextUsageView from restored session
// state using the same zone and budget rules as kernel/context.
func ComputeContextUsageView(in UsageFallbackInput) *dto.ContextUsageView {
	if strings.TrimSpace(in.SessionID) == "" || in.Tasks == nil || in.Runtime == nil {
		return nil
	}
	fixedTokens := in.Tasks.CountFixedTokens(in.SystemPrompt, in.Tools)
	toolSchemaTokens := fixedTokens - in.Tasks.CountFixedTokens(in.SystemPrompt, nil)
	budget := task_context.ContextBudgetFor(in.Runtime).ForFixed(fixedTokens)
	estimated := in.Tasks.CountRequestTokens(in.SystemPrompt, in.History, "", in.Tools)

	zones := kernelcontext.ContextZones(in.SystemPrompt, in.History, "", func(
		sys string,
		hist []contract.EngineMessage,
		input string,
		t []model.Tool,
	) int {
		return in.Tasks.CountRequestTokens(sys, hist, input, t)
	})
	byKind := make(map[string]kernelcontext.ContextZone, len(zones))
	for _, zone := range zones {
		byKind[zone.Kind] = zone
	}
	stable := byKind[kernelcontext.ZoneStable]
	compacted := byKind[kernelcontext.ZoneCompacted]
	protected := byKind[kernelcontext.ZoneProtected]
	tail := byKind[kernelcontext.ZoneTail]
	input := byKind[kernelcontext.ZoneInput]

	usageZones := []dto.ContextUsageZone{
		{Kind: kernelcontext.UsageZoneSystem, Tokens: stable.Tokens, Messages: stable.Messages, Injected: true, Source: "estimated"},
		{Kind: kernelcontext.UsageZoneCompacted, Tokens: compacted.Tokens, Messages: compacted.Messages, Injected: true, Source: "estimated"},
		{Kind: kernelcontext.UsageZoneToolSchema, Tokens: toolSchemaTokens, Injected: true, Source: "estimated"},
		{Kind: kernelcontext.UsageZoneHistory, Tokens: protected.Tokens + tail.Tokens, Messages: protected.Messages + tail.Messages, Injected: true, Source: "estimated"},
		{Kind: kernelcontext.UsageZoneCurrentInput, Tokens: input.Tokens, Messages: input.Messages, Injected: true, Source: "estimated"},
	}
	var boards []model.BoardSnapshot
	if in.BoardReader != nil {
		boards = in.BoardReader.BoardsSnapshot(in.SessionID)
	}
	if boardZone := computeBoardUsageZone(in.Tasks, boards); boardZone != nil {
		usageZones = append(usageZones, *boardZone)
	}

	compactSeq, actual, _ := in.Tasks.ContextUsageFactsFor(in.SessionID)
	return &dto.ContextUsageView{
		Available:     true,
		Window:        budget.Window,
		Budget:        budget.Budget,
		HardLine:      budget.HardThreshold,
		TargetLine:    budget.TargetAfterCompaction,
		SafetyGap:     budget.SafetyReserve,
		OutputReserve: budget.OutputReserve,
		CompactSeq:    compactSeq,
		Estimated:     estimated,
		Actual:        actual,
		Counter:       in.Tasks.TokenCounterName(),
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
		Zones:         usageZones,
	}
}

func computeBoardUsageZone(tasks *task_context.Coordinator, snapshots []model.BoardSnapshot) *dto.ContextUsageZone {
	texts := make([]string, 0, len(snapshots)*4)
	for _, board := range snapshots {
		for _, item := range board.Rows {
			texts = append(texts, item.Task+"\n"+item.Description)
		}
	}
	if len(texts) == 0 {
		return nil
	}
	return &dto.ContextUsageZone{
		Kind:     kernelcontext.UsageZoneBoard,
		Tokens:   tasks.CountTextTokens(strings.Join(texts, "\n")) + fallbackBoardRowEnvelopeTokens*len(texts),
		Messages: len(texts),
		Injected: false,
		Source:   "estimated",
	}
}
