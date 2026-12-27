package store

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

	"github.com/RedHuang-0622/seelex/contract/dto"
	storelayout "github.com/RedHuang-0622/seelex/store/internal/layout"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 本文件是**会话目录扫描**（wi-p3-reindex 的盘面读法）：从 store 数据根枚举
// `project-*/session-*/`，把每个会话的「身份 / 标题 / 更新时间 / 最大已落盘 seq」
// 读成一行事实，供 hub 冷启动重建索引。
//
// 三条硬纪律（都在判据里）：
//  1. **身份与 seq 必须从内容读**，不许由目录名或 mtime 推断。目录名是 hash，
//     本身不含会话 ID；last_seq 只能从事件库文件里读出来（"为了快只扫目录名"
//     是明令禁止的形态——那会让推送 seq 从 1 重来，观察者按 (session_id,seq)
//     去重会把新事件当旧的丢掉）。
//  2. **单条目录损坏不得让整体失败**：逐目录收集成 SessionScan.Failures 继续扫。
//  3. seq 读不出来时**不索引该会话**（fail-closed）：给一个 0 当起点比不给更危险，
//     它会让重启后的新事件号与盘上旧号相撞。
//
// 数据根不存在（全新安装）按空目录处理，不算错误。

// ScannedSession 是一个会话目录扫出来的一行事实。
type ScannedSession struct {
	SessionID    string
	Title        string
	UpdatedAt    time.Time
	IsSubsession bool
	Ephemeral    bool
	// LastSeq 是事件库里最大的已落盘 seq（0 = 该会话还没有事件）。
	LastSeq uint64
	// Parents 是档案（guide）里的溯源：这条会话的上级。旧档案没有这一块，读成空。
	Parents []string
	// Launch 是档案里的启动信息（hub 按档案拉起下级的读数）；旧档案为 nil。
	Launch *dto.SessionLaunch
	// Topology 是上级会话的下属会话表（模块头 session_topology）的载荷原文。这里
	// 只搬运不解码：指针行的解码与规整归 store/sessiontopology（指针核的使用方），
	// 根包不 import 领域包。没有拓扑表时为 nil。
	Topology json.RawMessage
	// TopologyError 非空表示拓扑表读不动（损坏 / 校验和不符）。它是可选装饰，
	// 不让会话判坏，只如实带回去给图索引记一笔。
	TopologyError string
}

// SessionScanFailure 是一条扫不动的目录（数据根相对路径 + 人话原因）。
type SessionScanFailure struct {
	Path   string
	Reason string
}

// SessionScan 是一次扫描的结果。
type SessionScan struct {
	Sessions []ScannedSession
	Failures []SessionScanFailure
}

// SessionScanner 扫描一个 store 数据根（json 布局：`<root>/project-*/session-*/`）。
//
// root 是 jsonRepository.root（即 `<dataRoot>/sessions-json`），不是 `-store`
// 参数值；两者差一层，拼错了就是一个"看起来对"的第二个数据根。
type SessionScanner struct {
	root string
}

// NewSessionScanner 构造一个扫描器。
func NewSessionScanner(root string) *SessionScanner {
	return &SessionScanner{root: filepath.Clean(root)}
}

// Root 返回扫描的数据根。
func (s *SessionScanner) Root() string {
	if s == nil {
		return ""
	}
	return s.root
}

