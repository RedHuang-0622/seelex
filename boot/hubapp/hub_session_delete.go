package hubapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// frameworkEventLogName 是执行事实事件库的文件名。store 包把同一名字定义在
// sessionstore.go（未导出），boot 侧不 import store 根包的内部件，这里按
// 布局事实留一份字面量——名字漂移时删除读不到事件库，身份读法会退回
// "metadata 里没有 session_id 身份栏"，不会误删。
const frameworkEventLogName = "framework-events.json"

// hubSessionDataDeleter 是 `session.delete` 的 hub 侧持久数据删除端（B-删除
// 改设计）：删除休眠会话**不唤醒 sessiond**——为一个删除拉起整个宿主进程
// 是凭空的性能热点。hub 直接按 project 作用域删掉会话目录，与子会话回收
// （hubReclaimSessionStore → Router.DeleteWorkspace）同一套机器。
type hubSessionDeleteRouter interface {
	DeleteWorkspace(workspaceID, sessionID string) error
}

type hubSessionDataDeleter struct {
	router     hubSessionDeleteRouter
	workspaces *storeworkspace.Repo
	storePath  string
}

var _ interface {
	DeleteSessionData(ctx context.Context, sessionID string) error
} = (*hubSessionDataDeleter)(nil)

func newHubSessionDataDeleter(router hubSessionDeleteRouter, storePath string) (*hubSessionDataDeleter, error) {
	if router == nil {
		var unwired *hubSessionDataDeleter // 未开 router 时不装配会话删除器
		return unwired, nil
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
// （别家会话）不触碰、不报错——那是别人的旅程；身份读不出来（元数据损坏、
// 事件库无共识）也不触碰，但必须把原因报给上层，不能把"没核过身份"演成
// "删除成功"。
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

// readStoredSessionID 读会话目录的身份栏，身份一律**从内容读**（与 store 扫描
// 同一口径：目录名是 hash，本身不含身份）。来源按权威顺序：
//
//  1. metadata/guide.json —— 布局身份权威（store 会话扫描用同一份）；
//  2. metadata/system.json —— 系统提示词快照（v8 布局），首笔提交前先写；
//  3. metadata/message.json —— message 模块头信封，每次 commit 都写 session_id；
//  4. framework-events.json —— 执行事实事件库（2026-11-12 事故的补口）：定时
//     任务等会话可能还没写过任何 message/system，目录由框架事件写手创建。事件
//     载荷里的 session_id 与目录名同为 Hash 绑定的两半，可以作为身份；只认
//     "全库恰好一个不同 session_id"的目录——多个不同 id = 无共识 = 拒绝。
//
// 四处都读不出身份 = 目录无身份，拒绝删除。
func readStoredSessionID(sessionDir string) (string, error) {
	for _, name := range []string{"guide.json", "system.json", "message.json"} {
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
	return readFrameworkEventSessionID(sessionDir)
}

// readFrameworkEventSessionID 从 framework-events.json 的内容核身份：收集全部
// 载荷里的 session_id（兼容绑定事件 payload.session_id 与遥测 summary 的
// locations[].ids.session_id 两种形状），恰好一个不同值才算有身份。
func readFrameworkEventSessionID(sessionDir string) (string, error) {
	payload, err := os.ReadFile(filepath.Join(sessionDir, frameworkEventLogName))
	if err != nil {
		return "", fmt.Errorf("metadata 里没有 session_id 身份栏")
	}
	identity := ""
	decoder := json.NewDecoder(bytes.NewReader(payload))
	for {
		var line map[string]json.RawMessage
		if err := decoder.Decode(&line); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return "", fmt.Errorf("framework-events.json 不是合法 JSON: %w", err)
		}
		raw, ok := line["payload"]
		if !ok {
			continue
		}
		for _, id := range collectSessionIDFields(raw) {
			if identity == "" {
				identity = id
			} else if identity != id {
				return "", fmt.Errorf("framework-events.json 里出现多个不同 session_id（身份无共识）")
			}
		}
	}
	if strings.TrimSpace(identity) == "" {
		return "", fmt.Errorf("metadata 里没有 session_id 身份栏")
	}
	return identity, nil
}

// collectSessionIDFields 深度优先收集载荷里所有 "session_id" 字符串值；事件
// 形状有过两代（绑定事件与遥测 summary），逐形状枚举会在下一代事件上再漂移
// 一次，按键收集对两代（及以后）形状同一份判据。
func collectSessionIDFields(payload json.RawMessage) []string {
	var node any
	if json.Unmarshal(payload, &node) != nil {
		return nil
	}
	ids := make([]string, 0, 1)
	var walk func(value any)
	walk = func(value any) {
		switch typed := value.(type) {
		case map[string]any:
			for key, child := range typed {
				if key == "session_id" {
					if text, ok := child.(string); ok && strings.TrimSpace(text) != "" {
						ids = append(ids, text)
					}
					continue
				}
				walk(child)
			}
		case []any:
			for _, child := range typed {
				walk(child)
			}
		}
	}
	walk(node)
	return ids
}
