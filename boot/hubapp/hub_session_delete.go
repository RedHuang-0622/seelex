package hubapp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hubSessionDataDeleter 是 `session.delete` 的 hub 侧持久数据删除端（B-删除
// 改设计）：删除休眠会话**不唤醒 sessiond**——为一个删除拉起整个宿主进程
// 是凭空的性能热点。hub 直接按 project 作用域删掉会话目录，与子会话回收
// （hubReclaimSessionStore → Router.DeleteWorkspace）同一套机器。
type hubSessionDataDeleter struct {
	router     hubReclaimSessionStore
	workspaces *storeworkspace.Repo
	storePath  string
}

var _ interface {
	DeleteSessionData(ctx context.Context, sessionID string) error
} = (*hubSessionDataDeleter)(nil)

func newHubSessionDataDeleter(router hubReclaimSessionStore, storePath string) (*hubSessionDataDeleter, error) {
	if router == nil {
		return nil, nil
	}
	workspaces, err := storeworkspace.NewRepoWithStore(filepath.Dir(storePath))
	if err != nil {
		return nil, fmt.Errorf("hub: open workspace bindings for session delete: %w", err)
	}
	return &hubSessionDataDeleter{router: router, workspaces: workspaces, storePath: storePath}, nil
}

// DeleteSessionData 删掉会话的持久数据（用户定案顺序的第 2 步）。
// 定位顺序：绑定在 → 既有 project 作用域路径；绑定缺失 → 按确定性命名
// `sessions-json/project-*/session-<Hash(session_id)>` 直接定位（目录名是
// session_id 的确定性哈希，`store/sessionstore.go` 是命名权威），并以
// metadata/system.json 的 session_id 反核身份防碰撞。都找不到才报
// ErrSessionNotFound 语义（真不存在）。
func (d *hubSessionDataDeleter) DeleteSessionData(ctx context.Context, sessionID string) error {
	if d == nil || d.router == nil {
		return fmt.Errorf("hub: session data deleter is not assembled")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("hub: session delete requires a session id")
	}
	if err := d.workspaces.Refresh(); err != nil {
		return fmt.Errorf("hub: refresh workspace bindings: %w", err)
	}
	if binding, ok := d.workspaces.SessionWorkspace(sessionID); ok && strings.TrimSpace(binding.ID) != "" {
		return d.router.DeleteWorkspace(binding.ID, sessionID)
	}
	return d.deleteUnboundByLocation(ctx, sessionID)
}

// deleteUnboundByLocation 按 (projectScope, sessionID) 两级键删未绑定会话。
// 未绑定会话的归属作用域是空 project（Hash("") 分片，store 侧事实）——主删除
// 走 O(1) 直查，不做全分片扫描；同哈希散落在其它 project 分片下的同名目录
// 视为错误旅程副本，身份核验通过后一并清（维护当前正确旅程，G2"删干净"）；
// 身份不符（别家会话数据）绝不触碰。
func (d *hubSessionDataDeleter) deleteUnboundByLocation(ctx context.Context, sessionID string) error {
	dataRoot := filepath.Dir(d.storePath)
	sessionHash := storeroot.Hash(sessionID)
	storeRoot := filepath.Join(dataRoot, "sessions-json")
	deleted := 0
	candidates := 0
	// 主路径：空 project 作用域（未绑定会话的既定归宿）。
	primary := filepath.Join(storeRoot, "project-"+storeroot.Hash(""), "session-"+sessionHash)
	if _, err := os.Stat(primary); err == nil {
		candidates++
		if removed, err := d.removeVerifiedJourney(primary, sessionID); err != nil {
			return err
		} else if removed {
			deleted++
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("hub: 检查会话目录 %s: %w", primary, err)
	}
	// 错误旅程清扫：同 session 哈希落在其它 project 分片（改绑/异常期副本）。
	matches, _ := filepath.Glob(filepath.Join(storeRoot, "project-*", "session-"+sessionHash))
	for _, dir := range matches {
		if samePath(dir, primary) {
			continue
		}
		candidates++
		removed, err := d.removeVerifiedJourney(dir, sessionID)
		if err != nil {
			return err
		}
		if removed {
			deleted++
		}
	}
	// lease epoch 目录同哈希命名，一并清（缺席不算错）。
	if err := os.RemoveAll(filepath.Join(storeRoot, "lease", "session-"+sessionHash)); err != nil {
		return fmt.Errorf("hub: 删除会话租约目录失败: %w", err)
	}
	if deleted == 0 {
		if candidates == 0 {
			return fmt.Errorf("%w：会话 %q 尚无持久数据", apphub.ErrSessionDataNotFound, sessionID)
		}
		return fmt.Errorf("hub: 会话 %q 找到存储候选目录，但身份核验未通过（未删除任何数据）", sessionID)
	}
	return nil
}

// removeVerifiedJourney 核验目录身份后删除；返回是否真删了。身份不符
// （别家会话或无身份栏）不触碰、不报错——那是别人的旅程。
func (d *hubSessionDataDeleter) removeVerifiedJourney(dir, sessionID string) (bool, error) {
	identity, err := readStoredSessionID(dir)
	if err != nil {
		return false, fmt.Errorf("hub: 读取会话目录 %s 的身份栏失败: %w", dir, err)
	}
	if identity != sessionID {
		return false, nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, fmt.Errorf("hub: 删除会话目录 %s: %w", dir, err)
	}
	return true, nil
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// readStoredSessionID 读会话目录的身份栏：metadata/system.json（系统提示词
// 快照，v8 布局）缺席时回退 metadata/message.json（message 模块头信封，
// 每次 commit 都写 session_id）。两者都缺 = 目录无身份，拒绝删除。
func readStoredSessionID(sessionDir string) (string, error) {
	for _, name := range []string{"system.json", "message.json"} {
		payload, err := os.ReadFile(filepath.Join(sessionDir, "metadata", name))
		if err != nil {
			continue
		}
		var meta struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(payload, &meta); err != nil {
			return "", err
		}
		if id := strings.TrimSpace(meta.SessionID); id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("metadata 里没有 session_id 身份栏")
}
