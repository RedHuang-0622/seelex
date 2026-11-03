package boot

// mono_session_adapter.go —— W1 第二/三批（sessionunit 部分）的形状适配器（D20）。
//
// 与 `mono_policy_adapter.go` 同一姿势、同一纪律：**每个方法一行转发、零判据**。
// 契约面（`driver/port`）带 `ctx`，因为这些方法将来要跨进程；进程内 owner 不读它，
// 所以在这里丢掉并**只在这一处**说明理由。
//
// 受同一条 AST 门禁管辖：`test/mono_adapter_shape_test.go`（体恰好一条
// `return adapter.owner.X(...)`；加任何 `if` 都会红）。
//
// `SessionCatalog.ListSessions` 仍是 `ListSessions() []protocol.SessionInfo`（无 ctx、无 error）：
// 它是 LOCAL 读面，补 `error` 会改 Wails 方法层的返回形状（前端 JS 契约），
// 与 W4 的协议升版一起排——所以这里如实按**现有**形状转发，不假装它已经过界。

import (
	"context"

	"github.com/RedHuang-0622/seelex/application/session"
	"github.com/RedHuang-0622/seelex/application/session/query"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// monoSessionCatalog 折 `port.SessionCatalog`。
type monoSessionCatalog struct {
	owner *query.Application
}

var _ port.SessionCatalog = monoSessionCatalog{}

func (adapter monoSessionCatalog) ListSessions() []protocol.SessionInfo {
	return adapter.owner.ListSessions()
}

func (adapter monoSessionCatalog) SnapshotOf(_ context.Context, sessionID string) (protocol.SessionSnapshot, error) {
	return adapter.owner.SnapshotOf(sessionID)
}

func (adapter monoSessionCatalog) GetSessionTranscript(_ context.Context, sessionID string, fromSeq, toSeq uint64) ([]protocol.TranscriptEvent, error) {
	return adapter.owner.GetSessionTranscript(sessionID, fromSeq, toSeq)
}

func (adapter monoSessionCatalog) SessionInputIndex(_ context.Context, sessionID string) (protocol.SessionInputIndex, error) {
	return adapter.owner.SessionInputIndex(sessionID)
}

// WaitCatalogRefresh 是**装配内部等待**（本进程目录收敛），跨进程后没有对应语义；
// 它只在本地面成立，所以 `ctx` 在这里是唯一的真参数——原样转交。
func (adapter monoSessionCatalog) WaitCatalogRefresh(ctx context.Context) error {
	return adapter.owner.WaitCatalogRefresh(ctx)
}

// monoDraftStarter 折 `port.DraftStarter`。
type monoDraftStarter struct {
	owner *session.DraftEntryApplication
}

var _ port.DraftStarter = monoDraftStarter{}

func (adapter monoDraftStarter) Begin(_ context.Context) error {
	return adapter.owner.Begin()
}

// monoSessionResumer 折 `port.SessionResumer`。
type monoSessionResumer struct {
	owner *session.ResumeApplication
}

var _ port.SessionResumer = monoSessionResumer{}

func (adapter monoSessionResumer) Resume(_ context.Context, sessionID string) error {
	return adapter.owner.Resume(sessionID)
}

// monoSessionForker 折 `port.SessionForker`。
type monoSessionForker struct {
	owner *session.ForkApplication
}

var _ port.SessionForker = monoSessionForker{}

func (adapter monoSessionForker) ForkLatest(_ context.Context, parentID string) (string, error) {
	return adapter.owner.ForkLatest(parentID)
}

// monoSessionDeleter 折 `port.SessionDeleter`。
type monoSessionDeleter struct {
	owner *session.DeleteApplication
}

var _ port.SessionDeleter = monoSessionDeleter{}

func (adapter monoSessionDeleter) Delete(_ context.Context, sessionID string) error {
	return adapter.owner.Delete(sessionID)
}

// monoSessionArchiver 折 `port.SessionArchiver`。
type monoSessionArchiver struct {
	owner *session.ArchiveApplication
}

var _ port.SessionArchiver = monoSessionArchiver{}

func (adapter monoSessionArchiver) Archive(_ context.Context, sessionID string) error {
	return adapter.owner.Archive(sessionID)
}

// monoSessionMetaWriter 折 `port.SessionMetaWriter`。
type monoSessionMetaWriter struct {
	owner *session.MetaApplication
}

var _ port.SessionMetaWriter = monoSessionMetaWriter{}

func (adapter monoSessionMetaWriter) SetSessionMeta(_ context.Context, sessionID string, meta protocol.SessionMeta) error {
	return adapter.owner.SetSessionMeta(sessionID, meta)
}
