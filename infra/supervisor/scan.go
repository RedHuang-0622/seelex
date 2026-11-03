package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 本文件是**开机扫描**：从会话目录根枚举"盘上已经有谁"。
//
// 三条纪律（与 `store/session_scan.go` 同源，但**只取编排面需要的那一小块**）：
//
//  1. **身份从内容读**：目录名是 hash，本身不含会话 ID（`session-<hash>`）。
//     会话 ID 只来自 `metadata/guide.json` 的 `session_id`。
//  2. **单条目录坏不得让整体失败**：坏的收集成 Failures 继续扫——一个被手改坏的目录
//     不该拦住整次开机（但它必须出声，见 Boot）。
//  3. **顺序稳定**：按目录名排序。级联顺序要可引用、可断言，随机顺序的台账写不出来。
//
// 本包**不**复制 store 的两条读面细节：目录名 == "session-"+Hash(session_id) 的校验，
// 以及 last_seq 的读取。前者是 store 的落点纪律（复制一份就是第二个实现），
// 后者编排面完全用不上——谁承载会话与事件号无关。全部读法都走只读文件系统，
// 因为启动器要能在没有引擎、没有存储抽象的机器上把会话拉起来（C4）。

// sessionGuideFile 是会话身份的落点（与 store 的读面同一份文件）。
const sessionGuideFile = "metadata/guide.json"

// Session 是开机扫描发现的一个会话。
type Session struct {
	// ID 是会话身份（来自 guide.json，不是目录名）。
	ID string
	// Dir 是会话目录（只用于日志与排查，编排面不做判断）。
	Dir string
	// UpdatedAt 是 guide.json 里的更新时间（零值 = 没写，不影响编排）。
	UpdatedAt time.Time
}

// ScanFailure 是一条扫不动的目录（人话原因）。
type ScanFailure struct {
	Path   string
	Reason string
}

// Scan 是一次开机扫描的结果。
type Scan struct {
	Sessions []Session
	Failures []ScanFailure
}

// ScanSessions 枚举会话目录根下的全部会话（`project-*/session-*/`）。
//
// 返回 error 只表示"根整体读不出来"；根不存在（全新安装）按空目录处理，不算错误。
func ScanSessions(root string) (Scan, error) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return Scan{}, errors.New("supervisor: 开机扫描缺少会话目录根")
	}
	projects, err := os.ReadDir(trimmed)
	if errors.Is(err, os.ErrNotExist) {
		return Scan{}, nil // 全新安装：还没有任何一个会话目录
	}
	if err != nil {
		return Scan{}, fmt.Errorf("supervisor: 读会话目录根 %q: %w", trimmed, err)
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Name() < projects[j].Name() })
	scan := Scan{}
	for _, project := range projects {
		if !project.IsDir() || !strings.HasPrefix(project.Name(), "project-") {
			continue
		}
		projectDir := filepath.Join(trimmed, project.Name())
		sessions, readErr := os.ReadDir(projectDir)
		if readErr != nil {
			scan.Failures = append(scan.Failures, ScanFailure{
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
			dir := filepath.Join(projectDir, session.Name())
			id, updatedAt, reason := readSessionGuide(dir)
			if reason != "" {
				scan.Failures = append(scan.Failures, ScanFailure{Path: relative, Reason: reason})
				continue
			}
			scan.Sessions = append(scan.Sessions, Session{ID: id, Dir: dir, UpdatedAt: updatedAt})
		}
	}
	return scan, nil
}

// readSessionGuide 读会话身份（唯一来源：`metadata/guide.json` 的 session_id）。
func readSessionGuide(dir string) (sessionID string, updatedAt time.Time, reason string) {
	path := filepath.Join(dir, sessionGuideFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", time.Time{}, "缺少 metadata/guide.json（无法从内容确定会话身份）"
	}
	if err != nil {
		return "", time.Time{}, fmt.Sprintf("读 metadata/guide.json 失败：%v", err)
	}
	var guide struct {
		SessionID string    `json:"session_id"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	if err := json.Unmarshal(data, &guide); err != nil {
		return "", time.Time{}, fmt.Sprintf("metadata/guide.json 不是合法 JSON：%v", err)
	}
	if strings.TrimSpace(guide.SessionID) == "" {
		return "", time.Time{}, "metadata/guide.json 里 session_id 为空（无法确定会话身份）"
	}
	updatedAt = guide.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = guide.CreatedAt
	}
	return guide.SessionID, updatedAt.UTC(), ""
}
