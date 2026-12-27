package dot

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/store/pointer"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// pointer_store.go —— `dots/<owner>/dots_pointer.jsonl`（追加式账本）与
// `dots/<owner>/dots_pointer_owner.json`（所有权 KV）的持久化实现（§2.4）。
//
// 写序（崩溃一致）：先截残尾追加 jsonl 并 Sync → 再基于 fold 结果原子替换 owner KV。
// 读面与崩溃恢复：jsonl fold 是唯一权威事实源；KV 缺失/损坏/滞后时可随时从 fold 重建。

const (
	// PointerLedgerFile 是追加式指针账本文件名。
	PointerLedgerFile = "dots_pointer.jsonl"
	// PointerOwnerFile 是所有权 KV 文件名（ptr_id → owner + grants）。
	PointerOwnerFile = "dots_pointer_owner.json"
	// PointerOwnerSchemaVersion 是 owner KV 的 schema 版本。
	PointerOwnerSchemaVersion = 1
)

// PointerOwnerRecord 是所有权 KV 表里的一条记录。
type PointerOwnerRecord struct {
	SessionID   string              `json:"session_id"`
	WorkspaceID string              `json:"workspace_id,omitempty"`
	Owner       string              `json:"owner"`
	Grants      map[string][]string `json:"grants,omitempty"`
	State       string              `json:"state"`
	UpdatedAt   time.Time           `json:"updated_at,omitempty"`
}

// PointerOwnerTable 是 `dots_pointer_owner.json` 的整份结构。
type PointerOwnerTable struct {
	SchemaVersion int                           `json:"schema_version"`
	Pointers      map[string]PointerOwnerRecord `json:"pointers"`
	UpdatedAt     time.Time                     `json:"updated_at,omitempty"`
}

// PointerLedgerPath 返回某个 owner Dot 的指针账本路径。
func PointerLedgerPath(dataRoot, ownerDotID string) string {
	return filepath.Join(dataRoot, storeroot.DotsDirName, strings.TrimSpace(ownerDotID), PointerLedgerFile)
}

// PointerOwnerPath 返回某个 owner Dot 的所有权 KV 路径。
func PointerOwnerPath(dataRoot, ownerDotID string) string {
	return filepath.Join(dataRoot, storeroot.DotsDirName, strings.TrimSpace(ownerDotID), PointerOwnerFile)
}

// PointerStore 管理数据根下全部 Dot 的指针账本与所有权 KV。
//
// 按 dataRoot 分片加锁：保证同一 session_id 在 100 并发派发下至多产生 1 条 active 指针，
// 同时与对话消息写入（storeEngine）互不争锁。
type PointerStore struct {
	locks sync.Map // clean(dataRoot) → *sync.Mutex
}

// NewPointerStore 构造指针持久化面。
func NewPointerStore() *PointerStore {
	return &PointerStore{}
}

