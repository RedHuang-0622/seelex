package hub

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// session.attach（v23 新增，v24 扩展）：驱动回会话的**一次原子挂接**。
//
// 它取代的是"先关旧订阅 → 拉快照 → 再建新订阅"的三段式：三段之间是**没人负责的
// 空窗**，空窗里产生的事件永久丢失（切换丢消息、迟到补显的根）。Attach 把三段
// 收进一次 RPC：板子在回执里同时带回"基线（快照一屏 + 宿主视图现场）+ 水位 +
// 水位之后的持久补读页 + 当前宿主期号"，驱动先换基线再切实时，中间没有洞。
//
// 坐标纪律（本文件最容易读错的一格）：
//   - `AfterSourceSeq` / `Watermark` 是 **source_seq 坐标**（持久 transcript 行号），
//     不是推送 seq、不是视图 revision；
//   - `KnownHostEpoch` / `HostEpoch` 是宿主期号：缓存若来自上一任宿主（epoch 不
//     匹配），它的正确性无法验证，必须整份重装（`Resync = "full"`），不许增量拼。
type SessionAttachParams struct {
	SessionID string `json:"session_id"`
	// AfterSourceSeq 是驱动本地缓存已确认的最后一条持久行号（书签）。
	// 0 = 没有可信缓存，走整份基线。
	AfterSourceSeq uint64 `json:"after_source_seq,omitempty"`
	// KnownHostEpoch 是缓存建立时的宿主期号。0 = 无缓存或老驱动（按整份处理）。
	KnownHostEpoch uint64 `json:"known_host_epoch,omitempty"`
	// Limit 是基线一屏的窗口上限（<=0 用板子的 limits.history_window）。
	Limit int `json:"limit,omitempty"`
	// NoWake 是请求方的唤醒声明（v24 新增，可选；缺省 false = 既有前台语义）：
	// true 表示这是**后台书签轮询**——宿主未绑定时板子不得拉起宿主进程，直接回
	// HOST_UNREACHABLE。被 LRU 淘汰的会话若被后台轮询唤醒复活，板上会出现
	// "唤醒↔淘汰"死循环（epoch 持续攀升、进程堆积）；用户真正回到该会话时走
	// 前台 attach（NoWake=false），照常唤醒。
	NoWake bool `json:"no_wake,omitempty"`
}

// Validate 校验参数形状。
func (p SessionAttachParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return ErrMissingSessionID
	}
	if p.Limit < 0 {
		return fmt.Errorf("hub: session.attach: %w", ErrInvalidReadLimit)
	}
	return nil
}

// ResyncAttachFull 表示"本地缓存与当前宿主对不上，请整份重装基线"。
const ResyncAttachFull = "full"

// SessionAttachResult 是 `session.attach` 的回执。
//
// `Rows`/`Window`/`View` 与 `session.snapshot` 同形状（基线一屏 + 宿主视图现场，
// 现场里带运行中回合 / 任务 / 交互），`Catchup` 复用 `session.events` 的分页形状
// ——Attach 是**编排**既有读面，不定义第二份行形状。
type SessionAttachResult struct {
	SessionID string `json:"session_id"`
	HostEpoch uint64 `json:"host_epoch"`
	// Watermark 是基线已覆盖到的 source_seq：基线与 Catchup 的拼缝就在这一格。
	// 它取宿主视图的 conversation_revision（快照可能不含窗口外的历史，但
	// `>= Watermark` 的增量必然不在基线里）。
	Watermark   uint64            `json:"watermark"`
	State       SessionState      `json:"state"`
	Title       string            `json:"title,omitempty"`
	Rows        []ConversationRow `json:"rows"`
	Window      ReadWindow        `json:"window"`
	View        json.RawMessage   `json:"view,omitempty"`
	Interaction *InteractionView  `json:"interaction,omitempty"`
	// Catchup 是 `AfterSourceSeq` 之后的持久事件页（nil = 无书签或无需补读）。
	// HasMore=true 时驱动用 `NextAfterSeq` 继续补，补完才切实时。
	Catchup *SessionEventsResult `json:"catchup,omitempty"`
	// Resync 非空 = 命中宿主换代或无法核验缓存：驱动必须整份安装基线、丢弃旧缓存。
	Resync      string    `json:"resync,omitempty"`
	GeneratedAt time.Time `json:"generated_at"`
}
