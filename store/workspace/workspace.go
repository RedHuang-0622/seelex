// Package workspace manages project workspace directories, git remotes,
// and session-to-workspace associations.
package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/internal/winhide"
	"github.com/RedHuang-0622/seelex/store/internal/filelock"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// Info holds a workspace definition.
type Info struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	RootPath  string    `json:"root_path"`
	GitRemote string    `json:"git_remote,omitempty"` // e.g. https://github.com/user/repo
	CreatedAt time.Time `json:"created_at"`
	// Git 是项目级 git 远端访问配置（**非秘密**部分：账号名/访问方式）。
	Git *GitAccess `json:"git,omitempty"`
}

// SessionBinding ties a session to at most one workspace.
type SessionBinding struct {
	SessionID   string `json:"session_id"`
	WorkspaceID string `json:"workspace_id,omitempty"`
}

// ErrNotFound is returned when a workspace or binding is not found.
var ErrNotFound = errors.New("workspace: not found")

// repoSnapshot is the on-disk representation of the workspace repository.
type repoSnapshot struct {
	Workspaces map[string]Info   `json:"workspaces"`
	Bindings   map[string]string `json:"bindings"`
}

// Repo manages workspace CRUD and session bindings.
// When savePath is non-empty, every mutation auto-persists to disk.
type Repo struct {
	mu         sync.RWMutex
	workspaces map[string]Info
	bindings   map[string]string // sessionID → workspaceID
	savePath   string            // path to workspace_index.json (empty = no persistence)
	// secrets 是口令密文库（与索引同目录、独立文件、独立锁）。nil = 不持久化。
	secrets *secretStore
}

// NewRepo creates an empty workspace repository without persistence.
func NewRepo() *Repo {
	return &Repo{
		workspaces: make(map[string]Info),
		bindings:   make(map[string]string),
		// 无持久化模式：密文库只存在内存里（测试/临时宿主用），不落盘。
		secrets: newSecretStore(""),
	}
}

// NewRepoWithStore creates a workspace repository that persists to the given
// directory as workspace_index.json. Returns an error if the file exists but
// cannot be read.
func NewRepoWithStore(storePath string) (*Repo, error) {
	r := &Repo{
		workspaces: make(map[string]Info),
		bindings:   make(map[string]string),
		savePath:   filepath.Join(storePath, "workspace_index.json"),
	}
	r.secrets = newSecretStore(r.savePath)
	if err := r.Load(); err != nil && !errors.Is(err, ErrNotFound) && !os.IsNotExist(err) {
		return nil, fmt.Errorf("workspace: load index: %w", err)
	}
	return r, nil
}

// Save writes the current workspaces and bindings to workspace_index.json.
func (r *Repo) Save() error {
	if r.savePath == "" {
		return nil
	}
	r.mu.RLock()
	snap := repoSnapshot{
		Workspaces: make(map[string]Info, len(r.workspaces)),
		Bindings:   make(map[string]string, len(r.bindings)),
	}
	for k, v := range r.workspaces {
		snap.Workspaces[k] = v
	}
	for k, v := range r.bindings {
		snap.Bindings[k] = v
	}
	r.mu.RUnlock()

	if err := os.MkdirAll(filepath.Dir(r.savePath), 0755); err != nil {
		return fmt.Errorf("workspace: create data dir: %w", err)
	}
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("workspace: marshal index: %w", err)
	}
	if err := writeFileAtomic(r.savePath, b, 0644); err != nil {
		return fmt.Errorf("workspace: write index atomically: %w", err)
	}
	return nil
}

// Load reads workspace_index.json and populates the repo.
// Returns ErrNotFound if the file does not exist.
func (r *Repo) Load() error {
	if r.savePath == "" {
		return nil
	}
	data, err := os.ReadFile(r.savePath)
	if err != nil {
		if os.IsNotExist(err) {
			return err // caller checks os.IsNotExist
		}
		return fmt.Errorf("workspace: read index: %w", err)
	}
	var snap repoSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("workspace: unmarshal index: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if snap.Workspaces != nil {
		r.workspaces = snap.Workspaces
	} else {
		r.workspaces = make(map[string]Info)
	}
	if snap.Bindings != nil {
		r.bindings = snap.Bindings
	} else {
		r.bindings = make(map[string]string)
	}
	return nil
}

// Refresh reloads the on-disk index for read-only consumers. Sessiond
// processes share one workspace_index.json; a binding written by another
// sessiond is not visible through this process's cached maps until refreshed.
// Reads that project session→workspace membership must call this before using
// List/AllBindings.
func (r *Repo) Refresh() error {
	if r == nil || r.savePath == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reloadLocked()
}

