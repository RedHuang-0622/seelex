package dot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// ownership.go —— Dot 的**主观所有权与摘要账本**（v30 M1，裁决 1/2，
// docs/arch/dots-v2-session-centric-im.md §1.2/§2.4）。
//
//   - 每个参会 Dot 在自己的 `dots/<dot_id>/session_ownership.{jsonl,json}` 里按
//     **自身角色视角**维护会话所有权（OwnershipHash 确权）与主观 DreamDigest；
//   - 摘要仅供跨会话查询工具读取，**严禁注入任何聊天回合的 System Prompt 或
//     历史前缀**（零注入门禁在宿主层钉，本包只管落盘与判据）；
//   - 写序与 dots_pointer 同一口径：追加 .jsonl Sync → 原子替换 .json 折叠表，
//     崩溃截断半行可从账本自愈。

const (
	// OwnershipLedgerFile 是所有权追加账本（一行一条，JSONL）。
	OwnershipLedgerFile = "session_ownership.jsonl"
	// OwnershipFoldFile 是原子折叠表（按 SessionID last-wins）。
	OwnershipFoldFile = "session_ownership.json"
)

// 相对角色词表（封闭）。
const (
	RoleOwner       = "owner"
	RoleCoordinator = "coordinator"
	RoleMember      = "member"
)

// 权限词表（封闭）：会话内可做什么。
const (
	GrantRead     = "read"
	GrantSpeak    = "speak"
	GrantDispatch = "dispatch"
	GrantManage   = "manage"
)

// Ownership 是一个 Dot 对一条聊天会话的所有权与主观摘要行。
type Ownership struct {
	DotID     string `json:"dot_id"`
	SessionID string `json:"session_id"`
	// OwnershipHash 是确权唯一键：sha256(dot_id + "\n" + session_id + "\n" + role)。
	OwnershipHash string `json:"ownership_hash"`
	// Role 是相对该会话的角色（owner|coordinator|member）。
	Role string `json:"role"`
	// Grants 是本 Dot 在该会话内的权限（read|speak|dispatch|manage）。
	Grants []string `json:"grants,omitempty"`
	// DigestContentHash 是上次生成摘要时该会话的内容指纹（脏池判据的输入）。
	DigestContentHash string `json:"digest_content_hash,omitempty"`
	// DigestWatermarkSeq 是上次摘要覆盖到的事件水位。
	DigestWatermarkSeq uint64 `json:"digest_watermark_seq,omitempty"`
	// SubjectiveDreamDigest 是按本 Dot 职责视角提炼的导航摘要（仅跨会话查询工具可读）。
	SubjectiveDreamDigest string    `json:"subjective_dream_digest,omitempty"`
	LastTouchedAt         time.Time `json:"last_touched_at,omitempty"`
	// Recorded 标记该行来自显式登记（Create/Invite/Join），不是空投影。
	Recorded bool `json:"recorded,omitempty"`
	// Removed 标记退场墓碑（退群/删会话时追加，折叠读时移出该会话所有权）。
	Removed bool `json:"removed,omitempty"`
}

// ComputeOwnershipHash 是 OwnershipHash 的唯一实现（确权判据单一来源）。
func ComputeOwnershipHash(dotID, sessionID, role string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(dotID) + "\n" + strings.TrimSpace(sessionID) + "\n" + strings.TrimSpace(role)))
	return hex.EncodeToString(sum[:])
}

// normalizeOwnership 校验单行：词表封闭、hash 与 (dot,session,role) 一致。
func normalizeOwnership(item Ownership) (Ownership, error) {
	item.DotID = strings.TrimSpace(item.DotID)
	item.SessionID = strings.TrimSpace(item.SessionID)
	item.Role = strings.TrimSpace(item.Role)
	if item.DotID == "" || item.SessionID == "" {
		return Ownership{}, errors.New("store/dot: ownership 缺 dot_id/session_id")
	}
	switch item.Role {
	case RoleOwner, RoleCoordinator, RoleMember:
	default:
		return Ownership{}, fmt.Errorf("store/dot: ownership role %q 不在词表内（owner|coordinator|member）", item.Role)
	}
	grants := make([]string, 0, len(item.Grants))
	seen := map[string]struct{}{}
	for _, grant := range item.Grants {
		grant = strings.TrimSpace(grant)
		switch grant {
		case GrantRead, GrantSpeak, GrantDispatch, GrantManage:
		case "":
			continue
		default:
			return Ownership{}, fmt.Errorf("store/dot: ownership grant %q 不在词表内（read|speak|dispatch|manage）", grant)
		}
		if _, ok := seen[grant]; ok {
			continue
		}
		seen[grant] = struct{}{}
		grants = append(grants, grant)
	}
	item.Grants = grants
	want := ComputeOwnershipHash(item.DotID, item.SessionID, item.Role)
	if item.OwnershipHash == "" {
		item.OwnershipHash = want
	} else if item.OwnershipHash != want {
		return Ownership{}, fmt.Errorf("store/dot: ownership hash 与 (dot,session,role) 不一致（%s）", item.SessionID)
	}
	item.SubjectiveDreamDigest = strings.TrimSpace(item.SubjectiveDreamDigest)
	item.DigestContentHash = strings.TrimSpace(item.DigestContentHash)
	return item, nil
}

// OwnershipLedgerPath / OwnershipFoldPath 返回 `dots/<dot_id>/` 下的物理路径。
func OwnershipLedgerPath(dataRoot, dotID string) string {
	return filepath.Join(dataRoot, storeroot.DotsDirName, strings.TrimSpace(dotID), OwnershipLedgerFile)
}

