package agentprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"gopkg.in/yaml.v3"
)

const (
	KindMain     = "main"
	KindSubagent = "subagent"

	OriginBuiltin  = "builtin"
	OriginUser     = "user"
	OriginImported = "imported"
)

type frontMatter struct {
	ID            string   `yaml:"id"`
	Name          string   `yaml:"name"`
	Domain        string   `yaml:"domain"`
	Description   string   `yaml:"description"`
	Kind          string   `yaml:"kind"`
	Plugins       []string `yaml:"plugins"`
	Skills        []string `yaml:"skills"`
	Requires      []string `yaml:"requires"`
	ToolsPolicy   string   `yaml:"tools_policy"`
	ModelPolicy   string   `yaml:"model_policy"`
	MaxTurns      int      `yaml:"max_turns"`
	MaxLoops      int      `yaml:"max_loops"`
	WorkspaceMode string   `yaml:"workspace_mode"`
	Version       string   `yaml:"version"`
}

// 权限面与工作区面的闭集：写错一个词必须加载失败，不能静默落到更宽的默认
// （见 docs/arch/agent-role-capability-model.md §0/§1.2）。
var (
	toolsPolicyValues   = []string{"readonly", "readwrite", "full"}
	workspaceModeValues = []string{"ephemeral", "bound", "inherit"}
)

// validEnum 报告 value 是否落在闭集里。
func validEnum(value string, allowed []string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

// ParseProfile parses an agent.md file (YAML front matter + markdown system prompt body).
func ParseProfile(raw []byte, origin string) (dto.AgentProfile, error) {
	fmRaw, body, err := splitFrontMatter(string(raw))
	if err != nil {
		return dto.AgentProfile{}, err
	}
	var fm frontMatter
	if err := yaml.Unmarshal([]byte(fmRaw), &fm); err != nil {
		return dto.AgentProfile{}, fmt.Errorf("agentprofile: parse front matter: %w", err)
	}
	id := strings.TrimSpace(fm.ID)
	if id == "" {
		return dto.AgentProfile{}, errors.New("agentprofile: id is required")
	}
	kind := strings.ToLower(strings.TrimSpace(fm.Kind))
	if kind == "" {
		kind = KindSubagent
	}
	if kind != KindMain && kind != KindSubagent {
		return dto.AgentProfile{}, fmt.Errorf("agentprofile: invalid kind %q (must be main|subagent)", fm.Kind)
	}
	toolsPolicy := strings.ToLower(strings.TrimSpace(fm.ToolsPolicy))
	if toolsPolicy == "" {
		toolsPolicy = "readonly"
	}
	if !validEnum(toolsPolicy, toolsPolicyValues) {
		return dto.AgentProfile{}, fmt.Errorf("agentprofile: profile %q: invalid tools_policy %q (must be readonly|readwrite|full)",
			id, strings.TrimSpace(fm.ToolsPolicy))
	}
	wsMode := strings.ToLower(strings.TrimSpace(fm.WorkspaceMode))
	if wsMode == "" {
		wsMode = "ephemeral"
	}
	if !validEnum(wsMode, workspaceModeValues) {
		return dto.AgentProfile{}, fmt.Errorf("agentprofile: profile %q: invalid workspace_mode %q (must be ephemeral|bound|inherit)",
			id, strings.TrimSpace(fm.WorkspaceMode))
	}
	p := dto.AgentProfile{
		ID:            id,
		Name:          strings.TrimSpace(fm.Name),
		Domain:        strings.TrimSpace(fm.Domain),
		Description:   strings.TrimSpace(fm.Description),
		Kind:          kind,
		SystemPrompt:  strings.TrimSpace(body),
		Plugins:       cleanList(fm.Plugins),
		Skills:        cleanList(fm.Skills),
		Requires:      cleanList(fm.Requires),
		ToolsPolicy:   toolsPolicy,
		ModelPolicy:   strings.TrimSpace(fm.ModelPolicy),
		MaxTurns:      fm.MaxTurns,
		MaxLoops:      fm.MaxLoops,
		WorkspaceMode: wsMode,
		Origin:        origin,
		Version:       strings.TrimSpace(fm.Version),
	}
	if p.Name == "" {
		p.Name = p.ID
	}
	p.PromptHash = ComputeHash(p)
	return p, nil
}

// FormatProfile serializes an AgentProfile back into agent.md format.
func FormatProfile(p dto.AgentProfile) ([]byte, error) {
	fm := frontMatter{
		ID:            strings.TrimSpace(p.ID),
		Name:          strings.TrimSpace(p.Name),
		Domain:        strings.TrimSpace(p.Domain),
		Description:   strings.TrimSpace(p.Description),
		Kind:          strings.TrimSpace(p.Kind),
		Plugins:       p.Plugins,
		Skills:        p.Skills,
		Requires:      p.Requires,
		ToolsPolicy:   strings.TrimSpace(p.ToolsPolicy),
		ModelPolicy:   strings.TrimSpace(p.ModelPolicy),
		MaxTurns:      p.MaxTurns,
		MaxLoops:      p.MaxLoops,
		WorkspaceMode: strings.TrimSpace(p.WorkspaceMode),
		Version:       strings.TrimSpace(p.Version),
	}
	head, err := yaml.Marshal(&fm)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.Write(head)
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(p.SystemPrompt))
	b.WriteString("\n")
	return []byte(b.String()), nil
}