// withMutationLocked serializes workspace-index read-modify-write transactions
// across every sessiond process sharing this data root. The process mutex keeps
// callers in this process apart; the byte-range file lock covers other hosts.
//
// 等锁不再无限期：跨进程锁的等待上限是 filelock.DefaultAcquireBudget（2s），
// 拿不到返回 filelock.ErrBusy（"忙，可重试"）。持锁者的写盘/git 卡住时，
// 调用方如实失败而不是把 sessiond 收件循环一起挂死。
func (r *Repo) withMutationLocked(fn func() error) error {
	return r.withMutationLockedContext(context.Background(), fn)
}

// withMutationLockedContext 是 withMutationLocked 的可取消版本。
//
// ctx 的截止时间与 DefaultAcquireBudget 取较早者；现有 CRUD 入口没有 ctx
// （签名属 contract/ports，本轮不改写语义），因此它们走 background + 缺省预算。
// 新增调用方应优先用本方法传自己的 ctx。
func (r *Repo) withMutationLockedContext(ctx context.Context, fn func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.savePath == "" {
		return fn()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	lockCtx, cancel := context.WithTimeout(ctx, filelock.DefaultAcquireBudget)
	defer cancel()
	return filelock.WithPathContext(lockCtx, r.savePath+".lock", func() error {
		if err := r.reloadLocked(); err != nil {
			return err
		}
		return fn()
	})
}

// reloadLocked refreshes this process's stale copy while holding both the
// process mutex and the cross-process index lock.
func (r *Repo) reloadLocked() error {
	data, err := os.ReadFile(r.savePath)
	if err != nil {
		if os.IsNotExist(err) {
			r.workspaces = make(map[string]Info)
			r.bindings = make(map[string]string)
			return nil
		}
		return fmt.Errorf("workspace: read index: %w", err)
	}
	var snap repoSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("workspace: unmarshal index: %w", err)
	}
	if snap.Workspaces == nil {
		snap.Workspaces = make(map[string]Info)
	}
	if snap.Bindings == nil {
		snap.Bindings = make(map[string]string)
	}
	r.workspaces = snap.Workspaces
	r.bindings = snap.Bindings
	return nil
}

// ── Workspace CRUD ──────────────────────────────────────────

func (r *Repo) Create(name, rootPath, gitRemote string) (Info, error) {
	name = strings.TrimSpace(name)
	rootPath = strings.TrimSpace(rootPath)
	if name == "" {
		return Info{}, fmt.Errorf("workspace name is required")
	}
	absPath, err := filepath.Abs(rootPath)
	if err != nil {
		return Info{}, fmt.Errorf("resolve workspace path: %w", err)
	}
	if info, statErr := os.Stat(absPath); statErr != nil || !info.IsDir() {
		return Info{}, fmt.Errorf("workspace path is not a directory: %s", absPath)
	}

	var created Info
	err = r.withMutationLocked(func() error {
		// deduplicate by path
		for _, w := range r.workspaces {
			if w.RootPath == absPath {
				created = w
				return nil
			}
		}

		id := fmt.Sprintf("ws-%d", time.Now().UnixNano())
		for {
			if _, exists := r.workspaces[id]; !exists {
				break
			}
			id += "-1"
		}
		w := Info{
			ID:        id,
			Name:      name,
			RootPath:  absPath,
			GitRemote: strings.TrimSpace(gitRemote),
			CreatedAt: time.Now(),
		}
		r.workspaces[id] = w

		if err := r.saveLocked(); err != nil {
			delete(r.workspaces, id)
			return err
		}
		created = w
		return nil
	})
	return created, err
}

func (r *Repo) Get(id string) (Info, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	w, ok := r.workspaces[id]
	if !ok {
		return Info{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return w, nil
}

func (r *Repo) List() []Info {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]Info, 0, len(r.workspaces))
	for _, w := range r.workspaces {
		result = append(result, w)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CreatedAt.Before(result[j].CreatedAt) })
	return result
}