func (s *PointerStore) lock(dataRoot string) *sync.Mutex {
	key := filepath.Clean(strings.TrimSpace(dataRoot))
	value, _ := s.locks.LoadOrStore(key, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// Register 为一条任务会话登记 active 指针（同一 session_id 幂等：已有同 owner 的
// active 指针时直接返回原指针；已被别的 owner 占有的 active 会话显式拒绝）。
func (s *PointerStore) Register(dataRoot, sessionID, workspaceID, ownerDotID string) (pointer.Pointer, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	workspaceID = strings.TrimSpace(workspaceID)
	ownerDotID = strings.TrimSpace(ownerDotID)
	if sessionID == "" || ownerDotID == "" {
		return pointer.Pointer{}, false, errors.New("store/dot: Register 需要 session_id 与 owner dot_id")
	}

	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	if existing, ok, err := s.findActiveLocked(dataRoot, sessionID); err != nil {
		return pointer.Pointer{}, false, err
	} else if ok {
		if existing.Owner == ownerDotID {
			return existing, false, nil
		}
		return pointer.Pointer{}, false, &pointer.JurisdictionError{
			Code:    pointer.RefusalNotInJurisdiction,
			Message: fmt.Sprintf("会话 %q 已由 dot %q 管辖（同一会话至多一条 active 指针）", sessionID, existing.Owner),
		}
	}

	now := time.Now().UTC()
	ptr := pointer.Pointer{
		ID:          pointer.NewPointerID(),
		SessionID:   sessionID,
		WorkspaceID: workspaceID,
		Owner:       ownerDotID,
		State:       pointer.PointerStateActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.appendAndSyncKVLocked(dataRoot, ptr); err != nil {
		return pointer.Pointer{}, false, err
	}
	return ptr, true, nil
}

// FindBySession 按 session_id 查找指针（优先返回 active；无 active 时返回最新一条
// end/orphan/session_gone 记录，使墓碑和已结束状态可观测）。
func (s *PointerStore) FindBySession(dataRoot, sessionID string) (pointer.Pointer, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return pointer.Pointer{}, false, nil
	}
	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()
	return s.findBySessionLocked(dataRoot, sessionID)
}

// ListForDot 返回 dotID 可见的全部指针（自己是 owner，或被分享在 grants 中）。
func (s *PointerStore) ListForDot(dataRoot, dotID string) ([]pointer.Pointer, error) {
	dotID = strings.TrimSpace(dotID)
	if dotID == "" {
		return nil, errors.New("store/dot: ListForDot 需要 dot_id")
	}
	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	all, err := s.loadAllLocked(dataRoot)
	if err != nil {
		return nil, err
	}
	out := make([]pointer.Pointer, 0)
	for _, ptr := range all {
		if ptr.Owner == dotID || len(ptr.Grants[dotID]) > 0 {
			out = append(out, ptr.Clone())
		}
	}
	sortPointers(out)
	return out, nil
}

// Share 把一条 active 指针分享给 guestDotID（只允许 continue / end；非 owner 或非法
// 权限直接拒绝）。
func (s *PointerStore) Share(dataRoot, callerDotID, sessionID, guestDotID string, ops []string) (pointer.Pointer, error) {
	guestDotID = strings.TrimSpace(guestDotID)
	if guestDotID == "" {
		return pointer.Pointer{}, errors.New("store/dot: Share 需要 guest_dot_id")
	}
	normalizedOps, err := pointer.NormalizeGrantOps(ops)
	if err != nil {
		return pointer.Pointer{}, err
	}

	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	ptr, ok, err := s.findBySessionLocked(dataRoot, sessionID)
	if err != nil {
		return pointer.Pointer{}, err
	}
	var ptrRef *pointer.Pointer
	if ok {
		ptrRef = &ptr
	}
	if err := pointer.AuthorizePointerOp(callerDotID, ptrRef, pointer.PointerOpShare); err != nil {
		return pointer.Pointer{}, err
	}
	if guestDotID == ptr.Owner {
		return pointer.Pointer{}, fmt.Errorf("store/dot: owner %q 无需分享给自己", ptr.Owner)
	}
	next := ptr.Clone()
	if next.Grants == nil {
		next.Grants = map[string][]string{}
	}
	next.Grants[guestDotID] = normalizedOps
	next.UpdatedAt = time.Now().UTC()
	if err := s.appendAndSyncKVLocked(dataRoot, next); err != nil {
		return pointer.Pointer{}, err
	}
	return next, nil
}

// Revoke 撤销 guestDotID 对会话的分享授权（仅 owner 可操作）。
func (s *PointerStore) Revoke(dataRoot, callerDotID, sessionID, guestDotID string) (pointer.Pointer, error) {
	guestDotID = strings.TrimSpace(guestDotID)
	if guestDotID == "" {
		return pointer.Pointer{}, errors.New("store/dot: Revoke 需要 guest_dot_id")
	}

	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	ptr, ok, err := s.findBySessionLocked(dataRoot, sessionID)
	if err != nil {
		return pointer.Pointer{}, err
	}
	var ptrRef *pointer.Pointer
	if ok {
		ptrRef = &ptr
	}
	if err := pointer.AuthorizePointerOp(callerDotID, ptrRef, pointer.PointerOpRevoke); err != nil {
		return pointer.Pointer{}, err
	}
	next := ptr.Clone()
	if next.Grants != nil {
		delete(next.Grants, guestDotID)
		if len(next.Grants) == 0 {
			next.Grants = nil
		}
	}
	next.UpdatedAt = time.Now().UTC()
	if err := s.appendAndSyncKVLocked(dataRoot, next); err != nil {
		return pointer.Pointer{}, err
	}
	return next, nil
}

// End 结束一条指针（owner 或被授 end 权的 guest 可调；end 后不可 continue；重复 end 幂等）。
func (s *PointerStore) End(dataRoot, callerDotID, sessionID string) (pointer.Pointer, error) {
	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	ptr, ok, err := s.findBySessionLocked(dataRoot, sessionID)
	if err != nil {
		return pointer.Pointer{}, err
	}
	var ptrRef *pointer.Pointer
	if ok {
		ptrRef = &ptr
	}
	if err := pointer.AuthorizePointerOp(callerDotID, ptrRef, pointer.PointerOpEnd); err != nil {
		return pointer.Pointer{}, err
	}
	if ptr.State == pointer.PointerStateEnd {
		return ptr, nil
	}
	next := ptr.Clone()
	next.State = pointer.PointerStateEnd
	next.UpdatedAt = time.Now().UTC()
	if err := s.appendAndSyncKVLocked(dataRoot, next); err != nil {
		return pointer.Pointer{}, err
	}
	return next, nil
}

// MarkSessionGone 在任务会话被删除时给对应指针打上 session_gone 墓碑（幂等）。
func (s *PointerStore) MarkSessionGone(dataRoot, sessionID string) (pointer.Pointer, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return pointer.Pointer{}, false, nil
	}
	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	ptr, ok, err := s.findBySessionLocked(dataRoot, sessionID)
	if err != nil || !ok {
		return pointer.Pointer{}, false, err
	}
	if ptr.State == pointer.PointerStateSessionGone {
		return ptr, false, nil
	}
	next := ptr.Clone()
	next.State = pointer.PointerStateSessionGone
	next.UpdatedAt = time.Now().UTC()
	if err := s.appendAndSyncKVLocked(dataRoot, next); err != nil {
		return pointer.Pointer{}, false, err
	}
	return next, true, nil
}

// OrphanByOwner 在 owner Dot 被删除时，把其名下 active 指针置为 orphan（只读）。
func (s *PointerStore) OrphanByOwner(dataRoot, ownerDotID string) (int, error) {
	ownerDotID = strings.TrimSpace(ownerDotID)
	if ownerDotID == "" {
		return 0, nil
	}
	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	folded, err := readOwnerFolded(dataRoot, ownerDotID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, ptr := range folded {
		if ptr.State != pointer.PointerStateActive {
			continue
		}
		next := ptr.Clone()
		next.State = pointer.PointerStateOrphan
		next.UpdatedAt = time.Now().UTC()
		if err := s.appendAndSyncKVLocked(dataRoot, next); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// RebuildOwnerKV 从 dots_pointer.jsonl fold 重建 dots_pointer_owner.json（崩溃恢复）。
func (s *PointerStore) RebuildOwnerKV(dataRoot, ownerDotID string) (PointerOwnerTable, error) {
	ownerDotID = strings.TrimSpace(ownerDotID)
	if ownerDotID == "" {
		return PointerOwnerTable{}, errors.New("store/dot: RebuildOwnerKV 需要 owner dot_id")
	}
	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	folded, err := readOwnerFolded(dataRoot, ownerDotID)
	if err != nil {
		return PointerOwnerTable{}, err
	}
	table := buildOwnerTable(folded)
	if err := writeOwnerTable(PointerOwnerPath(dataRoot, ownerDotID), table); err != nil {
		return PointerOwnerTable{}, err
	}
	return table, nil
}

// ReadOwnerKV 读取 dots_pointer_owner.json（用于测试与诊断；权威真相仍是 jsonl fold）。
func (s *PointerStore) ReadOwnerKV(dataRoot, ownerDotID string) (PointerOwnerTable, error) {
	mu := s.lock(dataRoot)
	mu.Lock()
	defer mu.Unlock()

	data, err := os.ReadFile(PointerOwnerPath(dataRoot, ownerDotID))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return PointerOwnerTable{SchemaVersion: PointerOwnerSchemaVersion, Pointers: map[string]PointerOwnerRecord{}}, nil
		}
		return PointerOwnerTable{}, err
	}
	var table PointerOwnerTable
	if err := json.Unmarshal(data, &table); err != nil {
		return PointerOwnerTable{}, fmt.Errorf("store/dot: parse %s: %w", PointerOwnerFile, err)
	}
	if table.Pointers == nil {
		table.Pointers = map[string]PointerOwnerRecord{}
	}
	return table, nil
}

func (s *PointerStore) appendAndSyncKVLocked(dataRoot string, ptr pointer.Pointer) error {
	norm, err := pointer.NormalizePointer(ptr)
	if err != nil {
		return err
	}
	ledgerPath := PointerLedgerPath(dataRoot, norm.Owner)
	if err := os.MkdirAll(filepath.Dir(ledgerPath), 0o700); err != nil {
		return fmt.Errorf("store/dot: create pointer dir: %w", err)
	}
	line, err := json.Marshal(norm)
	if err != nil {
		return fmt.Errorf("store/dot: encode pointer: %w", err)
	}
	file, err := os.OpenFile(ledgerPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("store/dot: open pointer ledger: %w", err)
	}
	if err := storeroot.TruncateCrashTail(file); err != nil {
		_ = file.Close()
		return fmt.Errorf("store/dot: truncate pointer tail: %w", err)
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		_ = file.Close()
		return fmt.Errorf("store/dot: seek pointer ledger: %w", err)
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		_ = file.Close()
		return fmt.Errorf("store/dot: append pointer ledger: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("store/dot: sync pointer ledger: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("store/dot: close pointer ledger: %w", err)
	}

	folded, err := readOwnerFolded(dataRoot, norm.Owner)
	if err != nil {
		return err
	}
	return writeOwnerTable(PointerOwnerPath(dataRoot, norm.Owner), buildOwnerTable(folded))
}

func (s *PointerStore) findActiveLocked(dataRoot, sessionID string) (pointer.Pointer, bool, error) {
	all, err := s.loadAllLocked(dataRoot)
	if err != nil {
		return pointer.Pointer{}, false, err
	}
	for _, ptr := range all {
		if ptr.SessionID == sessionID && ptr.State == pointer.PointerStateActive {
			return ptr.Clone(), true, nil
		}
	}
	return pointer.Pointer{}, false, nil
}

func (s *PointerStore) findBySessionLocked(dataRoot, sessionID string) (pointer.Pointer, bool, error) {
	all, err := s.loadAllLocked(dataRoot)
	if err != nil {
		return pointer.Pointer{}, false, err
	}
	var latest *pointer.Pointer
	for index := range all {
		ptr := all[index]
		if ptr.SessionID != sessionID {
			continue
		}
		if ptr.State == pointer.PointerStateActive {
			return ptr.Clone(), true, nil
		}
		if latest == nil || ptr.UpdatedAt.After(latest.UpdatedAt) {
			copied := ptr.Clone()
			latest = &copied
		}
	}
	if latest != nil {
		return *latest, true, nil
	}
	return pointer.Pointer{}, false, nil
}

func (s *PointerStore) loadAllLocked(dataRoot string) ([]pointer.Pointer, error) {
	dotsDir := filepath.Join(dataRoot, storeroot.DotsDirName)
	entries, err := os.ReadDir(dotsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []pointer.Pointer{}, nil
		}
		return nil, fmt.Errorf("store/dot: scan dots dir: %w", err)
	}
	all := make([]pointer.Pointer, 0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		folded, err := readOwnerFolded(dataRoot, entry.Name())
		if err != nil {
			return nil, err
		}
		for _, ptr := range folded {
			all = append(all, ptr)
		}
	}
	return all, nil
}

func readOwnerFolded(dataRoot, ownerDotID string) (map[string]pointer.Pointer, error) {
	path := PointerLedgerPath(dataRoot, ownerDotID)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]pointer.Pointer{}, nil
		}
		return nil, fmt.Errorf("store/dot: read %s: %w", path, err)
	}
	rows, err := decodePointerRows(path, data)
	if err != nil {
		return nil, err
	}
	return pointer.FoldPointers(rows)
}
