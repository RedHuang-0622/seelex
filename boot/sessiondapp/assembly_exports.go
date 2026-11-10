package sessiondapp

import (
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/shared"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/store"
	"github.com/RedHuang-0622/seelex/store/workspace"
)

// InitRuntime is the exported assembly entry used by the main process and the
// sessiond composition root. The implementation remains unique in runtime.go.
func InitRuntime(storePath string) (*assemble.Runtime, error) {
	return initRuntime(storePath)
}

// GuardMultiProcess applies the data-root single-writer guard.
func GuardMultiProcess(storePath string) error {
	return guardMultiProcess(storePath)
}

// RuntimeLimits returns the limits snapshot loaded by the latest InitRuntime.
func RuntimeLimits() limit.Limits {
	return runtimeLimits
}

// SessionKeyFor resolves a session ID through its project binding.
func SessionKeyFor(workspaces *workspace.Repo, sessionID string) (store.Key, bool) {
	return sessionKeyFor(workspaces, sessionID)
}

// SessionToolRecordStore is the host-owned tool-record snapshot adapter.
type SessionToolRecordStore = sessionToolRecordStore

// ToolCommandOutcomeObserver forwards synchronous bash outcomes to the tool record.
func ToolCommandOutcomeObserver(next toolreg.BashDiagnosticObserver, recorder commandOutcomeRecorder) toolreg.BashDiagnosticObserver {
	return toolCommandOutcomeObserver(next, recorder)
}

// ResolveSessiondBinary resolves the sessiond executable path.
func ResolveSessiondBinary(explicit string) (string, error) {
	return startup.ResolveSessiondBinary(explicit)
}

// OrUnknown replaces an empty string with a diagnostic placeholder
// （实现随 M2 下沉 boot/shared.OrUnknown，词表 contract/protocol.Unknown）。
var OrUnknown = shared.OrUnknown

// WiringFromSpec materializes a teammate's effective wiring from its spec.
func WiringFromSpec(spec TeammateSpec) TeammateWiring {
	return wiringFromSpec(spec)
}

// NewBareSessiondApp constructs the app shell needed by identity projection tests.
func NewBareSessiondApp(opts SessiondOptions) *SessiondApp {
	return &SessiondApp{opts: opts}
}

// SubsessionIdentity returns the parent identity projection for integration tests.
func (a *SessiondApp) SubsessionIdentity() *contracthub.SubsessionIdentity {
	return a.subsessionIdentity()
}

// SubsessionProgressSender is the host progress reporting boundary.
type SubsessionProgressSender = subsessionProgressSender

// AttachSubagentToolProgress wires tool activity into a progress reporter.
func AttachSubagentToolProgress(setter subagentToolSetter, reporter *SubsessionProgressReporter) {
	attachSubagentToolProgress(setter, reporter)
}

// AttachSubsessionReports wires the parent identity and lifecycle report sink.
func (s *SubsessionSpawner) AttachSubsessionReports(parent contracthub.UPID, reports SubsessionReports) {
	s.attach(parent, reports)
}
