// Package chatsession owns the ChatSession aggregate: the single physical fact
// source for every direct / group / dot-summon chat conversation
// (`<dataRoot>/chat_sessions/<chat_session_id>/`, docs/arch/dots-v2-session-centric-im.md
// §2.4). It is the single writer of the chat session index
// (`_index/sessions.jsonl` append ledger + `sessions.json` atomic fold) and of
// the membership/ownership invariants on those rows.
//
// 领域归属（AGENTS.md §9 / §10）：聊天会话是独立于 Dot 与工程会话的聚合——
// 一条会话在磁盘只存一份（铁律 §0.5），多 Dot 经成员表共享同一分片；正文分片
// 由会话引擎按 layout seam `chat:<id>` 写（宿主持 epoch 单写者租约），本包只拥有
// **元数据与成员账本**，不复制第二套消息存储。
//
// 依赖方向：标准库 + store/root（WriteAtomic/RandomID）。禁止根 store、
// application、backend、contract（词表字面量在本包声明）、其它 store 领域包。
package chatsession

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// SchemaVersion 是会话索引账本/折叠表的 schema 版本；不认识时显式拒绝。
const SchemaVersion = 1

// IndexDir / LedgerFile / FoldFile 是索引的物理形状
// （`<dataRoot>/chat_sessions/_index/`）。
const (
	IndexDir   = "_index"
	LedgerFile = "sessions.jsonl"
	FoldFile   = "sessions.json"
)

// 形态词表（封闭；与 contract/dto.DotChatKind 同词表，字面量在本包声明）。
const (
	KindDirect = "direct"
	KindGroup  = "group"
	KindDotA2A = "dot_a2a"
)

// 相对角色词表（成员资格在成员表里按顺序表达；首成员即建群 owner）。
const (
	RoleOwner       = "owner"
	RoleCoordinator = "coordinator"
	RoleMember      = "member"
)

// 会话状态词表：active 正常可写；orphan 只读归档（S25：群内已无任何存活 Dot）。
const (
	StateActive = "active"
	StateOrphan = "orphan"
)

// 成员权限词表（裁决表 DotSessionOwnership.Grants 的投影口径）。
const (
	GrantRead     = "read"
	GrantSpeak    = "speak"
	GrantDispatch = "dispatch"
	GrantManage   = "manage"
)

// sessionIDPattern 与 store/root 的 chat: 词法同源（cs- 新建 / s- 迁移）。
func validSessionID(id string) bool {
	_, ok := storeroot.ParseChatSessionProject("chat:" + id)
	return ok
}

