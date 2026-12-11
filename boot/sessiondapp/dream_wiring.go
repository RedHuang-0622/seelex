package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/RedHuang-0622/Seele/seelectx"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/application"
	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/dream"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	storedream "github.com/RedHuang-0622/seelex/store/dream"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
	"github.com/RedHuang-0622/seelex/store/workspace"
)

// NewDreamCoordinator 装配 Dream 离线记忆巩固协调器（只读会话端口 + store/memory +
// store/dream + seelectx.QuickChat）。刻意不注册任何主会话 LLM 工具。
func NewDreamCoordinator(runtime *assemble.Runtime, sessions dream.SessionSource) *dream.Coordinator {
	return dream.NewCoordinator(
		sessions,
		dreamMemoryLedgerAdapter{},
		dreamStoreAdapter{},
		dreamQuickChatAdapter{runtime: runtime},
		dream.OSPathChecker{},
	)
}

type dreamMemoryLedgerAdapter struct{}

func (dreamMemoryLedgerAdapter) Load(baseDir, scope string) (storememory.State, error) {
	return storememory.Load(baseDir, scope)
}

func (dreamMemoryLedgerAdapter) Apply(baseDir string, change storememory.Change) (storememory.Receipt, error) {
	return storememory.Apply(baseDir, change)
}

func (dreamMemoryLedgerAdapter) CompactIfNeeded(baseDir, scope string, _ int) error {
	_, err := storememory.CompactLedger(baseDir, scope)
	return err
}

type dreamStoreAdapter struct{}

func (dreamStoreAdapter) LoadState(baseDir, scope string) (dream.DreamState, error) {
	st, err := storedream.LoadState(baseDir, scope)
	if err != nil {
		return dream.DreamState{}, err
	}
	out := dream.DreamState{
		Scope:          st.Scope,
		LastSuccessAt:  st.LastSuccessAt,
		LastWindowHash: st.LastWindowHash,
		WatermarkTS:    st.WatermarkTS,
	}
	if len(st.ProcessedSessions) > 0 {
		out.ProcessedSessions = make(map[string]dream.SessionMark, len(st.ProcessedSessions))
		for k, v := range st.ProcessedSessions {
			out.ProcessedSessions[k] = dream.SessionMark{
				SessionID:   v.SessionID,
				HeadSeq:     v.HeadSeq,
				ContentHash: v.ContentHash,
				ProcessedAt: v.ProcessedAt,
				DreamID:     v.DreamID,
			}
		}
	}
	return out, nil
}

func (dreamStoreAdapter) SaveStateAtomic(baseDir, scope string, state dream.DreamState) error {
	st := storedream.State{
		Scope:          state.Scope,
		LastSuccessAt:  state.LastSuccessAt,
		LastWindowHash: state.LastWindowHash,
		WatermarkTS:    state.WatermarkTS,
	}
	if len(state.ProcessedSessions) > 0 {
		st.ProcessedSessions = make(map[string]storedream.SessionMark, len(state.ProcessedSessions))
		for k, v := range state.ProcessedSessions {
			st.ProcessedSessions[k] = storedream.SessionMark{
				SessionID:   v.SessionID,
				HeadSeq:     v.HeadSeq,
				ContentHash: v.ContentHash,
				ProcessedAt: v.ProcessedAt,
				DreamID:     v.DreamID,
			}
		}
	}
	return storedream.SaveStateAtomic(baseDir, scope, st)
}

func (dreamStoreAdapter) TryAcquireLease(baseDir, scope, runID string, ttl time.Duration) (dream.Lease, bool, error) {
	lease, ok, err := storedream.TryAcquireLease(baseDir, scope, runID, ttl)
	if err != nil || !ok {
		return dream.Lease{}, ok, err
	}
	return dream.Lease{
		RunID:      lease.RunID,
		PID:        lease.PID,
		Scope:      lease.Scope,
		AcquiredAt: lease.AcquiredAt,
		ExpiresAt:  lease.ExpiresAt,
		Path:       lease.Path,
	}, true, nil
}

func (dreamStoreAdapter) ReleaseLease(lease dream.Lease) error {
	return storedream.ReleaseLease(storedream.Lease{
		RunID:      lease.RunID,
		PID:        lease.PID,
		Scope:      lease.Scope,
		AcquiredAt: lease.AcquiredAt,
		ExpiresAt:  lease.ExpiresAt,
		Path:       lease.Path,
	})
}