func (r *Repo) Delete(id string) error {
	err := r.withMutationLocked(func() error {
		if _, ok := r.workspaces[id]; !ok {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		workspace := r.workspaces[id]
		removedBindings := make(map[string]string)
		delete(r.workspaces, id)
		// remove all bindings to this workspace
		for sid, wid := range r.bindings {
			if wid == id {
				removedBindings[sid] = wid
				delete(r.bindings, sid)
			}
		}
		if err := r.saveLocked(); err != nil {
			r.workspaces[id] = workspace
			for sid, wid := range removedBindings {
				r.bindings[sid] = wid
			}
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	// 项目没了，它的口令密文也不该留在盘上：否则重建同名项目会继承旧口令。
	// 失败不让删除失败（索引已经删了，孤儿密文只是垃圾，不是安全事件）。
	if r.secrets != nil {
		_ = r.secrets.dropAll(id)
	}
	return nil
}

func (r *Repo) UpdateGitRemote(id, remote string) error {
	return r.withMutationLocked(func() error {
		w, ok := r.workspaces[id]
		if !ok {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		previousRemote := w.GitRemote
		w.GitRemote = strings.TrimSpace(remote)
		r.workspaces[id] = w
		if err := r.saveLocked(); err != nil {
			w.GitRemote = previousRemote
			r.workspaces[id] = w
			return err
		}
		return nil
	})
}

// ── Session bindings ────────────────────────────────────────

func (r *Repo) BindSession(sessionID, workspaceID string) error {
	return r.withMutationLocked(func() error {
		if workspaceID == "" {
			delete(r.bindings, sessionID)
		} else {
			r.bindings[sessionID] = workspaceID
		}
		return r.saveLocked()
	})
}

func (r *Repo) UnbindSession(sessionID string) error {
	return r.withMutationLocked(func() error {
		delete(r.bindings, sessionID)
		return r.saveLocked()
	})
}

func (r *Repo) SessionWorkspace(sessionID string) (Info, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	wid, ok := r.bindings[sessionID]
	if !ok {
		return Info{}, false
	}
	if w, ok := r.workspaces[wid]; ok {
		return w, true
	}
	return r.virtualReservedWorkspaceLocked(wid)
}

// virtualReservedWorkspaceLocked 为绑定到保留项目键的会话合成虚拟工作区：
// `dot:<dot_id>`（Dot 对话）与 `chat:<session_id>`（v30 M1 聊天会话）都不属于
// 任何真实项目。虚拟工作区不进 workspaces 表、不进 List、不可 Get；ID 即保留
// 项目键，工作目录分别是 `dots/<id>/workdir` 与 `chat_sessions/<id>/workdir`。
// 无持久化（savePath 空）时不合成。
func (r *Repo) virtualReservedWorkspaceLocked(wid string) (Info, bool) {
	if dotID, ok := storeroot.ParseDotConversationProject(wid); ok && r.savePath != "" {
		return Info{ID: wid, Name: dotID, RootPath: storeroot.DotWorkdir(filepath.Dir(r.savePath), dotID)}, true
	}
	if chatID, ok := storeroot.ParseChatSessionProject(wid); ok && r.savePath != "" {
		return Info{ID: wid, Name: chatID, RootPath: storeroot.ChatSessionWorkdir(filepath.Dir(r.savePath), chatID)}, true
	}
	return Info{}, false
}

// AllBindings returns all session→workspace bindings.
func (r *Repo) AllBindings() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]string, len(r.bindings))
	for sid, wid := range r.bindings {
		out[sid] = wid
	}
	return out
}

func (r *Repo) WorkspaceSessions(workspaceID string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var sessions []string
	for sid, wid := range r.bindings {
		if wid == workspaceID {
			sessions = append(sessions, sid)
		}
	}
	sort.Strings(sessions)
	return sessions
}

// saveLocked persists the repo without acquiring the lock (caller holds mu).
func (r *Repo) saveLocked() error {
	if r.savePath == "" {
		return nil
	}
	snap := repoSnapshot{
		Workspaces: make(map[string]Info, len(r.workspaces)),
		Bindings:   make(map[string]string, len(r.bindings)),
	}
	for k, v := range r.workspaces {
		snap.Workspaces[k] = v
	}
	for k, v := range r.bindings {
		snap.Bindings[k] = v
	}

	if err := os.MkdirAll(filepath.Dir(r.savePath), 0755); err != nil {
		return fmt.Errorf("workspace: create data dir: %w", err)
	}
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("workspace: marshal index: %w", err)
	}
	if err := writeFileAtomic(r.savePath, b, 0644); err != nil {
		return fmt.Errorf("workspace: write index atomically: %w", err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(directory, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)

	if err := temporary.Chmod(mode); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}

// ── helpers ─────────────────────────────────────────────────

// DetectGitRemote 在给定目录中检测 git remote origin 地址。
// 如果目录不是 git 仓库或没有 remote，返回空字符串。
func DetectGitRemote(rootPath string) string {
	cmd := exec.Command("git", "-C", rootPath, "remote", "-v")
	winhide.Apply(cmd)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "origin\t") {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				return parts[1]
			}
		}
	}
	return ""
}
