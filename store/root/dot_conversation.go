package root

import (
	"path/filepath"
	"regexp"
)

// dot_conversation.go —— Dot 对话的物理身份约定（docs/arch/dots-storage-jurisdiction.md §2.4）。
//
// 为什么放在 store/root：它是纯路径/命名机制（与 Hash/RandomID 同层），layout 与 hub 装配
// 都要用同一份判据；放进 store/dot 会让 layout 反向依赖领域包，放进 layout（internal）
// 又让 boot 不可达。
//
// 身份编码：Dot 对话复用会话引擎，引擎入口只认 (ProjectID, SessionID) 两个字符串
// （上游 Seele 的存储端口同形），所以 Dot 对话用保留 ProjectID `dot:<dot_id>` 表达，
// layout 在 SessionRoot 这一个 seam 上把它映射到 `<数据根>/dots/<dot_id>/dots_message/`。

const (
	// DotConversationProjectPrefix 是 Dot 对话保留 ProjectID 的前缀。
	DotConversationProjectPrefix = "dot:"
	// DotsDirName 是数据根下 Dot 子树目录名（与 legacy `dot/` 注册表目录区分）。
	DotsDirName = "dots"
	// DotMessageDirName 是 Dot 对话目录名（复用会话引擎布局：metadata/guide.json 等）。
	DotMessageDirName = "dots_message"
	// DotWorkdirName 是 Dot 虚拟工作区的工作目录名。
	DotWorkdirName = "workdir"

	// ChatSessionProjectPrefix 是聊天会话保留 ProjectID 的前缀（v30 M1，
	// docs/arch/dots-v2-session-centric-im.md §2.4）：所有单聊/群聊/传唤会话的
	// 唯一物理事实源 `<数据根>/chat_sessions/<chat_session_id>/`。
	ChatSessionProjectPrefix = "chat:"
	// ChatSessionsDirName 是数据根下聊天会话子树目录名。
	ChatSessionsDirName = "chat_sessions"
	// ChatSessionWorkdirName 是聊天会话虚拟工作区的工作目录名（与 Dot workdir 同形；
	// 纯管家进程不挂工程工具，这只是绑定解析的落点）。
	ChatSessionWorkdirName = "workdir"
)

var dotIDPattern = regexp.MustCompile(`^dot-[A-Za-z0-9_-]{1,64}$`)

// chatSessionIDPattern 收窄 `chat:` 前缀的会话 ID 形态：迁移进来的旧 master
// 对话（`s-dot-…`）与新建聊天会话（`cs-…`）共用这一条词法。
var chatSessionIDPattern = regexp.MustCompile(`^(?:s|cs)-[A-Za-z0-9_-]{1,96}$`)

// DotConversationProject 把 Dot ID 编码成保留 ProjectID。dotID 不合法（含路径分隔符、
// 空等）时仍返回编码串，但 ParseDotConversationProject 会拒绝——不合法 ID 永远
// 落回普通项目哈希目录，不可能逃逸出 `dots/`。
func DotConversationProject(dotID string) string {
	return DotConversationProjectPrefix + dotID
}

// ParseDotConversationProject 判定 projectID 是否为合法 Dot 对话保留 ID，并返回 Dot ID。
func ParseDotConversationProject(projectID string) (string, bool) {
	if len(projectID) <= len(DotConversationProjectPrefix) || projectID[:len(DotConversationProjectPrefix)] != DotConversationProjectPrefix {
		return "", false
	}
	id := projectID[len(DotConversationProjectPrefix):]
	if !dotIDPattern.MatchString(id) {
		return "", false
	}
	return id, true
}

// DotsRoot 返回数据根下的 `dots/` 目录；sessionsRoot 是会话 JSON 根（`<数据根>/sessions-json`），
// 与 hub 装配 `filepath.Dir(StorePath)` 同口径。
func DotsRoot(sessionsRoot string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(sessionsRoot)), DotsDirName)
}

// DotWorkdir 返回 Dot 虚拟工作区的工作目录 `<数据根>/dots/<dot_id>/workdir`
// （dataRoot = 数据根，不是 sessions-json）。
func DotWorkdir(dataRoot, dotID string) string {
	return filepath.Join(dataRoot, DotsDirName, dotID, DotWorkdirName)
}

// DotMessageRoot 返回某个 Dot 对话的物理根 `dots/<dot_id>/dots_message`。
//
// v30 M1 起：该位置是**兼容只读**的迁移源——首次启动把它的内容幂等迁入
// `chat_sessions/` 后冻结（原文件保留，不再有新写入）。
func DotMessageRoot(sessionsRoot, dotID string) string {
	return filepath.Join(DotsRoot(sessionsRoot), dotID, DotMessageDirName)
}

// ChatSessionProject 把聊天会话 ID 编码成保留 ProjectID（v30 M1）。
func ChatSessionProject(sessionID string) string {
	return ChatSessionProjectPrefix + sessionID
}

// ParseChatSessionProject 判定 projectID 是否为合法聊天会话保留 ID，并返回会话 ID。
func ParseChatSessionProject(projectID string) (string, bool) {
	if len(projectID) <= len(ChatSessionProjectPrefix) || projectID[:len(ChatSessionProjectPrefix)] != ChatSessionProjectPrefix {
		return "", false
	}
	id := projectID[len(ChatSessionProjectPrefix):]
	if !chatSessionIDPattern.MatchString(id) {
		return "", false
	}
	return id, true
}

// ChatSessionsRoot 返回数据根下的 `chat_sessions/` 目录；sessionsRoot 是会话 JSON
// 根（`<数据根>/sessions-json`），与 hub 装配 `filepath.Dir(StorePath)` 同口径。
func ChatSessionsRoot(sessionsRoot string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(sessionsRoot)), ChatSessionsDirName)
}

// ChatSessionRoot 返回某条聊天会话的物理根 `chat_sessions/<chat_session_id>`。
func ChatSessionRoot(sessionsRoot, sessionID string) string {
	return filepath.Join(ChatSessionsRoot(sessionsRoot), sessionID)
}

// ChatSessionWorkdir 返回聊天会话虚拟工作区的工作目录。
func ChatSessionWorkdir(dataRoot, sessionID string) string {
	return filepath.Join(dataRoot, ChatSessionsDirName, sessionID, ChatSessionWorkdirName)
}