func (dreamStoreAdapter) SaveRunReportAtomic(baseDir, scope string, report dto.DreamRunReport) (string, string, error) {
	skipped := make([]storedream.SkipItem, 0, len(report.Skipped))
	for _, s := range report.Skipped {
		skipped = append(skipped, storedream.SkipItem{
			ID:     s.ID,
			Title:  s.Title,
			Reason: s.Reason,
		})
	}
	return storedream.SaveRunReportAtomic(baseDir, scope, storedream.RunReport{
		DreamID:    report.DreamID,
		Scope:      report.Scope,
		Trigger:    string(report.Trigger),
		WindowHash: report.WindowHash,
		Sessions:   report.Sessions,
		Partial:    report.Partial,
		Added:      report.Added,
		Updated:    report.Updated,
		Inbox:      report.Inbox,
		Removed:    report.Removed,
		Skipped:    skipped,
		UsedCalls:  report.UsedCalls,
		UsedTokens: report.UsedTokens,
		DurationMS: report.DurationMS,
		ReportPath: report.ReportPath,
		Rollbacked: report.Rollbacked,
		StartedAt:  report.StartedAt,
		FinishedAt: report.FinishedAt,
	})
}

type dreamQuickChatAdapter struct {
	runtime *assemble.Runtime
}

func (a dreamQuickChatAdapter) Complete(ctx context.Context, req dream.CompletionRequest) (dream.CompletionResponse, error) {
	if a.runtime == nil {
		return dream.CompletionResponse{}, errors.New("dream: runtime is nil")
	}
	qc, err := a.runtime.QuickChat()
	if err != nil {
		return dream.CompletionResponse{}, fmt.Errorf("dream: quickchat unavailable: %w", err)
	}
	sys := req.SystemPrompt
	user := req.UserPrompt
	msg, err := qc.Complete(ctx, seelectx.QuickChatRequest{
		Messages: []types.Message{
			{Role: "system", Content: &sys},
			{Role: "user", Content: &user},
		},
	})
	if err != nil {
		return dream.CompletionResponse{}, err
	}
	out := dream.CompletionResponse{
		Text: msg.Text(),
	}
	if msg.Usage != nil {
		out.InputTokens = msg.Usage.PromptTokens
		out.OutputTokens = msg.Usage.CompletionTokens
	}
	return out, nil
}

type dreamCommandArgs struct {
	subcommand string // "" | "status" | "rollback"
	scope      string // project | global
	dryRun     bool
	dreamID    string
}

func parseDreamArgs(args []string) (dreamCommandArgs, error) {
	parsed := dreamCommandArgs{scope: storememory.ScopeProject}
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if arg == "" {
			continue
		}
		switch {
		case arg == "--dry-run":
			parsed.dryRun = true
		case strings.HasPrefix(arg, "--scope="):
			parsed.scope = strings.TrimPrefix(arg, "--scope=")
		case arg == "--scope":
			if i+1 >= len(args) {
				return parsed, errors.New("dream: --scope 缺少参数（project | global）")
			}
			i++
			parsed.scope = strings.TrimSpace(args[i])
		case parsed.subcommand == "" && (arg == "status" || arg == "rollback"):
			parsed.subcommand = arg
		case parsed.subcommand == "rollback" && parsed.dreamID == "" && !strings.HasPrefix(arg, "-"):
			parsed.dreamID = arg
		default:
			return parsed, fmt.Errorf("dream: 未知参数 %q（用法: /dream [--scope=project|global] [--dry-run] | status | rollback <dream_id>）", arg)
		}
	}
	normalized, err := storememory.NormalizeScope(parsed.scope)
	if err != nil {
		return parsed, err
	}
	// v30 D2：dot 作用域放行——Dot 对话巩固 Dot 独占记忆（dots/<id>/dots_memory）
	// 与独占巩固状态（dots/<id>/dream）；落点解析在 resolveDreamTarget，要求执行
	// ctx 携带 Dot 对话标记（WithDotConversation）。
	parsed.scope = normalized
	if parsed.subcommand == "rollback" && strings.TrimSpace(parsed.dreamID) == "" {
		return parsed, errors.New("dream: rollback 需要指定 <dream_id>")
	}
	return parsed, nil
}

