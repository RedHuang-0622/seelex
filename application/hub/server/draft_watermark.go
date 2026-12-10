package server

import (
	"context"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是「索引行水位修补」：把"索引说它是空草稿、盘上/lane 上却已经有内容"的
// 会话行修回非零 LastSeq。
//
// 为什么需要它（GUI 复开后侧栏丢会话的根因）：
//   - `session.create` 只落索引行（LastSeq=0、Title=""），这是正确的"还没内容"；
//   - 本进程生命周期内**没有第二处**回写索引行的 LastSeq——唯一写入点是冷启动
//     reindex（application/hub/reindex.go），它只在装配期跑一次；
//   - 于是"本进程新建 + 聊了很多"的会话，索引行永远停零。`session.list` 经
//     `apphub.VisibleCatalogEntries` 把它当"多余空草稿"隐藏，
//     `pruneEmptyDrafts` 在超龄/超上限时删行并解绑工作区——盘上数据还在，侧栏
//     却再也看不到它。
//
// 证据来源（最窄的既有端口，不新建第二套存储）：
//   - `Fanout.LastSeq` 是本进程里该会话 lane 的水位。它不是"读盘"，但两条来源
//     都指向盘上事实：
//     1. 冷启动 reindex 把盘上 last_seq 灌进 lane（SeedSeq，application/hub/reindex.go），
//     2. 会话在跑回合时 sessiond **先落盘再 publish**（boot/sessiondapp emitFact），
//     所以 lane 有水位 ⇒ 盘上有 durable 行。
//     两者都只说明"有"，不说明"恰好几条"，因此修补只用来把 0 抬成非零，
//     不冒充精确行数。
//   - Title 没有该层的读面（会话头标题只在 boot/hubapp 的 reindex 标题重建器里
//     可读，本层拿不到），所以这里只补 LastSeq；有标题的行本来就不是空草稿。
//
// 纪律：
//   - **只抬不降**：LastSeq 已经非零的行不碰（与 Fanout.SeedSeq 同一条取向）；
//   - **有界**：单次目录/回收过程最多回写 maxDraftWatermarkRepairsPerPass 行；
//     修补会写回索引，因此后续轮次继续收敛，不会每次全量重写；
//   - **不动活动时间**：session.list 是轮询口，摸 LastActiveAt 会让空闲会话永远
//     躲过 LRU（D13）；修补只改 LastSeq。
const maxDraftWatermarkRepairsPerPass = 64

// repairDraftWatermarks 对 entries 里"看上去是空草稿、但 lane 已有水位"的行做一次
// 有界惰性修补，并把修补结果写回 SessionIndex（内存索引，不新开持久化文件）。
//
// 判据复用 apphub.IsCatalogEmptyDraft（"什么是空草稿"只此一处，实现在
// application/hub/session_catalog.go）：只有真正
// 会被隐藏/回收的行才需要修补。entries 必须是调用方拿到的新切片（List 返回副本），
// 这里就地替换元素并把修补后的行返回。
func (s *Server) repairDraftWatermarks(ctx context.Context, entries []contracthub.SessionEntry) []contracthub.SessionEntry {
	if s == nil || s.opts.Push == nil || s.opts.Index == nil || len(entries) == 0 {
		return entries
	}
	repaired := 0
	for index, entry := range entries {
		if repaired >= maxDraftWatermarkRepairsPerPass {
			break
		}
		if !apphub.IsCatalogEmptyDraft(entry) {
			continue
		}
		if err := ctx.Err(); err != nil {
			break
		}
		durable := s.opts.Push.LastSeq(entry.SessionID)
		if durable == 0 {
			// 真正没有任何持久内容的空草稿：保持原样，交给既有裁剪规则。
			continue
		}
		entry.LastSeq = durable
		if err := s.opts.Index.Put(ctx, entry); err != nil {
			// 修补失败不影响本次读面（行仍按索引原样返回）；下一轮会再试。
			s.logf("空草稿水位修补失败（session=%s）：%v", entry.SessionID, err)
			continue
		}
		entries[index] = entry
		repaired++
	}
	return entries
}
