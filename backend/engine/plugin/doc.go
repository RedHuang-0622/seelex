package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	DocKindPluginMD = "plugin_md"
	DocKindReadme   = "readme"
	DocKindSkillMD  = "skill_md"

	// maxPluginDocBytes 限制单次按需读取的插件/Skill 文档体积，防止异常大文件撑爆 RPC。
	maxPluginDocBytes = 512 << 10
)

// Document 表示一次按需读取到的插件文档（plugin.md / README.md / SKILL.md）。
type Document struct {
	Plugin  string
	Kind    string
	Skill   string
	Title   string
	Path    string
	Exists  bool
	Content string
}

// ReadDocument 按插件名与文档类别读取已加载插件的 plugin.md、README.md 或指定 Skill 的 SKILL.md。
// 所有路径均由已加载的 Plugin / Skill 元数据解析，不接受调用方传入任意磁盘路径。
func (m *Manager) ReadDocument(pluginName, kind, skillName string) (Document, error) {
	if m == nil {
		return Document{}, errors.New("plugin manager is not configured")
	}
	pluginName = strings.TrimSpace(pluginName)
	kind = strings.TrimSpace(kind)
	skillName = strings.TrimSpace(skillName)
	if pluginName == "" {
		return Document{}, errors.New("plugin name is required")
	}

	m.mu.Lock()
	p, ok := m.plugins[pluginName]
	m.mu.Unlock()
	if !ok {
		return Document{}, fmt.Errorf("plugin %q not found", pluginName)
	}

	switch kind {
	case DocKindPluginMD:
		doc := Document{
			Plugin: p.Name,
			Kind:   DocKindPluginMD,
			Title:  manifestFile,
			Path:   p.FilePath,
		}
		if strings.TrimSpace(p.FilePath) == "" {
			if strings.TrimSpace(p.Prompt) == "" {
				return doc, nil
			}
			doc.Exists = true
			doc.Content = p.Prompt
			return doc, nil
		}
		content, exists, err := readBoundedFile(p.FilePath)
		if err != nil {
			return Document{}, fmt.Errorf("read plugin %q %s: %w", p.Name, manifestFile, err)
		}
		doc.Exists = exists
		doc.Content = content
		return doc, nil

	case DocKindReadme:
		doc := Document{
			Plugin: p.Name,
			Kind:   DocKindReadme,
			Title:  "README.md",
		}
		if strings.TrimSpace(p.RootDir) == "" {
			return doc, nil
		}
		for _, candidate := range []string{"README.md", "readme.md"} {
			full := filepath.Join(p.RootDir, candidate)
			content, exists, err := readBoundedFile(full)
			if err != nil {
				return Document{}, fmt.Errorf("read plugin %q %s: %w", p.Name, candidate, err)
			}
			if exists {
				doc.Title = candidate
				doc.Path = full
				doc.Exists = true
				doc.Content = content
				return doc, nil
			}
		}
		return doc, nil

	case DocKindSkillMD:
		if skillName == "" {
			return Document{}, errors.New("skill name is required")
		}
		for _, sk := range p.Skills {
			if sk.Name != skillName {
				continue
			}
			doc := Document{
				Plugin: p.Name,
				Kind:   DocKindSkillMD,
				Skill:  sk.Name,
				Title:  "SKILL.md",
				Path:   sk.FilePath,
			}
			if strings.TrimSpace(sk.FilePath) == "" {
				if strings.TrimSpace(sk.Prompt) == "" {
					return doc, nil
				}
				doc.Exists = true
				doc.Content = sk.Prompt
				return doc, nil
			}
			content, exists, err := readBoundedFile(sk.FilePath)
			if err != nil {
				return Document{}, fmt.Errorf("read skill %q SKILL.md: %w", sk.Name, err)
			}
			doc.Exists = exists
			doc.Content = content
			return doc, nil
		}
		return Document{}, fmt.Errorf("skill %q not found in plugin %q", skillName, p.Name)

	default:
		return Document{}, fmt.Errorf("unknown plugin document kind %q", kind)
	}
}

func readBoundedFile(path string) (string, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	if info.IsDir() {
		return "", false, nil
	}
	if info.Size() > maxPluginDocBytes {
		return "", false, fmt.Errorf("document exceeds %d bytes limit (%d bytes)", maxPluginDocBytes, info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(data), true, nil
}