func newDreamCommandHandler(
	runtime *assemble.Runtime,
	app *application.Service,
	sessions dream.SessionSource,
	workspaces *workspace.Repo,
	dataRoot string,
	dotDigestRefresher DotDigestRefresher,
) func(context.Context, []string) (string, error) {
	coord := NewDreamCoordinator(runtime, sessions)
	return func(ctx context.Context, args []string) (string, error) {
		parsed, err := parseDreamArgs(args)
		if err != nil {
			return "", err
		}
		target, err := resolveDreamTarget(ctx, parsed.scope, app, workspaces, dataRoot)
		if err != nil {
			return "", err
		}
		cfg := limit.Get().Dream.ToDTO()

		switch parsed.subcommand {
		case "status":
			return formatDreamStatus(ctx, coord, target, cfg)
		case "rollback":
			return executeDreamRollback(target, parsed.dreamID)
		default:
			if parsed.dryRun {
				decision, err := coord.InspectGate(ctx, target, dto.DreamTriggerManual, cfg)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("[dry-run] scope=%s allow=%v reason=%q pending_sessions=%d base_dir=%s",
					target.Scope, decision.Allow, decision.Reason, decision.PendingSessions, target.BaseDir), nil
			}
			report, decision, err := coord.RunCycle(ctx, target, dto.DreamTriggerManual, cfg)
			if err != nil {
				return "", err
			}
			if !decision.Allow {
				return fmt.Sprintf("Dream 未执行（scope=%s reason=%s pending_sessions=%d）",
					target.Scope, decision.Reason, decision.PendingSessions), nil
			}
			digestNote := ""
			if target.Scope == storememory.ScopeDot {
				if dotDigestRefresher == nil {
					return "", fmt.Errorf("%w: dot_digest_refresh", ErrCapabilityNotProvided)
				}
				if refreshErr := dotDigestRefresher(ctx, sessions, quickChatDigestAdapter(runtime),
					dataRoot, target.DotID, target); refreshErr != nil {
					return "", fmt.Errorf("dream: 主观所有权摘要刷新失败: %w", refreshErr)
				}
				digestNote = " digests=refreshed"
			}
			return fmt.Sprintf("Dream 完成: id=%s scope=%s sessions=%d added=%d updated=%d inbox=%d skipped=%d calls=%d tokens=%d report=%s%s",
				report.DreamID, report.Scope, len(report.Sessions),
				len(report.Added), len(report.Updated), len(report.Inbox), len(report.Skipped),
				report.UsedCalls, report.UsedTokens, report.ReportPath, digestNote), nil
		}
	}
}

// dotDigestChat 复用导出契约 DotDigestChat（boot/dotsessiondapp 注入实现）。
type dotDigestChat = DotDigestChat

type digestChatFunc func(ctx context.Context, system, user string) (string, error)

func (f digestChatFunc) CompleteDigest(ctx context.Context, system, user string) (string, error) {
	return f(ctx, system, user)
}

// quickChatDigestAdapter 把 assemble.Runtime 的 QuickChat 折成 dotDigestChat。
func quickChatDigestAdapter(runtime *assemble.Runtime) dotDigestChat {
	return digestChatFunc(func(ctx context.Context, system, user string) (string, error) {
		if runtime == nil {
			return "", errors.New("dream: runtime is nil")
		}
		qc, err := runtime.QuickChat()
		if err != nil {
			return "", fmt.Errorf("dream: quickchat unavailable: %w", err)
		}
		msg, err := qc.Complete(ctx, seelectx.QuickChatRequest{
			Messages: []types.Message{
				{Role: "system", Content: &system},
				{Role: "user", Content: &user},
			},
		})
		if err != nil {
			return "", err
		}
		return msg.Text(), nil
	})
}

