// Package layout owns the session storage mechanism shared by store domains:
// physical paths, guide creation, module-head envelopes, checksums, and
// per-session module lock identity.
package layout

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

const (
	LayoutVersion                  = 1
	SchemaVersion                  = 1
	defaultHeadCacheCapacity       = 256
	defaultSessionDirCacheCapacity = 1024
	// headCacheRacyWindow mirrors Git's racy-clean guard: a head file whose
	// mtime is within the OS filesystem timestamp tick window is never served
	// from cache so an external same-size overwrite within the same tick is
	// always observed immediately.
	headCacheRacyWindow = 20 * time.Millisecond
)

var (
	sessionDirCacheMu    sync.RWMutex
	sessionDirCache      = make(map[string]struct{}, 64)
	sessionDirCacheOrder = make([]string, 0, 64)
)

// Scope is the physical project/session partition key.
type Scope struct {
	ProjectID  string
	SessionID  string
	Subsession bool
	Ephemeral  bool
}

// ModuleID identifies one independently published metadata head.
type ModuleID string

// ModuleSessionTopology 是上级会话的下属会话表 head 的模块身份
// （metadata/session_topology.json：一行一条指针，外加一份里程碑清单）。
// 定义在布局机制包，根 store 的扫描读法与 store/sessiontopology 共用同一事实源，
// 根 store 不必反向 import 领域包。
const ModuleSessionTopology ModuleID = "session_topology"

