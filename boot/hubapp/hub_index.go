package hubapp

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/store"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// 本文件是 hub 冷启动的**索引重建**装配（wi-p3-reindex）：
// store 侧扫描器（store.SessionScanner）→ 应用层重建（apphub.Reindex）→
// 推送 seq 起点（apphub.Fanout.SeedSeq）。
//
// 为什么这段必须在 boot：application/hub 不许 import store（依赖方向），
// store 也不许 import application/hub；两侧的接缝只能落在装配层。

// storeScanAdapter 把 store 的扫描结果翻译成 application/hub 的扫描端口形状。
type storeScanAdapter struct {
	scanner *store.SessionScanner
}

// ScanSessions 实现 apphub.StoreScanner。
func (a storeScanAdapter) ScanSessions(ctx context.Context) (apphub.StoreScan, error) {
	if a.scanner == nil {
		return apphub.StoreScan{}, nil
	}
	scan, err := a.scanner.ScanSessions(ctx)
	if err != nil {
		return apphub.StoreScan{}, err
	}
	out := apphub.StoreScan{
		Sessions: make([]apphub.StoreSession, 0, len(scan.Sessions)),
		Failures: make([]apphub.StoreScanFailure, 0, len(scan.Failures)),
	}
	for _, session := range scan.Sessions {
		out.Sessions = append(out.Sessions, apphub.StoreSession{
			SessionID: session.SessionID,
			Title:     session.Title,
			UpdatedAt: session.UpdatedAt,
			LastSeq:   session.LastSeq,
		})
	}
	for _, failure := range scan.Failures {
		out.Failures = append(out.Failures, apphub.StoreScanFailure{
			Path: failure.Path, Reason: failure.Reason,
		})
	}
	return out, nil
}

// reindexIndexFromStore 从 `<filepath.Dir(StorePath)>/sessions-json` 重建索引。
//
// 返回的 error 只表示**装配失败**（数据根参数非法）；盘面读不出来会以
// Failures 的形式出现在报告里，不阻断启动——一块起不来的板子连诊断面都没有。
func reindexIndexFromStore(storePath string, index apphub.SessionIndex, seeder apphub.SeqSeeder, now func() time.Time) (apphub.ReindexReport, error) {
	if strings.TrimSpace(storePath) == "" {
		return apphub.ReindexReport{}, nil
	}
	// 与 resolveLeases/buildLegacyEventReader 同一口径：repository.root =
	// `<dataRoot>/sessions-json`（用 Config.Normalize 求，不自己拼）。
	config, err := storesession.Config{}.Normalize(filepath.Dir(storePath))
	if err != nil {
		return apphub.ReindexReport{}, fmt.Errorf("boot: 索引重建数据根: %w", err)
	}
	scanner := store.NewSessionScanner(config.Path)
	report, err := apphub.Reindex(context.Background(), apphub.ReindexOptions{
		Scanner: storeScanAdapter{scanner: scanner},
		Index:   index,
		Seeder:  seeder,
		Now:     now,
	})
	if err != nil {
		return apphub.ReindexReport{}, err
	}
	report.Root = scanner.Root()
	return report, nil
}

// prepareIndex 装配索引并跑冷启动重建。
//
// 返回的索引一定是 ReportedIndex（哪怕没跑重建）：board.state 的
// `reindex` 字段是运维唯一的"这块板到底重建过什么"的读面，缺了它，
// 一条没被索引的会话目录就只会表现为"会话列表少一行"。
func prepareIndex(opts HubOptions, index apphub.SessionIndex, seeder apphub.SeqSeeder) (apphub.SessionIndex, error) {
	reported := apphub.NewReportedIndex(index)
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	report, err := reindexIndexFromStore(opts.StorePath, reported, seeder, now)
	if err != nil {
		return nil, err
	}
	// 没给 StorePath = 没有数据根 = 这不是"重建失败"，而是"没有可重建的盘"。
	if strings.TrimSpace(opts.StorePath) != "" {
		reported.RecordReindex(report)
		logReindex(opts.Out, report)
	}
	return reported, nil
}

// logReindex 在启动回显里写一行重建摘要（失败逐条列出，不折叠成"部分失败"）。
func logReindex(out io.Writer, report apphub.ReindexReport) {
	if out == nil {
		return
	}
	fmt.Fprintf(out, "索引重建：扫描 %d 个会话目录 → 索引 %d 行，seq 起点 %d 个，失败 %d 条，耗时 %s（根=%s）\n",
		report.Scanned, report.Indexed, report.Seeded, len(report.Failures),
		report.Elapsed.Round(time.Microsecond), report.Root)
	for _, failure := range report.Failures {
		fmt.Fprintf(out, "  ! 未索引 %s：%s\n", describeFailurePath(failure), failure.Reason)
	}
}

func describeFailurePath(failure apphub.ReindexFailure) string {
	if failure.Path != "" {
		return failure.Path
	}
	if failure.SessionID != "" {
		return failure.SessionID
	}
	return "<未知路径>"
}