// maxOwnershipDigestRunes 是单条主观摘要的界（截断并如实标注）。
func resolveDreamTarget(ctx context.Context, scope string, app *application.Service, workspaces *workspace.Repo, dataRoot string) (dream.Target, error) {
	// v30 D2：dot 作用域的落点是 Dot 独占子树 `dots/<dot_id>/`；dotID 的唯一来源
	// 是执行 ctx 的 Dot 对话标记（WithDotConversation）——普通工程会话请求 dot
	// 作用域显式拒绝（与记忆作用域判定同一取向，不猜身份）。
	if scope == storememory.ScopeDot {
		dotID := toolmemory.DotIDFromContext(ctx)
		if dotID == "" {
			return dream.Target{}, errors.New("dream: dot 作用域只能在 Dot 对话中使用（执行 ctx 缺少 Dot 对话标记）")
		}
		root := strings.TrimSpace(dataRoot)
		if root == "" {
			return dream.Target{}, errors.New("dream: dot 作用域未装配（dataRoot 为空）")
		}
		return dream.Target{
			BaseDir: storememory.DotBaseDir(root, dotID),
			Scope:   storememory.ScopeDot,
			DotID:   dotID,
		}, nil
	}
	if scope == storememory.ScopeGlobal {
		root := strings.TrimSpace(dataRoot)
		if root == "" {
			return dream.Target{}, errors.New("dream: global 作用域未装配（dataRoot 为空）")
		}
		return dream.Target{BaseDir: root, Scope: storememory.ScopeGlobal}, nil
	}

	var workDir string
	if app != nil && workspaces != nil {
		if snap, snapErr := appassembly.ComponentsFor(app).Session.Snapshot.Snapshot(); snapErr == nil {
			if ws, ok := workspaces.SessionWorkspace(snap.Session.ID); ok && strings.TrimSpace(ws.RootPath) != "" {
				workDir = strings.TrimSpace(ws.RootPath)
			} else if snap.CurrentWorkspace != nil && strings.TrimSpace(snap.CurrentWorkspace.RootPath) != "" {
				workDir = strings.TrimSpace(snap.CurrentWorkspace.RootPath)
			}
		}
	}
	if workDir == "" && workspaces != nil {
		if list := workspaces.List(); len(list) == 1 && strings.TrimSpace(list[0].RootPath) != "" {
			workDir = strings.TrimSpace(list[0].RootPath)
		}
	}
	if workDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return dream.Target{}, fmt.Errorf("dream: 无法解析项目根目录: %w", err)
		}
		workDir = wd
	}
	return dream.Target{
		BaseDir: filepath.Join(workDir, ".seelex"),
		Scope:   storememory.ScopeProject,
		WorkDir: workDir,
	}, nil
}

func formatDreamStatus(ctx context.Context, coord *dream.Coordinator, target dream.Target, cfg dto.DreamConfig) (string, error) {
	decision, err := coord.InspectGate(ctx, target, dto.DreamTriggerManual, cfg)
	if err != nil {
		return "", err
	}
	state, err := storedream.LoadState(target.BaseDir, target.Scope)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Dream 状态（scope=%s enabled=%v）:\n", target.Scope, cfg.Enabled)
	fmt.Fprintf(&b, "  gate: allow=%v reason=%q pending_sessions=%d\n", decision.Allow, decision.Reason, decision.PendingSessions)
	if !state.LastSuccessAt.IsZero() {
		fmt.Fprintf(&b, "  last_success: %s (window=%s)\n", state.LastSuccessAt.Format(time.RFC3339), state.LastWindowHash)
	}
	recent := listRecentDreamReports(target.BaseDir, target.Scope, 5)
	if len(recent) == 0 {
		b.WriteString("  recent_runs: (none)\n")
	} else {
		b.WriteString("  recent_runs:\n")
		for _, r := range recent {
			fmt.Fprintf(&b, "    - %s (added=%d updated=%d inbox=%d rollbacked=%v) %s\n",
				r.DreamID, len(r.Added), len(r.Updated), len(r.Inbox), r.Rollbacked, r.ReportPath)
		}
	}
	return b.String(), nil
}

func listRecentDreamReports(baseDir, scope string, limitCount int) []storedream.RunReport {
	runsRoot := filepath.Join(storedream.Dir(baseDir, scope), storedream.RunsDir)
	entries, err := os.ReadDir(runsRoot)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	var out []storedream.RunReport
	for _, name := range names {
		if len(out) >= limitCount {
			break
		}
		raw, err := os.ReadFile(filepath.Join(runsRoot, name, storedream.RunJSONFile))
		if err != nil {
			continue
		}
		var rep storedream.RunReport
		if json.Unmarshal(raw, &rep) == nil && rep.DreamID != "" {
			out = append(out, rep)
		}
	}
	return out
}

func executeDreamRollback(target dream.Target, dreamID string) (string, error) {
	receipt, err := storememory.RollbackDream(target.BaseDir, target.Scope, dreamID)
	if err != nil {
		return "", err
	}
	if rep, loadErr := storedream.LoadRunReport(target.BaseDir, target.Scope, dreamID); loadErr == nil {
		rep.Rollbacked = true
		_, _, _ = storedream.SaveRunReportAtomic(target.BaseDir, target.Scope, rep)
	}
	return fmt.Sprintf("Dream 回滚完成: id=%s scope=%s rolled_back=%d appended_rows=%d entries=%d markdown_bytes=%d markdown=%s",
		receipt.DreamID, receipt.Scope, len(receipt.RolledBackIDs), receipt.AppendedRows, receipt.Entries, receipt.Bytes, receipt.Markdown), nil
}