func OwnershipFoldPath(dataRoot, dotID string) string {
	return filepath.Join(dataRoot, storeroot.DotsDirName, strings.TrimSpace(dotID), OwnershipFoldFile)
}

// AppendOwnership 登记一条所有权行（追加账本 + 折叠表 last-wins 原子替换）。
// 同 (Dot, Session) 重复登记 = 覆盖更新，不报错。
func (s *Store) AppendOwnership(dataRoot string, rec Ownership) error {
	rec, err := normalizeOwnership(rec)
	if err != nil {
		return err
	}
	if rec.LastTouchedAt.IsZero() {
		rec.LastTouchedAt = time.Now().UTC()
	}
	path := OwnershipFoldPath(dataRoot, rec.DotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	if err := appendOwnershipLocked(dataRoot, rec); err != nil {
		return err
	}
	return writeOwnershipFold(dataRoot, rec.DotID)
}

// EnsureOwnership 幂等登记所有权行：已有 (Dot, Session) 行时保持原值（不覆盖），
// 缺失时登记。Dream 摘要刷新与会话创建链共用，避免"先有摘要还是先有所有权"的
// 顺序耦合。
func (s *Store) EnsureOwnership(dataRoot string, rec Ownership) error {
	rec, err := normalizeOwnership(rec)
	if err != nil {
		return err
	}
	fold, err := readOwnershipFold(dataRoot, rec.DotID)
	if err != nil {
		return err
	}
	if _, ok := fold[rec.SessionID]; ok {
		return nil
	}
	return s.AppendOwnership(dataRoot, rec)
}

// UpdateOwnershipDigest 是主观摘要的**唯一写入口**：hash/watermark/摘要一次落定。
// Dream 周期尾调用（RefreshSubjectiveDigests 链）；摘要绝不进聊天上下文。
func (s *Store) UpdateOwnershipDigest(dataRoot, dotID, sessionID, contentHash string, headSeq uint64, digest string) error {
	path := OwnershipFoldPath(dataRoot, dotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	fold, err := readOwnershipFold(dataRoot, dotID)
	if err != nil {
		return err
	}
	rec, ok := fold[sessionID]
	if !ok {
		return fmt.Errorf("store/dot: dot %q 对会话 %q 没有所有权行（先登记所有权再刷摘要）", dotID, sessionID)
	}
	rec.DigestContentHash = strings.TrimSpace(contentHash)
	rec.DigestWatermarkSeq = headSeq
	rec.SubjectiveDreamDigest = strings.TrimSpace(digest)
	rec.LastTouchedAt = time.Now().UTC()
	rec, err = normalizeOwnership(rec)
	if err != nil {
		return err
	}
	return appendOwnershipLocked(dataRoot, rec)
}

// RemoveOwnership 退场一条所有权行（退群/删会话时追加墓碑 + 原子重建折叠表；幂等）。
func (s *Store) RemoveOwnership(dataRoot, dotID, sessionID string) error {
	dotID = strings.TrimSpace(dotID)
	sessionID = strings.TrimSpace(sessionID)
	if dotID == "" || sessionID == "" {
		return errors.New("store/dot: remove ownership 缺 dot_id/session_id")
	}
	path := OwnershipFoldPath(dataRoot, dotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	fold, err := readOwnershipFold(dataRoot, dotID)
	if err != nil {
		return err
	}
	if _, ok := fold[sessionID]; !ok {
		return nil
	}
	tombstone := Ownership{
		DotID:         dotID,
		SessionID:     sessionID,
		Removed:       true,
		LastTouchedAt: time.Now().UTC(),
	}
	if err := appendOwnershipLocked(dataRoot, tombstone); err != nil {
		return err
	}
	return writeOwnershipFold(dataRoot, dotID)
}

// ListOwnership 读某 Dot 的全部所有权行（折叠读；摘要仅供跨会话查询工具消费）。
func (s *Store) ListOwnership(dataRoot, dotID string) ([]Ownership, error) {
	fold, err := readOwnershipFold(dataRoot, dotID)
	if err != nil {
		return nil, err
	}
	out := make([]Ownership, 0, len(fold))
	for _, rec := range fold {
		out = append(out, rec)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out, nil
}

// appendOwnershipLocked 追加一行账本（调用方持路径锁）。
func appendOwnershipLocked(dataRoot string, rec Ownership) error {
	path := OwnershipLedgerPath(dataRoot, rec.DotID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		return err
	}
	return file.Sync()
}

// writeOwnershipFold 从账本重建折叠表并原子替换（调用方持锁）。
func writeOwnershipFold(dataRoot, dotID string) error {
	fold, err := readOwnershipFold(dataRoot, dotID)
	if err != nil {
		return err
	}
	list := make([]Ownership, 0, len(fold))
	for _, rec := range fold {
		list = append(list, rec)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].SessionID < list[j].SessionID })
	payload, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return storeroot.WriteAtomic(OwnershipFoldPath(dataRoot, dotID), payload, 0o600)
}

// readOwnershipFold 读账本并折叠（末尾半行 = 崩溃残尾，跳过；中间行坏显式报错）。
func readOwnershipFold(dataRoot, dotID string) (map[string]Ownership, error) {
	data, err := os.ReadFile(OwnershipLedgerPath(dataRoot, dotID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]Ownership{}, nil
		}
		return nil, err
	}
	fold := map[string]Ownership{}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec Ownership
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			if index == len(lines)-1 {
				break
			}
			return nil, fmt.Errorf("store/dot: decode ownership row: %w", err)
		}
		if rec.Removed {
			delete(fold, rec.SessionID)
			continue
		}
		fold[rec.SessionID] = rec
	}
	return fold, nil
}