// ScanSessions 枚举数据根下的全部会话目录。
//
// 返回 error 只表示"数据根整体读不出来"（不存在 → 空结果，不算错误）。
func (s *SessionScanner) ScanSessions(ctx context.Context) (SessionScan, error) {
	if s == nil || strings.TrimSpace(s.root) == "" {
		return SessionScan{}, errors.New("store: 会话扫描缺少数据根")
	}
	projects, err := os.ReadDir(s.root)
	if errors.Is(err, os.ErrNotExist) {
		return SessionScan{}, nil // 全新安装：还没有任何会话目录
	}
	if err != nil {
		return SessionScan{}, fmt.Errorf("store: 读数据根 %q: %w", s.root, err)
	}
	scan := SessionScan{}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Name() < projects[j].Name() })
	for _, project := range projects {
		if !project.IsDir() || !strings.HasPrefix(project.Name(), "project-") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return SessionScan{}, err
		}
		projectDir := filepath.Join(s.root, project.Name())
		sessions, readErr := os.ReadDir(projectDir)
		if readErr != nil {
			scan.Failures = append(scan.Failures, SessionScanFailure{
				Path: project.Name(), Reason: fmt.Sprintf("读项目目录失败：%v", readErr),
			})
			continue
		}
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].Name() < sessions[j].Name() })
		for _, session := range sessions {
			if !session.IsDir() || !strings.HasPrefix(session.Name(), "session-") {
				continue
			}
			relative := project.Name() + "/" + session.Name()
			scanned, reason := scanSessionDir(filepath.Join(projectDir, session.Name()), false)
			if reason != "" {
				scan.Failures = append(scan.Failures, SessionScanFailure{Path: relative, Reason: reason})
				continue
			}
			scan.Sessions = append(scan.Sessions, scanned)
		}
	}
	// v30 M1：同步扫描 `<dataRoot>/chat_sessions/<chat_session_id>/`，避免 Dot 1:1 / 群聊
	// 会话在 Hub 重启重建时漏扫（漏扫会导致 LastSeq=0 被误判为未物化空草稿）。
	s.scanChatSessions(ctx, &scan)
	return scan, nil
}

func (s *SessionScanner) scanChatSessions(ctx context.Context, scan *SessionScan) {
	chatRoot := storeroot.ChatSessionsRoot(s.root)
	entries, err := os.ReadDir(chatRoot)
	if err != nil {
		return
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	indexByID := make(map[string]int, len(scan.Sessions))
	for i, item := range scan.Sessions {
		indexByID[item.SessionID] = i
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "_index" {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		dir := filepath.Join(chatRoot, entry.Name())
		// 跳过仅有 framework-events.json 的未物化目录（与 active / locateSessionRows 同口径）。
		if !isLayoutSessionDir(dir) {
			continue
		}
		scanned, reason := scanSessionDir(dir, true)
		if reason != "" {
			scan.Failures = append(scan.Failures, SessionScanFailure{
				Path: storeroot.ChatSessionsDirName + "/" + entry.Name(), Reason: reason,
			})
			continue
		}
		if existingIdx, ok := indexByID[scanned.SessionID]; ok {
			if scanned.LastSeq > scan.Sessions[existingIdx].LastSeq {
				scan.Sessions[existingIdx] = scanned
			}
			continue
		}
		indexByID[scanned.SessionID] = len(scan.Sessions)
		scan.Sessions = append(scan.Sessions, scanned)
	}
}

// scanSessionDir 读一个会话目录；返回 reason 非空即"这条目录不能用"（不影响其余）。
// rawDirName=true 表示 chat_sessions/<session_id>/ 布局（目录名直接等于 session_id）；
// false 表示 sessions-json/project-*/session-<hash>/ 布局。
func scanSessionDir(dir string, rawDirName bool) (ScannedSession, string) {
	guide, reason := readSessionGuide(dir, rawDirName)
	if reason != "" {
		return ScannedSession{}, reason
	}
	title, updatedAt := readSessionTitle(dir)
	if updatedAt.IsZero() {
		updatedAt = guide.updatedAt
	}
	lastSeq, reason := readSessionLastSeq(dir)
	if reason != "" {
		return ScannedSession{}, reason
	}
	topology, topologyErr := readSessionTopology(dir)
	scanned := ScannedSession{
		SessionID:    guide.sessionID,
		Title:        title,
		UpdatedAt:    updatedAt,
		IsSubsession: guide.subsession,
		Ephemeral:    guide.ephemeral,
		LastSeq:      lastSeq,
		Parents:      guide.parents,
		Launch:       guide.launch,
		Topology:     topology,
	}
	if topologyErr != nil {
		scanned.TopologyError = fmt.Sprintf("读 session_topology head 失败：%v", topologyErr)
	}
	return scanned, ""
}

// readSessionTopology 读上级会话的下属会话表 head，只取载荷原文。
func readSessionTopology(dir string) (json.RawMessage, error) {
	head, err := storelayout.ReadHeadAt(dir, storelayout.ModuleSessionTopology)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			var absent json.RawMessage // 拓扑表头不存在时返回 nil 载荷，保持 ScannedSession.Topology 为 nil
			return absent, nil
		}
		return nil, err
	}
	return head.Payload, nil
}

