package hubapp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/application/decision"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storedecision "github.com/RedHuang-0622/seelex/store/decision"
)

// 本文件是**孤儿审批处置的入账接线**（wi-p5-orphan）。
//
// 分层口径（与 `application/decision/checkpoint.go` 同一取向）：
//
//	application/hub/server  只认 `apphub.OrphanLedger` 这个窄口（"记一次处置"）
//	application/decision    做审批事实 → 账本条目的纯映射（不碰盘）
//	store/decision          落盘（append-only 事实流）+ 折叠
//	boot（本文件）           把三者串起来，并决定**落点**
//
// 落点只有一处：`<账本根>/.seelex/decisions/ledger.jsonl`（`store/decision` 定的）。
// 账本根默认取数据根（`--store-path` 的父目录，与租约/事件库同一个根），
// 也可以用 `HubOptions.LedgerRoot` 显式指定——**不猜第二个数据根**：猜错就会
// 出现"人处置过、账本里查不到"的账，而 append-only 的账补不回来。

// resolveOrphanLedger 选账本落点：显式注入 > 数据根 > 未装配。
//
// 第三种情况是**有意的拒绝**而不是降级：没有账本时 `orphan.dispose` 会显式回
// METHOD_NOT_IMPLEMENTED（"处置没入账 = 没处置"），绝不"只改内存状态"。
func resolveOrphanLedger(opts HubOptions) apphub.OrphanLedger {
	if opts.OrphanLedger != nil {
		return opts.OrphanLedger
	}
	root := OrphanLedgerRoot(opts)
	if root == "" {
		return nil
	}
	return &orphanLedger{ledger: storedecision.NewLedger(root)}
}

// OrphanLedgerRoot 返回账本根（空 = 无从确定）。
//
// 显式给了 LedgerRoot 就用它；否则取 `--store-path` 的父目录（= 数据根）。
// 两者都没有 ⇒ 没有落点：这里返回空串，由调用方如实报"未装配"。
func OrphanLedgerRoot(opts HubOptions) string {
	if root := strings.TrimSpace(opts.LedgerRoot); root != "" {
		return root
	}
	storePath := strings.TrimSpace(opts.StorePath)
	if storePath == "" {
		return ""
	}
	return filepath.Dir(storePath)
}

// orphanLedger 是 `apphub.OrphanLedger` 的适配器：把一次处置折成账本条目并追加。
type orphanLedger struct {
	ledger *storedecision.Ledger
}

// RecordOrphanDispose 追加"提案行（若账本里还没有）+ 处置行"。
//
// 整批全进或全不进由 `store/decision.Append` 保证（预校验通过才落盘）；
// 所以这里不需要补偿逻辑——要补偿就说明状态已经改了一半，那才是真事故。
func (l *orphanLedger) RecordOrphanDispose(_ context.Context, request apphub.OrphanDisposeRequest) (string, error) {
	if l == nil || l.ledger == nil {
		return "", apphub.ErrOrphanLedgerNotWired
	}
	existing, err := l.ledger.ReadAll()
	if err != nil {
		return "", fmt.Errorf("孤儿处置: 读账本失败（不能凭空追加，会写出悬空 Ref）: %w", err)
	}
	actor := dto.DecisionActor{
		Kind:    dto.DecisionActorUser,
		Name:    strings.TrimSpace(request.Actor),
		Session: request.SessionID,
		Surface: strings.TrimSpace(request.Surface),
	}
	batch, disposeID, err := decision.OrphanDisposeBatch(existing, decision.OrphanApprovalFacts{
		SessionID:   request.SessionID,
		DecisionID:  request.DecisionID,
		OpenedAt:    request.OpenedAt,
		OpenedSeq:   request.OpenedSeq,
		HostUPID:    request.HostUPID,
		Interaction: request.Interaction,
	}, request.Action, request.Reason, actor, request.At)
	if err != nil {
		return "", err
	}
	if _, err := l.ledger.Append(batch); err != nil {
		return "", err
	}
	return disposeID, nil
}

// ListOrphanDispositions replays durable human decisions over legacy
// approval.opened facts. The event journal remains historical evidence; the
// ledger is the only write path for new orphan dispositions.
func (l *orphanLedger) ListOrphanDispositions(
	_ context.Context,
	sessionID string,
) ([]apphub.OrphanDisposition, error) {
	if l == nil || l.ledger == nil {
		return nil, apphub.ErrOrphanLedgerNotWired
	}
	rows, err := l.ledger.ReadAll()
	if err != nil {
		return nil, err
	}
	sessionID = strings.TrimSpace(sessionID)
	out := make([]apphub.OrphanDisposition, 0)
	for _, row := range rows {
		if row.Kind != dto.DecisionKindOrphanDispose ||
			strings.TrimSpace(row.Actor.Session) != sessionID {
			continue
		}
		out = append(out, apphub.OrphanDisposition{
			DecisionID: strings.TrimSpace(row.Ref),
			Action:     row.Chosen,
		})
	}
	return out, nil
}
