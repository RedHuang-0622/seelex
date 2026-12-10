package dotsessiondapp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/kernel/dream"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storedream "github.com/RedHuang-0622/seelex/store/dream"
)

const maxOwnershipDigestRunes = 1200

func refreshDotOwnershipDigestsHook(ctx context.Context, sessions dream.SessionSource, qc sessiondapp.DotDigestChat, dataRoot, dotID string, target dream.Target) error {
	return RefreshDotOwnershipDigests(ctx, sessions, qc, storedot.New(), dataRoot, dotID, target)
}

// RefreshDotOwnershipDigests 是 Dream 周期尾的主观摘要刷新链（M6 先下沉出共享内核，
// 2026-12-11 归位 boot/dotsessiondapp；非 dot 入口因此不再链接 store/dot）。
func RefreshDotOwnershipDigests(ctx context.Context, sessions dream.SessionSource, qc sessiondapp.DotDigestChat, dotStore *storedot.Store, dataRoot, dotID string, target dream.Target) error {
	if qc == nil || dotStore == nil {
		return errors.New("dream: 主观摘要刷新缺少对话面或所有权存储")
	}
	state, err := storedream.LoadState(target.BaseDir, target.Scope)
	if err != nil {
		return err
	}
	if len(state.ProcessedSessions) == 0 {
		return nil
	}
	ids := make([]string, 0, len(state.ProcessedSessions))
	for id := range state.ProcessedSessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, sessionID := range ids {
		mark := state.ProcessedSessions[sessionID]
		if err := dotStore.EnsureOwnership(dataRoot, storedot.Ownership{
			DotID: dotID, SessionID: sessionID, Role: storedot.RoleOwner, Recorded: true,
			Grants: []string{storedot.GrantRead, storedot.GrantSpeak, storedot.GrantDispatch, storedot.GrantManage},
		}); err != nil {
			return err
		}
		transcript, err := sessions.ReadTranscript(ctx, target, sessionID)
		if err != nil {
			return fmt.Errorf("dream: 读回会话 %s 以提炼主观摘要失败: %w", sessionID, err)
		}
		digest, err := qc.CompleteDigest(ctx,
			dotDigestSystemPrompt(dotID),
			dotDigestUserPrompt(dotID, sessionID, renderTranscriptForDigest(transcript)))
		if err != nil {
			return fmt.Errorf("dream: 会话 %s 的主观摘要提取失败: %w", sessionID, err)
		}
		digest = strings.TrimSpace(digest)
		if runes := []rune(digest); len(runes) > maxOwnershipDigestRunes {
			digest = string(runes[:maxOwnershipDigestRunes]) + "…（截断）"
		}
		if err := dotStore.UpdateOwnershipDigest(dataRoot, dotID, sessionID, mark.ContentHash, mark.HeadSeq, digest); err != nil {
			return err
		}
	}
	return nil
}

func dotDigestSystemPrompt(dotID string) string {
	return "你是数据根里 Dot「" + dotID + "」的记忆管家。请按这个 Dot 的职责视角，" +
		"把给定聊天记录提炼成 3-6 行的高密度导航摘要：只留决定、口径、待办与悬而未决的问题，" +
		"不写客套话。这段摘要只会被该 Dot 之后的跨会话检索工具读取，绝不注入聊天上下文。"
}

func dotDigestUserPrompt(dotID, sessionID, transcript string) string {
	return "Dot=" + dotID + "\n会话=" + sessionID + "\n聊天记录：\n" + transcript
}

func renderTranscriptForDigest(transcript dream.SessionTranscript) string {
	var b strings.Builder
	for _, frame := range transcript.CompactFrames {
		if text := strings.TrimSpace(frame.Chapter2); text != "" {
			b.WriteString("[压缩帧] ")
			b.WriteString(text)
			b.WriteString("\n")
		}
	}
	for _, ev := range transcript.Events {
		role := strings.ToLower(strings.TrimSpace(ev.Role))
		switch role {
		case "user", "assistant":
			text := strings.TrimSpace(ev.Text)
			if text == "" {
				continue
			}
			fmt.Fprintf(&b, "[%s] %s\n", role, text)
		}
	}
	return strings.TrimSpace(b.String())
}