type scannedGuideMeta struct {
	sessionID  string
	updatedAt  time.Time
	subsession bool
	ephemeral  bool
	parents    []string
	launch     *dto.SessionLaunch
}

// readSessionGuide 从 metadata/guide.json 读会话身份（目录名只是 hash，不含身份）。
//
// 额外校验目录名 == "session-"+Hash(session_id)：目录被改名/错拷时，身份与
// 落点就不一致了——这种目录宁可报坏，也不能拿它当另一个会话的落点。
func readSessionGuide(dir string, rawDirName bool) (scannedGuideMeta, string) {
	path := filepath.Join(dir, "metadata", "guide.json")
	data, err := storeroot.ReadSharedFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return scannedGuideMeta{}, "缺少 metadata/guide.json（无法从内容确定会话身份）"
	}
	if err != nil {
		return scannedGuideMeta{}, fmt.Sprintf("读 metadata/guide.json 失败：%v", err)
	}
	// 解码形状只有一份：layout.Guide（溯源与启动信息这两个可选块也在它上面）。
	var guide storelayout.Guide
	if err := json.Unmarshal(data, &guide); err != nil {
		return scannedGuideMeta{}, fmt.Sprintf("metadata/guide.json 不是合法 JSON：%v", err)
	}
	if strings.TrimSpace(guide.SessionID) == "" {
		return scannedGuideMeta{}, "metadata/guide.json 里 session_id 为空（无法确定会话身份）"
	}
	want := "session-" + storeroot.Hash(guide.SessionID)
	if rawDirName {
		want = guide.SessionID
	}
	if want != filepath.Base(dir) {
		return scannedGuideMeta{}, fmt.Sprintf(
			"目录名与内容不一致：guide.session_id=%q 应对应 %q，实际目录 %q",
			guide.SessionID, want, filepath.Base(dir))
	}
	updatedAt := guide.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = guide.CreatedAt
	}
	return scannedGuideMeta{
		sessionID:  guide.SessionID,
		updatedAt:  updatedAt.UTC(),
		subsession: guide.Subsession,
		ephemeral:  guide.Ephemeral,
		parents:    guide.Parents,
		launch:     guide.Launch,
	}, ""
}

// readSessionTitle 读目录枚举面（metadata/message.json 的 head.Meta）。
//
// 标题/更新时间是**装饰**：读不出来只影响排序与显示，不影响 seq 安全，
// 所以这里一律宽容（返回零值），不把会话判坏。
func readSessionTitle(dir string) (title string, updatedAt time.Time) {
	data, err := storeroot.ReadSharedFile(filepath.Join(dir, "metadata", "message.json"))
	if err != nil {
		return "", time.Time{}
	}
	var envelope moduleHeadFile
	if json.Unmarshal(data, &envelope) != nil {
		return "", time.Time{}
	}
	head, err := decodeHeadPayload[messageHead](envelope)
	if err != nil {
		return "", time.Time{}
	}
	updatedAt = head.Meta.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = envelope.UpdatedAt
	}
	return head.Meta.Summary, updatedAt.UTC()
}

