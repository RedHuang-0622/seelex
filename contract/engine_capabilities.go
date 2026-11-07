package contract

// Engine capability adapters keep optional host fallbacks out of composition
// roots while preserving the single-session compatibility path.

type sessionPromptWriter interface {
	SetSystemPromptFor(sessionID, prompt string)
}

type sessionActivator interface {
	ActivateSession(sessionID string) error
}

type sessionUnloader interface {
	UnloadSession(sessionID string) error
}

type sessionBundleReleaser interface {
	ReleaseSessionBundle(sessionID string) bool
}

type sessionBackedEngine interface {
	SessionBacked() bool
}

type perSessionExecutionEngine interface {
	PerSessionExecution() bool
}

// ResidentSessionEngine is the explicit-session engine plus unload support.
type ResidentSessionEngine interface {
	SessionChatEngine
	UnloadSession(sessionID string) error
}

// RoutedSessionEngine returns the explicit-session engine when supported.
func RoutedSessionEngine(engine ChatEngine) (SessionChatEngine, bool) {
	routed, ok := engine.(SessionChatEngine)
	return routed, ok
}

// ResidentSessionEngineFor returns the resident engine when supported.
func ResidentSessionEngineFor(engine ChatEngine) (ResidentSessionEngine, bool) {
	resident, ok := engine.(ResidentSessionEngine)
	return resident, ok
}

// SetSystemPromptFor writes a session prompt when the engine supports it.
func SetSystemPromptFor(engine ChatEngine, sessionID, prompt string) bool {
	writer, ok := engine.(sessionPromptWriter)
	if !ok {
		return false
	}
	writer.SetSystemPromptFor(sessionID, prompt)
	return true
}

// SupportsSystemPromptFor reports whether session-routed prompt writes are
// available without performing a write.
func SupportsSystemPromptFor(engine ChatEngine) bool {
	_, ok := engine.(sessionPromptWriter)
	return ok
}

// ActivateSession creates the explicit engine bundle when supported.
func ActivateSession(engine ChatEngine, sessionID string) (bool, error) {
	activator, ok := engine.(sessionActivator)
	if !ok {
		return false, nil
	}
	return true, activator.ActivateSession(sessionID)
}

// UnloadSession unloads one resident session bundle when supported.
func UnloadSession(engine ChatEngine, sessionID string) (bool, error) {
	unloader, ok := engine.(sessionUnloader)
	if !ok {
		return false, nil
	}
	return true, unloader.UnloadSession(sessionID)
}

// ReleaseSessionBundle releases one resident engine bundle.
func ReleaseSessionBundle(engine ChatEngine, sessionID string) bool {
	releaser, ok := engine.(sessionBundleReleaser)
	if !ok {
		return false
	}
	return releaser.ReleaseSessionBundle(sessionID)
}

// SessionBacked reports whether the engine owns a reentrant session-backed
// history.
func SessionBacked(engine ChatEngine) bool {
	backed, ok := engine.(sessionBackedEngine)
	return ok && backed.SessionBacked()
}

// PerSessionExecution reports whether the host supports parallel session
// execution.
func PerSessionExecution(runtime RuntimePort) bool {
	provider, ok := runtime.(perSessionExecutionEngine)
	return ok && provider.PerSessionExecution()
}

// toolKindSource 是「工具能力/权限类别判据」的可选引擎能力：判据本体唯一落在
// backend/tool/registry.KindOf，引擎实现只做同身份委托；本接口让主会话投影
// 取 kind 不必依赖任何 backend 包（依赖倒置：端口由消费方定义，装配处满足）。
type toolKindSource interface {
	ToolKindOf(toolName string) string
}

// ToolKindOfFor 返回引擎 runtime 的工具类别判据函数（唯一判据在
// backend/tool/registry.KindOf）；runtime 未实现该能力（或为 nil）时返回 nil，
// 投影侧按"未装配 ⇒ Kind 空串"回退，wire 与旧事件逐字兼容。
func ToolKindOfFor(runtime RuntimePort) func(string) string {
	source, ok := runtime.(toolKindSource)
	if !ok || source == nil {
		return nil
	}
	return source.ToolKindOf
}