// Session 是聊天会话聚合的一行（索引折叠表里的权威投影）。
type Session struct {
	SessionID        string `json:"session_id"`
	Kind             string `json:"kind"`
	Title            string `json:"title,omitempty"`
	OwnerDotID       string `json:"owner_dot_id"`
	CoordinatorDotID string `json:"coordinator_dot_id,omitempty"`
	// Members 是在册成员 Dot（含 owner；顺序 = 加入顺序——S25 顺位继承依赖它）。
	Members      []string  `json:"members,omitempty"`
	State        string    `json:"state"`
	CreatedAt    time.Time `json:"created_at,omitempty"`
	LastActiveAt time.Time `json:"last_active_at,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// LedgerRow 是追加账本的一行（事实流水，不回滚；折叠表由它 last-wins 派生）。
type LedgerRow struct {
	At      string  `json:"at"`
	Kind    string  `json:"kind"` // create | invite | leave | update | transfer
	Session Session `json:"session"`
}

// CreateInput 是 Create 的入参。
type CreateInput struct {
	// SessionID 留空 = 生成 `cs-<random>`；迁移路径显式带 `s-<dot_id>`（旧 master
	// 对话迁移后 ID 不变，历史引用零破坏）。
	SessionID        string
	Kind             string
	Title            string
	OwnerDotID       string
	CoordinatorDotID string
	// Members 是首批在册成员（owner 会自动补进头部；重复成员显式拒绝）。
	Members []string
}

// Store 是聊天会话索引的持久化面（按 dataRoot 分片互斥）。
type Store struct {
	locks sync.Map
}

// New 构造聊天会话索引持久化面。
func New() *Store { return &Store{} }

func (s *Store) lock(path string) *sync.Mutex {
	value, _ := s.locks.LoadOrStore(path, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// IndexPath / LedgerPath / FoldPath 返回索引物理路径。
func IndexPath(dataRoot string) string {
	return filepath.Join(dataRoot, storeroot.ChatSessionsDirName, IndexDir)
}

func LedgerPath(dataRoot string) string {
	return filepath.Join(IndexPath(dataRoot), LedgerFile)
}

func FoldPath(dataRoot string) string {
	return filepath.Join(IndexPath(dataRoot), FoldFile)
}

// NewSessionID 生成一条新聊天会话 ID（`cs-<random>`）。
func NewSessionID() string {
	return "cs-" + storeroot.RandomID()
}

// Create 登记一条聊天会话（追加账本 + 折叠表原子更新）。
//
// 结构不变式：形态词表封闭；owner 必填且恒在成员表头部；coordinator（若设）必须
// 同时在成员表；成员去重显式拒绝；ID 词法必须匹配 chat: 前缀词表。
func (s *Store) Create(dataRoot string, input CreateInput) (Session, error) {
	session := Session{
		SessionID:        strings.TrimSpace(input.SessionID),
		Kind:             strings.TrimSpace(input.Kind),
		Title:            strings.TrimSpace(input.Title),
		OwnerDotID:       strings.TrimSpace(input.OwnerDotID),
		CoordinatorDotID: strings.TrimSpace(input.CoordinatorDotID),
		State:            StateActive,
	}
	if session.SessionID == "" {
		session.SessionID = NewSessionID()
	}
	if !validSessionID(session.SessionID) {
		return Session{}, fmt.Errorf("store/chatsession: session id %q 不在词法内（s-… / cs-…）", session.SessionID)
	}
	switch session.Kind {
	case KindDirect, KindGroup, KindDotA2A:
	default:
		return Session{}, fmt.Errorf("store/chatsession: kind %q 不在词表内（direct|group|dot_a2a）", session.Kind)
	}
	if session.OwnerDotID == "" {
		return Session{}, errors.New("store/chatsession: 缺少 owner_dot_id")
	}
	members := make([]string, 0, len(input.Members)+1)
	seen := map[string]struct{}{}
	appendMember := func(id string, head bool) error {
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("store/chatsession: 成员 id 为空")
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("store/chatsession: 成员 %q 重复", id)
		}
		seen[id] = struct{}{}
		if head {
			members = append([]string{id}, members...)
		} else {
			members = append(members, id)
		}
		return nil
	}
	for _, id := range input.Members {
		if id == session.OwnerDotID {
			continue // owner 恒在头部，去重
		}
		if err := appendMember(id, false); err != nil {
			return Session{}, err
		}
	}
	if err := appendMember(session.OwnerDotID, true); err != nil {
		return Session{}, err
	}
	session.Members = members
	if session.CoordinatorDotID != "" && !containsID(session.Members, session.CoordinatorDotID) {
		return Session{}, errors.New("store/chatsession: coordinator 必须同时在成员表（领导也是群成员）")
	}
	now := time.Now().UTC()
	session.CreatedAt = now
	session.LastActiveAt = now
	session.UpdatedAt = now
	if err := normalizeMembers(&session); err != nil {
		return Session{}, err
	}
	// 不做 upsert：已存在显式拒绝（覆盖会抹掉别人写的行）。
	if _, found, getErr := s.Get(dataRoot, session.SessionID); getErr == nil && found {
		return Session{}, fmt.Errorf("store/chatsession: 会话 %q 已存在（不做 upsert）", session.SessionID)
	}
	if err := s.append(dataRoot, LedgerRow{At: now.Format(time.RFC3339Nano), Kind: "create", Session: session}); err != nil {
		return Session{}, err
	}
	return session, nil
}

// Get 读一条会话（不存在返回 ok=false）。
func (s *Store) Get(dataRoot, sessionID string) (Session, bool, error) {
	sessions, err := s.List(dataRoot)
	if err != nil {
		return Session{}, false, err
	}
	for _, item := range sessions {
		if item.SessionID == strings.TrimSpace(sessionID) {
			return item, true, nil
		}
	}
	return Session{}, false, nil
}

// List 读全部会话（折叠表优先；账本可完整重建折叠表——崩溃自愈）。
func (s *Store) List(dataRoot string) ([]Session, error) {
	path := FoldPath(dataRoot)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// 折叠表缺失（首次/崩溃后）：从账本重建（账本是唯一权威事实源）。
		rows, rowErr := decodeRows(LedgerPath(dataRoot))
		if rowErr != nil {
			return nil, rowErr
		}
		sessions := foldRows(rows)
		if len(sessions) > 0 {
			if writeErr := writeFold(path, sessions); writeErr != nil {
				return nil, writeErr
			}
		}
		return sessions, nil
	case err != nil:
		return nil, err
	}
	var sessions []Session
	if err := json.Unmarshal(data, &sessions); err != nil {
		return nil, fmt.Errorf("store/chatsession: decode fold: %w", err)
	}
	return sessions, nil
}

// Invite 把一个 Dot 拉进会话（actor 必须是 owner/coordinator；orphan 只读拒绝）。
func (s *Store) Invite(dataRoot, sessionID, actorDotID, dotID, role string) (Session, error) {
	return s.mutate(dataRoot, sessionID, "invite", func(session *Session) error {
		if err := authorizeManage(session, actorDotID); err != nil {
			return err
		}
		if containsID(session.Members, dotID) {
			return fmt.Errorf("store/chatsession: dot %q 已是成员", dotID)
		}
		role = strings.TrimSpace(role)
		switch role {
		case "", RoleMember, RoleCoordinator, RoleOwner:
		default:
			return fmt.Errorf("store/chatsession: 角色 %q 不在词表内", role)
		}
		if role == RoleOwner || role == RoleCoordinator {
			session.CoordinatorDotID = dotID
		}
		session.Members = append(session.Members, strings.TrimSpace(dotID))
		return nil
	})
}

// Leave 让一个成员退出会话（S25 顺位继承）：
//   - owner 退群 → coordinator 优先继承，否则最早加入的 member 次之（写账本留痕）；
//   - 最后一个成员退群 → 会话转 orphan 只读归档（继续可读，不可再写）。
func (s *Store) Leave(dataRoot, sessionID, dotID string) (Session, error) {
	return s.mutate(dataRoot, sessionID, "transfer", func(session *Session) error {
		if !containsID(session.Members, dotID) {
			return fmt.Errorf("store/chatsession: dot %q 不是会话成员（not_in_jurisdiction）", dotID)
		}
		session.Members = removeID(session.Members, dotID)
		if session.CoordinatorDotID == dotID {
			session.CoordinatorDotID = ""
		}
		if session.OwnerDotID == dotID {
			// 顺位继承：coordinator 优先（当前仍在成员表里的），否则最早加入的 member。
			for _, candidate := range orderedSuccessors(session, dotID) {
				if containsID(session.Members, candidate) {
					session.OwnerDotID = candidate
					break
				}
			}
		}
		if len(session.Members) == 0 {
			// 全员退群：orphan 只读归档（不删行——历史引用仍在）。
			session.OwnerDotID = ""
			session.CoordinatorDotID = ""
			session.State = StateOrphan
			return nil
		}
		if session.OwnerDotID == "" {
			session.OwnerDotID = session.Members[0]
		}
		if session.CoordinatorDotID != "" && !containsID(session.Members, session.CoordinatorDotID) {
			session.CoordinatorDotID = ""
		}
		return nil
	})
}

// orderedSuccessors 返回继承候选序：coordinator 最先，其余按成员表原序（= 加入顺序）。
func orderedSuccessors(session *Session, removedID string) []string {
	out := make([]string, 0, len(session.Members)+1)
	if session.CoordinatorDotID != "" && session.CoordinatorDotID != removedID {
		out = append(out, session.CoordinatorDotID)
	}
	out = append(out, session.Members...)
	return out
}

// SetCoordinator 设置/更换领导 Dot（owner 或现任 coordinator 可执行）。
func (s *Store) SetCoordinator(dataRoot, sessionID, actorDotID, dotID string) (Session, error) {
	return s.mutate(dataRoot, sessionID, "update", func(session *Session) error {
		if err := authorizeManage(session, actorDotID); err != nil {
			return err
		}
		if dotID != "" && !containsID(session.Members, dotID) {
			return fmt.Errorf("store/chatsession: coordinator %q 必须同时在成员表", dotID)
		}
		session.CoordinatorDotID = strings.TrimSpace(dotID)
		return nil
	})
}

// Touch 刷新会话最近活跃时间（唤醒/收发消息时调用；orphan 不刷新）。
func (s *Store) Touch(dataRoot, sessionID string, at time.Time) error {
	_, err := s.mutate(dataRoot, sessionID, "update", func(session *Session) error {
		session.LastActiveAt = at.UTC()
		return nil
	})
	return err
}

// mutate 是全部写操作的共同骨架：折叠读 → 不变式改写 → 追加账本 → 折叠原子替换。
// orphan 会话结构性只读（写操作一律拒绝）。
func (s *Store) mutate(dataRoot, sessionID, ledgerKind string, change func(*Session) error) (Session, error) {
	path := FoldPath(dataRoot)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()

	sessions, err := s.List(dataRoot)
	if err != nil {
		return Session{}, err
	}
	index := -1
	for i, item := range sessions {
		if item.SessionID == strings.TrimSpace(sessionID) {
			index = i
			break
		}
	}
	if index < 0 {
		return Session{}, fmt.Errorf("store/chatsession: 会话 %q 不存在", sessionID)
	}
	session := sessions[index].clone()
	if session.State == StateOrphan {
		// orphan 是只读终态：一切写操作在唯一咽喉点结构性拒绝。
		return Session{}, fmt.Errorf("store/chatsession: 会话 %q 已 orphan 归档（只读）", sessionID)
	}
	if err := change(&session); err != nil {
		return Session{}, err
	}
	now := time.Now().UTC()
	session.UpdatedAt = now
	if err := normalizeMembers(&session); err != nil {
		return Session{}, err
	}
	if err := s.append(dataRoot, LedgerRow{At: now.Format(time.RFC3339Nano), Kind: ledgerKind, Session: session}); err != nil {
		return Session{}, err
	}
	return session, nil
}

// append 追加一行账本（截残尾 → Sync）并原子替换折叠表（写序与崩溃自愈口径同
// store/dot 的指针账本：jsonl 是权威事实源，fold 可完整重建）。
func (s *Store) append(dataRoot string, row LedgerRow) error {
	if err := os.MkdirAll(IndexPath(dataRoot), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(row)
	if err != nil {
		return err
	}
	ledgerPath := LedgerPath(dataRoot)
	file, err := os.OpenFile(ledgerPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	// 以账本最后一行为准折叠（last-wins），保证 fold 与 ledger 逐字一致。
	rows, err := decodeRows(ledgerPath)
	if err != nil {
		return err
	}
	return writeFold(FoldPath(dataRoot), foldRows(rows))
}

// decodeRows 读账本（末尾半行是崩溃残尾，跳过不报错）。
func decodeRows(path string) ([]LedgerRow, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []LedgerRow{}, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []LedgerRow
	for index, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row LedgerRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			if index == len(strings.Split(strings.TrimRight(string(data), "\n"), "\n"))-1 {
				break
			}
			return nil, fmt.Errorf("store/chatsession: decode ledger row: %w", err)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// foldRows 把账本折成会话表（按 SessionID last-wins；orphan 行保留）。
func foldRows(rows []LedgerRow) []Session {
	byID := map[string]Session{}
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Kind == "delete" {
			// 墓碑行：折叠表剔除该会话（历史引用仍可在账本追溯）。
			delete(byID, row.Session.SessionID)
			continue
		}
		id := row.Session.SessionID
		if _, ok := byID[id]; !ok {
			order = append(order, id)
		}
		byID[id] = row.Session
	}
	out := make([]Session, 0, len(order))
	for _, id := range order {
		if session, ok := byID[id]; ok {
			out = append(out, session)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

func writeFold(path string, sessions []Session) error {
	payload, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return err
	}
	return storeroot.WriteAtomic(path, payload, 0o600)
}

// authorizeManage 是 manage 类操作（invite/换领导）的管辖权判据：owner 或 coordinator。
func authorizeManage(session *Session, actorDotID string) error {
	if session.State == StateOrphan {
		return errors.New("store/chatsession: 会话已 orphan 归档（只读）")
	}
	actorDotID = strings.TrimSpace(actorDotID)
	if actorDotID != session.OwnerDotID && actorDotID != session.CoordinatorDotID {
		return fmt.Errorf("store/chatsession: dot %q 不是 owner/coordinator（not_in_jurisdiction）", actorDotID)
	}
	return nil
}

// normalizeMembers 钉成员表结构不变式：非空、去重、owner 恒在头部、词法合法。
func normalizeMembers(session *Session) error {
	if len(session.Members) == 0 && session.State != StateOrphan {
		return errors.New("store/chatsession: 成员表为空（用 Leave 收敛到 orphan，不手工清空）")
	}
	seen := map[string]struct{}{}
	for _, id := range session.Members {
		if id == "" {
			return errors.New("store/chatsession: 成员 id 为空")
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("store/chatsession: 成员 %q 重复", id)
		}
		seen[id] = struct{}{}
	}
	if session.State == StateActive {
		if len(session.Members) == 0 || session.Members[0] != session.OwnerDotID {
			return fmt.Errorf("store/chatsession: owner %q 必须在成员表头部", session.OwnerDotID)
		}
	}
	return nil
}

func containsID(ids []string, id string) bool {
	for _, item := range ids {
		if strings.TrimSpace(item) == strings.TrimSpace(id) {
			return true
		}
	}
	return false
}

func removeID(ids []string, id string) []string {
	out := make([]string, 0, len(ids))
	for _, item := range ids {
		if strings.TrimSpace(item) != strings.TrimSpace(id) {
			out = append(out, item)
		}
	}
	return out
}

func (s Session) clone() Session {
	out := s
	out.Members = append([]string(nil), s.Members...)
	return out
}

// ListForDot 返回某 Dot 参与的全部会话（成员表包含即算；orphan 行不含成员，
// 不在列——只读归档的会话不归属任何 Dot）。
func (s *Store) ListForDot(dataRoot, dotID string) ([]Session, error) {
	sessions, err := s.List(dataRoot)
	if err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(sessions))
	for _, session := range sessions {
		if containsID(session.Members, dotID) {
			out = append(out, session)
		}
	}
	return out, nil
}

// Delete 删除一条聊天会话的索引行（账本落 kind=delete 墓碑；折叠表移除该行）。
// 正文分片的物理清理归宿主侧会话删除链，本包只管元数据账本。
func (s *Store) Delete(dataRoot, sessionID string) error {
	path := FoldPath(dataRoot)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()

	sessions, err := s.List(dataRoot)
	if err != nil {
		return err
	}
	index := -1
	for i, item := range sessions {
		if item.SessionID == strings.TrimSpace(sessionID) {
			index = i
			break
		}
	}
	if index < 0 {
		return fmt.Errorf("store/chatsession: 会话 %q 不存在", sessionID)
	}
	now := time.Now().UTC()
	if err := s.append(dataRoot, LedgerRow{At: now.Format(time.RFC3339Nano), Kind: "delete",
		Session: Session{SessionID: strings.TrimSpace(sessionID), Kind: sessions[index].Kind, UpdatedAt: now}}); err != nil {
		return err
	}
	// 折叠表重建（delete 墓碑行在 foldRows 剔除）。
	rows, err := decodeRows(LedgerPath(dataRoot))
	if err != nil {
		return err
	}
	return writeFold(path, foldRows(rows))
}