// readSessionLastSeq reads the published message-head watermark. The message
// event source is authoritative; framework-events.json is only a legacy
// fallback for directories that predate a published message head.
func readSessionLastSeq(dir string) (uint64, string) {
	path := filepath.Join(dir, "metadata", "message.json")
	data, err := storeroot.ReadSharedFile(path)
	if err == nil {
		var envelope moduleHeadFile
		if err := json.Unmarshal(data, &envelope); err != nil {
			return 0, fmt.Sprintf("message head 损坏（无法确定 last_seq，按 fail-closed 不索引该会话）：%v", err)
		}
		head, err := decodeHeadPayload[messageHead](envelope)
		if err != nil {
			return 0, fmt.Sprintf("message head payload 损坏（无法确定 last_seq，按 fail-closed 不索引该会话）：%v", err)
		}
		return head.LastSeq, ""
	}
	if !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Sprintf("读 message head 失败（无法确定 last_seq，按 fail-closed 不索引该会话）：%v", err)
	}

	// Legacy fallback: old split data may have only the event log.
	entries, present, err := readEventLogFilePresent(filepath.Join(dir, frameworkEventLogFile))
	if err != nil {
		return 0, fmt.Sprintf("事件库损坏（无法确定 last_seq，按 fail-closed 不索引该会话）：%v", err)
	}
	last := maxEventSeq(entries)
	// Older split builds wrote host events into the default project directory
	// while guide/message files lived in the session's bound project. If the
	// project-owned log is absent or still empty, also inspect same-named
	// session directories under sibling project-* roots and take the maximum.
	// New writes always use the bound project; this only preserves the seq
	// baseline for pre-migration data.
	if present && last > 0 {
		return last, ""
	}
	siblings, siblingErr := siblingProjectEventEntries(dir)
	if siblingErr != nil {
		return 0, fmt.Sprintf("读取历史项目事件库失败（无法确定 last_seq）：%v", siblingErr)
	}
	if siblingLast := maxEventSeq(siblings); siblingLast > last {
		last = siblingLast
	}
	if present || len(siblings) > 0 {
		return last, ""
	}
	// v1 遗留布局（未迁移的 events.json）：并进来取最大，别让老会话的 seq 从头开始。
	legacy, legacyErr := legacyEventLogEntries(dir)
	if legacyErr != nil {
		return 0, fmt.Sprintf("遗留事件库损坏（无法确定 last_seq）：%v", legacyErr)
	}
	if seq := maxEventSeq(legacy); seq > last {
		last = seq
	}
	return last, ""
}

func siblingProjectEventEntries(sessionDir string) ([]EventLogEntry, error) {
	sessionName := filepath.Base(sessionDir)
	projectDir := filepath.Dir(sessionDir)
	root := filepath.Dir(projectDir)
	projects, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []EventLogEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	var merged []EventLogEntry
	for _, project := range projects {
		if !project.IsDir() || !strings.HasPrefix(project.Name(), "project-") {
			continue
		}
		candidate := filepath.Join(root, project.Name(), sessionName)
		if samePath(candidate, sessionDir) {
			continue
		}
		entries, present, readErr := readEventLogFilePresent(filepath.Join(candidate, frameworkEventLogFile))
		if readErr != nil {
			return nil, readErr
		}
		if present {
			merged = mergeEventLogEntries(merged, entries)
		}
	}
	return merged, nil
}

func samePath(left, right string) bool {
	leftAbs, leftErr := filepath.Abs(left)
	rightAbs, rightErr := filepath.Abs(right)
	if leftErr != nil || rightErr != nil {
		return filepath.Clean(left) == filepath.Clean(right)
	}
	return strings.EqualFold(leftAbs, rightAbs)
}

// maxEventSeq 返回事件库里的最大 seq（空库 = 0）。
func maxEventSeq(entries []EventLogEntry) uint64 {
	var last uint64
	for _, entry := range entries {
		if entry.Seq > last {
			last = entry.Seq
		}
	}
	return last
}

// legacyEventLogEntries 读 v1 布局遗留的 events.json（session 根 + 各 generation 目录）。
func legacyEventLogEntries(dir string) ([]EventLogEntry, error) {
	merged, err := readEventLogFile(filepath.Join(dir, frameworkEventLegacyFile))
	if err != nil {
		return nil, err
	}
	children, readErr := os.ReadDir(dir)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return merged, nil
		}
		return nil, readErr
	}
	for _, child := range children {
		if !child.IsDir() || !strings.HasPrefix(child.Name(), "generation-") {
			continue
		}
		legacy, legacyErr := readEventLogFile(filepath.Join(dir, child.Name(), frameworkEventLegacyFile))
		if legacyErr != nil {
			return nil, legacyErr
		}
		merged = mergeEventLogEntries(merged, legacy)
	}
	return merged, nil
}