// Guide is the stable session layout routing envelope.
type Guide struct {
	LayoutVersion int       `json:"layout_version"`
	SchemaVersion int       `json:"schema_version"`
	SessionID     string    `json:"session_id"`
	Subsession    bool      `json:"subsession,omitempty"`
	Ephemeral     bool      `json:"ephemeral,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	// Parents 是溯源：我的上级会话（可多个；顶层会话没有这一键）。由下级进程
	// 首次启动时写入，本包只搬运不判定（docs/arch/session-lineage.md）。
	Parents []string `json:"parents,omitempty"`
	// Launch 是启动信息：hub 按档案拉起本会话所需的读数。可选块，旧档案没有。
	Launch *dto.SessionLaunch `json:"launch,omitempty"`
}

// Head is the stable metadata/<module>.json envelope.
type Head struct {
	SchemaVersion int             `json:"schema_version"`
	SessionID     string          `json:"session_id"`
	ModuleID      ModuleID        `json:"module_id"`
	CommitID      string          `json:"commit_id,omitempty"`
	Checksum      string          `json:"checksum"`
	UpdatedAt     time.Time       `json:"updated_at"`
	Payload       json.RawMessage `json:"payload"`
}

type headCacheKey struct {
	projectID string
	sessionID string
	module    ModuleID
}

type headCacheEntry struct {
	path        string
	size        int64
	modTimeNano int64
	head        Head
	// selfWrite marks entries populated write-through by this Layout's own
	// Publish call so immediate same-process reads skip the racy-window miss
	// while still validating size+mtime via os.Stat for external mutations.
	selfWrite bool
}

// Layout is the composition-root-owned mechanism instance.
type Layout struct {
	root string

	mu          sync.Mutex
	moduleLocks map[string]map[ModuleID]*sync.Mutex
	guideLocks  map[string]*sync.Mutex

	headCacheMu sync.RWMutex
	headCache   map[headCacheKey]headCacheEntry
	headOrder   []headCacheKey
}

// New constructs a layout rooted at the session JSON data root.
func New(root string) *Layout {
	return &Layout{
		root:        filepath.Clean(root),
		moduleLocks: make(map[string]map[ModuleID]*sync.Mutex),
		guideLocks:  make(map[string]*sync.Mutex),
		headCache:   make(map[headCacheKey]headCacheEntry, 32),
		headOrder:   make([]headCacheKey, 0, 32),
	}
}

// SessionRoot returns project-<hash>/session-<hash> beneath the data root.
//
// The single directory seam: reserved ProjectIDs map out of the hashed layout —
// `chat:<session_id>` (v30 M1) maps to `<dataRoot>/chat_sessions/<id>`（聊天会话
// 唯一事实源）；`dot:<dot_id>` maps to `<dataRoot>/dots/<dot_id>/dots_message`
// （v29 兼容只读：迁移后冻结，新写入走 chat:）。Everything else uses the hashed
// project dir. All metadata / message / compaction / big_tool_result paths derive
// from this, so a chat conversation reuses the same session engine.
func (l *Layout) SessionRoot(scope Scope) string {
	if chatSessionID, ok := storeroot.ParseChatSessionProject(scope.ProjectID); ok {
		return storeroot.ChatSessionRoot(l.root, chatSessionID)
	}
	if dotID, ok := storeroot.ParseDotConversationProject(scope.ProjectID); ok {
		return storeroot.DotMessageRoot(l.root, dotID)
	}
	return filepath.Join(l.root, "project-"+storeroot.Hash(scope.ProjectID), "session-"+storeroot.Hash(scope.SessionID))
}

// MetadataDir returns the session metadata directory.
func (l *Layout) MetadataDir(scope Scope) string {
	return filepath.Join(l.SessionRoot(scope), "metadata")
}

// ModulePath returns metadata/<module>.json.
func (l *Layout) ModulePath(scope Scope, module ModuleID) string {
	return ModulePathAt(l.SessionRoot(scope), module)
}

// ModulePathAt 返回显式会话根下的 metadata/<module>.json（路径公式的唯一实现：
// 启动扫描没有 Scope 的 project 哈希，只能按已枚举出的会话根寻址）。
func ModulePathAt(sessionRoot string, module ModuleID) string {
	return filepath.Join(sessionRoot, "metadata", string(module)+".json")
}

// GuidePath returns metadata/guide.json.
func (l *Layout) GuidePath(scope Scope) string {
	return filepath.Join(l.MetadataDir(scope), "guide.json")
}

// IsSessionDir reports whether a directory contains the JSON v8 guide.
// Positive hits are cached in a bounded process-local cache to avoid repeated
// Windows NTFS os.Stat calls on hot session directories; negative results are
// never cached so newly created sessions are observed immediately. Callers that
// delete a session directory must call InvalidateSessionDir.
func IsSessionDir(sessionRoot string) bool {
	cleaned := filepath.Clean(sessionRoot)
	sessionDirCacheMu.RLock()
	_, cached := sessionDirCache[cleaned]
	sessionDirCacheMu.RUnlock()
	if cached {
		return true
	}
	if _, err := os.Stat(filepath.Join(cleaned, "metadata", "guide.json")); err != nil {
		return false
	}
	rememberSessionDir(cleaned)
	return true
}

// InvalidateSessionDir evicts sessionRoot from the positive IsSessionDir cache.
func InvalidateSessionDir(sessionRoot string) {
	cleaned := filepath.Clean(sessionRoot)
	sessionDirCacheMu.Lock()
	delete(sessionDirCache, cleaned)
	sessionDirCacheMu.Unlock()
}

func rememberSessionDir(cleaned string) {
	sessionDirCacheMu.Lock()
	defer sessionDirCacheMu.Unlock()
	if _, exists := sessionDirCache[cleaned]; exists {
		return
	}
	if len(sessionDirCache) >= defaultSessionDirCacheCapacity {
		for len(sessionDirCacheOrder) > 0 {
			evict := sessionDirCacheOrder[0]
			sessionDirCacheOrder[0] = ""
			sessionDirCacheOrder = sessionDirCacheOrder[1:]
			if _, ok := sessionDirCache[evict]; ok {
				delete(sessionDirCache, evict)
				break
			}
		}
	}
	sessionDirCache[cleaned] = struct{}{}
	sessionDirCacheOrder = append(sessionDirCacheOrder, cleaned)
}

// Lock returns one stable mutex for a session/module pair. Distinct module IDs
// never alias.
func (l *Layout) Lock(scope Scope, module ModuleID) *sync.Mutex {
	if module == "" {
		panic("store layout: empty module ID")
	}
	session := l.SessionRoot(scope)
	l.mu.Lock()
	defer l.mu.Unlock()
	locks := l.moduleLocks[session]
	if locks == nil {
		locks = make(map[ModuleID]*sync.Mutex)
		l.moduleLocks[session] = locks
	}
	lock := locks[module]
	if lock == nil {
		lock = &sync.Mutex{}
		locks[module] = lock
	}
	return lock
}

func (l *Layout) guideLock(scope Scope) *sync.Mutex {
	session := l.SessionRoot(scope)
	l.mu.Lock()
	defer l.mu.Unlock()
	lock := l.guideLocks[session]
	if lock == nil {
		lock = &sync.Mutex{}
		l.guideLocks[session] = lock
	}
	return lock
}

// EnsureGuide idempotently creates or reads the session guide.
func (l *Layout) EnsureGuide(scope Scope) (Guide, error) {
	return l.UpdateGuide(scope, nil)
}

// UpdateGuide reads or creates the guide under the guide lock, lets apply mutate
// the copy it read, and atomically republishes it only when the scope promoted a
// flag or apply reports a change. apply == nil behaves exactly like EnsureGuide.
// An apply error aborts without writing.
//
// This is the single write seam for the optional guide blocks (parents, launch).
func (l *Layout) UpdateGuide(scope Scope, apply func(*Guide) (bool, error)) (Guide, error) {
	lock := l.guideLock(scope)
	lock.Lock()
	defer lock.Unlock()
	path := l.GuidePath(scope)
	if data, err := os.ReadFile(path); err == nil {
		var guide Guide
		if json.Unmarshal(data, &guide) == nil && guide.SessionID == scope.SessionID {
			changed := false
			if (scope.Subsession && !guide.Subsession) || (scope.Ephemeral && !guide.Ephemeral) {
				if scope.Subsession {
					guide.Subsession = true
				}
				if scope.Ephemeral {
					guide.Ephemeral = true
				}
				changed = true
			}
			if apply != nil {
				applied, aErr := apply(&guide)
				if aErr != nil {
					return Guide{}, aErr
				}
				changed = changed || applied
			}
			if changed {
				guide.UpdatedAt = time.Now().UTC()
				if updated, mErr := json.MarshalIndent(guide, "", "  "); mErr == nil {
					if wErr := storeroot.WriteAtomic(path, updated, 0o600); wErr != nil {
						return Guide{}, wErr
					}
				}
			}
			rememberSessionDir(filepath.Clean(l.SessionRoot(scope)))
			return guide, nil
		}
	}
	if err := os.MkdirAll(l.MetadataDir(scope), 0o700); err != nil {
		return Guide{}, err
	}
	now := time.Now().UTC()
	guide := Guide{
		LayoutVersion: LayoutVersion,
		SchemaVersion: SchemaVersion,
		SessionID:     scope.SessionID,
		Subsession:    scope.Subsession,
		Ephemeral:     scope.Ephemeral,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if apply != nil {
		if _, aErr := apply(&guide); aErr != nil {
			return Guide{}, aErr
		}
	}
	data, err := json.MarshalIndent(guide, "", "  ")
	if err != nil {
		return Guide{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Guide{}, err
	}
	if err := storeroot.WriteAtomic(path, data, 0o600); err != nil {
		return Guide{}, err
	}
	rememberSessionDir(filepath.Clean(l.SessionRoot(scope)))
	return guide, nil
}

// Checksum returns the checksum of the envelope excluding its checksum field.
func Checksum(head Head) (string, error) {
	copy := head
	copy.Checksum = ""
	data, err := json.Marshal(copy)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// PayloadCommitID derives a deterministic commit id from a module head payload.
// Storage never invents random ids or reuses constants (S17/D13).
func PayloadCommitID(module ModuleID, payload any) string {
	raw, _ := json.Marshal(payload)
	return "head-" + string(module) + "-" + storeroot.Hash(string(raw))
}

// Commit is the whole-replacement write of one module head: ensure the guide,
// derive the commit id when the caller has none, then publish under the
// session/module lock. Domain stores own their payload; layout owns the order.
func (l *Layout) Commit(scope Scope, module ModuleID, commitID string, payload any, updatedAt time.Time) error {
	if _, err := l.EnsureGuide(scope); err != nil {
		return err
	}
	if commitID == "" {
		commitID = PayloadCommitID(module, payload)
	}
	lock := l.Lock(scope, module)
	lock.Lock()
	defer lock.Unlock()
	_, err := l.Publish(scope, module, commitID, payload, updatedAt)
	return err
}

// Publish atomically writes a module head and write-through populates the
// per-Layout head cache so immediate same-process reads avoid double-stat and
// full re-read/re-hash misses while external mutations remain stat-detected.
func (l *Layout) Publish(scope Scope, module ModuleID, commitID string, payload any, updatedAt time.Time) (string, error) {
	path := l.ModulePath(scope, module)
	commitID, data, err := publishHeadAt(path, scope.SessionID, module, commitID, payload, updatedAt)
	if err != nil {
		l.invalidateHeadCache(scope, module)
		return "", err
	}
	var cachedHead Head
	if info, statErr := os.Stat(path); statErr == nil && json.Unmarshal(data, &cachedHead) == nil {
		l.storeHeadCache(headCacheKey{
			projectID: scope.ProjectID,
			sessionID: scope.SessionID,
			module:    module,
		}, headCacheEntry{
			path:        path,
			size:        info.Size(),
			modTimeNano: info.ModTime().UnixNano(),
			head:        cachedHead,
			selfWrite:   true,
		})
	} else {
		l.invalidateHeadCache(scope, module)
	}
	return commitID, nil
}

// PublishAt 在**显式会话根**下原子发布模块 head。启动扫描按目录枚举会话，
// 手里没有 project_id（哈希不可逆），只能按会话根寻址；写入格式与 Publish
// 共用 publishHeadAt（信封/校验和/原子替换只有一份实现）。
func (l *Layout) PublishAt(sessionRoot, sessionID string, module ModuleID, commitID string, payload any, updatedAt time.Time) (string, error) {
	path := ModulePathAt(sessionRoot, module)
	defer l.invalidateHeadCacheByPath(path)
	commitID, _, err := publishHeadAt(path, sessionID, module, commitID, payload, updatedAt)
	return commitID, err
}

// publishHeadAt 是模块 head 发布的唯一实现。
func publishHeadAt(path, sessionID string, module ModuleID, commitID string, payload any, updatedAt time.Time) (string, []byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", nil, fmt.Errorf("session storage: encode %s head payload: %w", module, err)
	}
	head := Head{
		SchemaVersion: SchemaVersion,
		SessionID:     sessionID,
		ModuleID:      module,
		CommitID:      commitID,
		UpdatedAt:     updatedAt,
		Payload:       raw,
	}
	checksum, err := Checksum(head)
	if err != nil {
		return "", nil, err
	}
	head.Checksum = checksum
	data, err := json.MarshalIndent(head, "", "  ")
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", nil, err
	}
	if err := storeroot.WriteAtomic(path, data, 0o600); err != nil {
		return "", nil, fmt.Errorf("session storage: publish %s head: %w", module, err)
	}
	return commitID, data, nil
}

func (l *Layout) invalidateHeadCache(scope Scope, module ModuleID) {
	key := headCacheKey{
		projectID: scope.ProjectID,
		sessionID: scope.SessionID,
		module:    module,
	}
	l.headCacheMu.Lock()
	if _, exists := l.headCache[key]; exists {
		delete(l.headCache, key)
	}
	l.headCacheMu.Unlock()
}

func (l *Layout) invalidateHeadCacheByPath(path string) {
	cleaned := filepath.Clean(path)
	l.headCacheMu.Lock()
	for key, entry := range l.headCache {
		if filepath.Clean(entry.path) == cleaned {
			delete(l.headCache, key)
		}
	}
	l.headCacheMu.Unlock()
}

func (l *Layout) storeHeadCache(key headCacheKey, entry headCacheEntry) {
	l.headCacheMu.Lock()
	defer l.headCacheMu.Unlock()
	if _, exists := l.headCache[key]; exists {
		l.headCache[key] = entry
		return
	}
	if len(l.headCache) >= defaultHeadCacheCapacity {
		for len(l.headOrder) > 0 {
			evict := l.headOrder[0]
			l.headOrder[0] = headCacheKey{}
			l.headOrder = l.headOrder[1:]
			if _, ok := l.headCache[evict]; ok {
				delete(l.headCache, evict)
				break
			}
		}
	}
	l.headCache[key] = entry
	l.headOrder = append(l.headOrder, key)
}

// ReadHead reads and validates one module head.
//
// When the file has not changed on disk (verified via os.Stat size + mtime
// outside the OS timestamp racy window), the validated head is returned from
// the bounded per-Layout cache without re-reading or re-hashing the file.
// Any external modification, size/mtime change, or deletion is observed on the
// very next call.
func (l *Layout) ReadHead(scope Scope, module ModuleID) (Head, error) {
	key := headCacheKey{
		projectID: scope.ProjectID,
		sessionID: scope.SessionID,
		module:    module,
	}
	l.headCacheMu.RLock()
	cached, ok := l.headCache[key]
	l.headCacheMu.RUnlock()
	var before os.FileInfo
	var path string
	if ok {
		info, err := os.Stat(cached.path)
		if err != nil {
			l.invalidateHeadCache(scope, module)
			if IsNotExist(err) {
				InvalidateSessionDir(l.SessionRoot(scope))
			}
			return Head{}, err
		}
		if info.Size() == cached.size &&
			info.ModTime().UnixNano() == cached.modTimeNano &&
			(cached.selfWrite || time.Since(info.ModTime()) >= headCacheRacyWindow) {
			return cached.head, nil
		}
		path = cached.path
		before = info
	} else {
		path = l.ModulePath(scope, module)
		var statErr error
		before, statErr = os.Stat(path)
		if statErr != nil {
			return Head{}, statErr
		}
	}
	head, err := readHeadFile(path, scope.SessionID, module)
	if err != nil {
		return Head{}, err
	}
	if after, afterErr := os.Stat(path); afterErr == nil &&
		after.Size() == before.Size() &&
		after.ModTime().UnixNano() == before.ModTime().UnixNano() &&
		time.Since(after.ModTime()) >= headCacheRacyWindow {
		l.storeHeadCache(key, headCacheEntry{
			path:        path,
			size:        after.Size(),
			modTimeNano: after.ModTime().UnixNano(),
			head:        head,
		})
	}
	return head, nil
}

// ReadHeadAt 按**显式会话根**读取并校验模块 head（启动扫描用；不参与 scope
// 缓存）。校验口径与 ReadHead 共用 validateHead，只有"期望 session_id"的来源
// 不同：扫描手里只有信封自己的 session_id（但必须非空）。
func (l *Layout) ReadHeadAt(sessionRoot string, module ModuleID) (Head, error) {
	return ReadHeadAt(sessionRoot, module)
}

// ReadHeadAt is the package-level form of (*Layout).ReadHeadAt for callers that
// hold no Layout (the startup scanner). A missing file reports os.ErrNotExist.
func ReadHeadAt(sessionRoot string, module ModuleID) (Head, error) {
	path := ModulePathAt(sessionRoot, module)
	data, err := storeroot.ReadSharedFile(path)
	if err != nil {
		return Head{}, err
	}
	var head Head
	if err := json.Unmarshal(data, &head); err != nil {
		return Head{}, fmt.Errorf("session storage: decode %s head %q: %w", module, path, err)
	}
	if head.SessionID == "" {
		return Head{}, fmt.Errorf("session storage: %s head %q has empty session_id", module, path)
	}
	return validateHead(head, path, head.SessionID, module)
}

// readHeadFile 是模块 head 读取/校验的唯一实现（信封字段 + checksum）。
func readHeadFile(path, sessionID string, module ModuleID) (Head, error) {
	data, err := storeroot.ReadSharedFile(path)
	if err != nil {
		return Head{}, err
	}
	var head Head
	if err := json.Unmarshal(data, &head); err != nil {
		return Head{}, fmt.Errorf("session storage: decode %s head %q: %w", module, path, err)
	}
	return validateHead(head, path, sessionID, module)
}

// validateHead 校验信封身份与校验和。
func validateHead(head Head, path, sessionID string, module ModuleID) (Head, error) {
	if head.SchemaVersion != SchemaVersion {
		return Head{}, fmt.Errorf("session storage: %s head schema=%d want %d", module, head.SchemaVersion, SchemaVersion)
	}
	if head.SessionID != sessionID {
		return Head{}, fmt.Errorf("session storage: %s head session %q != %q", module, head.SessionID, sessionID)
	}
	if head.ModuleID != module {
		return Head{}, fmt.Errorf("session storage: head module %q != want %q", head.ModuleID, module)
	}
	want, err := Checksum(head)
	if err != nil {
		return Head{}, err
	}
	if head.Checksum != "" && want != head.Checksum {
		return Head{}, fmt.Errorf("session storage: %s head checksum mismatch", module)
	}
	return head, nil
}

// ReadLenientHead reads only enough of the envelope to recover repair metadata.
func (l *Layout) ReadLenientHead(scope Scope, module ModuleID) (Head, bool) {
	data, err := storeroot.ReadSharedFile(l.ModulePath(scope, module))
	if err != nil {
		return Head{}, false
	}
	var head Head
	if json.Unmarshal(data, &head) != nil {
		return Head{}, false
	}
	if head.ModuleID != module || head.SessionID != scope.SessionID {
		return Head{}, false
	}
	return head, true
}

// ReadWithHeal performs the bounded invalid-head recovery sequence:
// raw read -> beforeRetry -> retry -> optional lock -> domain repair -> read.
// repair owns payload-specific rebuild semantics; layout owns only the order.
func (l *Layout) ReadWithHeal(
	scope Scope,
	module ModuleID,
	lockHeld bool,
	lock func() *sync.Mutex,
	beforeRetry func(),
	repair func(error) error,
) (Head, error) {
	head, err := l.ReadHead(scope, module)
	if err == nil || IsNotExist(err) {
		return head, err
	}
	l.invalidateHeadCache(scope, module)
	if beforeRetry != nil {
		beforeRetry()
	}
	head, retryErr := l.ReadHead(scope, module)
	if retryErr == nil || IsNotExist(retryErr) {
		return head, retryErr
	}
	if lockHeld {
		if repair != nil && repair(err) == nil {
			return l.ReadHead(scope, module)
		}
		return Head{}, err
	}
	moduleLock := lock()
	if !moduleLock.TryLock() {
		head, finalErr := l.ReadHead(scope, module)
		if finalErr == nil || IsNotExist(finalErr) {
			return head, finalErr
		}
		return Head{}, err
	}
	defer moduleLock.Unlock()
	if head, retryErr = l.ReadHead(scope, module); retryErr == nil || IsNotExist(retryErr) {
		return head, retryErr
	}
	if repair != nil && repair(err) == nil {
		return l.ReadHead(scope, module)
	}
	return Head{}, err
}

// IsNotExist reports the shared missing-state classification.
func IsNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}

// ReadGuideAt reads and decodes the guide beneath an explicit session root. It is
// the single guide decoder: the startup scan (which only knows directory paths)
// and the provenance read both come through here. A missing file is os.ErrNotExist.
func ReadGuideAt(sessionRoot string) (Guide, error) {
	data, err := storeroot.ReadSharedFile(filepath.Join(sessionRoot, "metadata", "guide.json"))
	if err != nil {
		return Guide{}, err
	}
	var guide Guide
	if err := json.Unmarshal(data, &guide); err != nil {
		return Guide{}, err
	}
	return guide, nil
}

// ReadGuide reads the guide of a scoped session (ReadGuideAt by Scope).
func (l *Layout) ReadGuide(scope Scope) (Guide, error) {
	return ReadGuideAt(l.SessionRoot(scope))
}