// ComputeHash returns a deterministic content hash for an immutable profile snapshot.
//
// Requires 刻意**不**参与哈希：它是角色目录元数据（这个岗位需要哪些能力），用于
// 加载期/派发期门禁推演；人设身份由 id/kind/权限面/装配面/提示词决定。把 requires
// 算进来会让"补一条能力声明"看起来像"人设变了"，从而无谓地漂移派发快照与缓存键。
func ComputeHash(p dto.AgentProfile) string {
	h := sha256.New()
	h.Write([]byte(p.ID))
	h.Write([]byte{0})
	h.Write([]byte(p.Kind))
	h.Write([]byte{0})
	h.Write([]byte(p.ToolsPolicy))
	h.Write([]byte{0})
	h.Write([]byte(strings.Join(p.Plugins, ",")))
	h.Write([]byte{0})
	h.Write([]byte(strings.Join(p.Skills, ",")))
	h.Write([]byte{0})
	h.Write([]byte(p.SystemPrompt))
	return "sha256:" + hex.EncodeToString(h.Sum(nil)[:8])
}

// LoadDir scans <dir>/*/agent.md and returns parsed profiles tagged with origin.
// Missing directories return an empty slice without error.
func LoadDir(dir, origin string) ([]dto.AgentProfile, error) {
	if strings.TrimSpace(dir) == "" {
		return []dto.AgentProfile{}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []dto.AgentProfile{}, nil
		}
		return nil, err
	}
	out := make([]dto.AgentProfile, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		file := filepath.Join(dir, entry.Name(), "agent.md")
		raw, err := os.ReadFile(file)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		profile, err := ParseProfile(raw, origin)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		out = append(out, profile)
	}
	return out, nil
}

func splitFrontMatter(text string) (string, string, error) {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	trimmed := strings.TrimPrefix(normalized, "\uFEFF")
	if !strings.HasPrefix(trimmed, "---\n") {
		return "", "", errors.New("agentprofile: missing YAML front matter delimiter '---'")
	}
	rest := trimmed[4:]
	idx := strings.Index(rest, "\n---\n")
	if idx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			return rest[:len(rest)-4], "", nil
		}
		return "", "", errors.New("agentprofile: unterminated YAML front matter")
	}
	return rest[:idx], rest[idx+5:], nil
}

func cleanList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, v := range in {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

// ResolveBuiltinDir 定位出厂 agents 目录（可执行文件旁的 agents/ 或工作目录向上的 agents/）。
// hub 按档案拉起下级与会话宿主的 agent_* 工具面共用这一份定位判据。
func ResolveBuiltinDir() string {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(exeDir, "agents"), filepath.Join(exeDir, "..", "agents"))
	}
	if wd, err := os.Getwd(); err == nil {
		for dir := wd; ; dir = filepath.Dir(dir) {
			candidates = append(candidates, filepath.Join(dir, "agents"))
			if parent := filepath.Dir(dir); parent == dir {
				break
			}
		}
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			return c
		}
	}
	return ""
}
