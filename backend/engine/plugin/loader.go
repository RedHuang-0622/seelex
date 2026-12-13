package plugin

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/internal/frontmatter"
)

const manifestFile = "plugin.md"

var validPluginName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

type manifest struct {
	SchemaVersion int         `yaml:"schema_version"`
	Name          string      `yaml:"name"`
	Description   string      `yaml:"description"`
	Include       []string    `yaml:"include"`
	Exclude       []string    `yaml:"exclude"`
	MCPServers    []MCPServer `yaml:"mcp_servers"`
}

type Loader struct{ roots []string }

func NewLoader(roots ...string) *Loader {
	cleaned := make([]string, 0, len(roots))
	for _, root := range roots {
		if root = strings.TrimSpace(root); root != "" {
			cleaned = append(cleaned, filepath.Clean(root))
		}
	}
	return &Loader{roots: cleaned}
}

// PrimaryRoot 返回写侧（plugin_create / skill_create）应落盘的根：责任链上**第一个
// 真实存在**的根。根解析是责任链之后（`wiring/config` 的 PluginRootChain），链首往往是
// 交付树里的路径，本机开发场景并不存在它——脚手架必须落到用户此刻真正在用的那份
// 插件目录，否则"创建成功但 reload 看不到"（写进 A 处、读 B 处）。
// 链上都不存在时退回链首：与旧口径一致（Create 会把它 MkdirAll 出来）。
func (l *Loader) PrimaryRoot() string {
	if l == nil || len(l.roots) == 0 {
		return ""
	}
	for _, root := range l.roots {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			return root
		}
	}
	return l.roots[0]
}

func (l *Loader) LoadAll() ([]Plugin, error) {
	return l.loadAllMode(true)
}

// LoadMetadataAll discovers plugins and their private skills across roots without
// retaining Markdown prompt bodies in memory. Callers can hydrate the active
// plugin's prompt on demand via Plugin.LoadPrompt or Manager.Current.
func (l *Loader) LoadMetadataAll() ([]Plugin, error) {
	return l.loadAllMode(false)
}

func (l *Loader) loadAllMode(includePrompt bool) ([]Plugin, error) {
	seen := make(map[string]Plugin)
	for _, root := range l.roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("plugin load root %s: %w", root, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() || !validPluginName.MatchString(entry.Name()) {
				continue
			}
			if _, exists := seen[entry.Name()]; exists {
				continue
			}
			loaded, err := loadPluginMode(root, entry.Name(), includePrompt)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			seen[loaded.Name] = loaded
		}
	}
	result := make([]Plugin, 0, len(seen))
	for _, p := range seen {
		result = append(result, p)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

func (l *Loader) Load(name string) (*Plugin, error) {
	if !validPluginName.MatchString(name) {
		return nil, fmt.Errorf("invalid plugin name %q", name)
	}
	for _, root := range l.roots {
		loaded, err := loadPlugin(root, name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &loaded, nil
	}
	return nil, fmt.Errorf("plugin %q not found", name)
}

const maxPluginManifestCacheEntries = 512

type cachedPluginManifest struct {
	size          int64
	modTimeNano   int64
	directoryName string
	pluginRoot    string
	schemaVersion int
	name          string
	description   string
	include       []string
	exclude       []string
	prompt        string
	promptLoaded  bool
	mcpServers    []MCPServer
}

func (m cachedPluginManifest) toPlugin(path string, skills []skill.Skill, includePrompt bool) Plugin {
	var include []string
	if len(m.include) > 0 {
		include = append([]string(nil), m.include...)
	}
	var exclude []string
	if len(m.exclude) > 0 {
		exclude = append([]string(nil), m.exclude...)
	}
	prompt := ""
	if includePrompt {
		prompt = m.prompt
	}
	return Plugin{
		SchemaVersion:      m.schemaVersion,
		Name:               m.name,
		Description:        m.description,
		Include:            include,
		Exclude:            exclude,
		Prompt:             prompt,
		RootDir:            m.pluginRoot,
		FilePath:           path,
		MCPServers:         cloneMCPServers(m.mcpServers),
		Skills:             skills,
		promptLazy:         !includePrompt,
		contentSize:        m.size,
		contentModTimeNano: m.modTimeNano,
	}
}

func cloneMCPServers(in []MCPServer) []MCPServer {
	if len(in) == 0 {
		return []MCPServer{}
	}
	out := make([]MCPServer, len(in))
	for i, s := range in {
		if len(s.Args) > 0 {
			s.Args = append([]string(nil), s.Args...)
		}
		if len(s.Env) > 0 {
			s.Env = append([]string(nil), s.Env...)
		}
		out[i] = s
	}
	return out
}

type pluginManifestCache struct {
	mu      sync.RWMutex
	entries map[string]cachedPluginManifest
}

var globalPluginManifestCache = &pluginManifestCache{
	entries: make(map[string]cachedPluginManifest),
}

func (c *pluginManifestCache) get(path string, size, modTimeNano int64, directoryName, pluginRoot string, needPrompt bool) (cachedPluginManifest, bool) {
	c.mu.RLock()
	entry, ok := c.entries[path]
	c.mu.RUnlock()
	if !ok ||
		entry.size != size ||
		entry.modTimeNano != modTimeNano ||
		entry.directoryName != directoryName ||
		entry.pluginRoot != pluginRoot {
		return cachedPluginManifest{}, false
	}
	if needPrompt && !entry.promptLoaded {
		return cachedPluginManifest{}, false
	}
	return entry, true
}

func (c *pluginManifestCache) put(path string, entry cachedPluginManifest) {
	c.mu.Lock()
	if len(c.entries) >= maxPluginManifestCacheEntries {
		c.entries = make(map[string]cachedPluginManifest)
	}
	if existing, ok := c.entries[path]; ok &&
		existing.size == entry.size &&
		existing.modTimeNano == entry.modTimeNano &&
		existing.promptLoaded && !entry.promptLoaded {
		c.mu.Unlock()
		return
	}
	c.entries[path] = entry
	c.mu.Unlock()
}

func (c *pluginManifestCache) delete(path string) {
	c.mu.Lock()
	delete(c.entries, path)
	c.mu.Unlock()
}

func loadPlugin(root, directoryName string) (Plugin, error) {
	return loadPluginMode(root, directoryName, true)
}

func loadPluginMode(root, directoryName string, includePrompt bool) (Plugin, error) {
	pluginRoot := filepath.Join(root, directoryName)
	path := filepath.Join(pluginRoot, manifestFile)
	info, err := os.Stat(path)
	if err != nil {
		return Plugin{}, err
	}
	size := info.Size()
	modNano := info.ModTime().UnixNano()
	var parsed cachedPluginManifest
	var hit bool
	if !info.IsDir() {
		parsed, hit = globalPluginManifestCache.get(path, size, modNano, directoryName, pluginRoot, includePrompt)
	}
	if !hit {
		data, err := os.ReadFile(path)
		if err != nil {
			return Plugin{}, err
		}
		var meta manifest
		bodyBytes, err := frontmatter.ParseBytes(data, &meta)
		if err != nil {
			globalPluginManifestCache.delete(path)
			return Plugin{}, fmt.Errorf("plugin %q: %w", directoryName, err)
		}
		if meta.SchemaVersion == 0 {
			meta.SchemaVersion = CurrentSchemaVersion
		}
		if meta.SchemaVersion != CurrentSchemaVersion {
			globalPluginManifestCache.delete(path)
			return Plugin{}, fmt.Errorf("plugin %q: unsupported schema version %d", directoryName, meta.SchemaVersion)
		}
		if meta.Name == "" {
			meta.Name = directoryName
		}
		if meta.Name != directoryName || !validPluginName.MatchString(meta.Name) {
			globalPluginManifestCache.delete(path)
			return Plugin{}, fmt.Errorf("plugin directory %q does not match manifest name %q", directoryName, meta.Name)
		}
		servers, err := resolveMCPServers(pluginRoot, meta.MCPServers)
		if err != nil {
			globalPluginManifestCache.delete(path)
			return Plugin{}, fmt.Errorf("plugin %q: %w", directoryName, err)
		}
		description := strings.TrimSpace(meta.Description)
		if description == "" {
			description = firstHeadingBytes(bodyBytes, directoryName)
		} else {
			description = strings.Clone(description)
		}
		var prompt string
		if includePrompt {
			trimmed := bytes.TrimSpace(bodyBytes)
			if len(trimmed) > 0 {
				prompt = string(trimmed)
			}
		}
		parsed = cachedPluginManifest{
			size:          size,
			modTimeNano:   modNano,
			directoryName: directoryName,
			pluginRoot:    pluginRoot,
			schemaVersion: meta.SchemaVersion,
			name:          meta.Name,
			description:   description,
			include:       append([]string(nil), meta.Include...),
			exclude:       append([]string(nil), meta.Exclude...),
			prompt:        prompt,
			promptLoaded:  includePrompt,
			mcpServers:    servers,
		}
		if !info.IsDir() && int64(len(data)) == size {
			globalPluginManifestCache.put(path, parsed)
		}
	}
	var skills []skill.Skill
	if includePrompt {
		skills, err = skill.LoadPluginDir(pluginRoot)
	} else {
		skills, err = skill.LoadPluginDirMetadata(pluginRoot)
	}
	if err != nil {
		return Plugin{}, fmt.Errorf("plugin %q skills: %w", directoryName, err)
	}
	return parsed.toPlugin(path, skills, includePrompt), nil
}

func readPluginPrompt(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	bodyBytes, err := frontmatter.ParseBytes(data, nil)
	if err != nil {
		return "", err
	}
	trimmed := bytes.TrimSpace(bodyBytes)
	if len(trimmed) == 0 {
		return "", nil
	}
	return string(trimmed), nil
}

func resolveMCPServers(root string, servers []MCPServer) ([]MCPServer, error) {
	result := make([]MCPServer, 0, len(servers))
	seen := make(map[string]struct{})
	for _, server := range servers {
		server.Name = strings.TrimSpace(server.Name)
		if !validPluginName.MatchString(server.Name) {
			return nil, fmt.Errorf("invalid MCP server name %q", server.Name)
		}
		if _, exists := seen[server.Name]; exists {
			return nil, fmt.Errorf("duplicate MCP server %q", server.Name)
		}
		seen[server.Name] = struct{}{}
		var err error
		server.Command, err = resolveManifestPath(root, server.Command)
		if err != nil {
			return nil, err
		}
		for i, arg := range server.Args {
			server.Args[i], err = resolveManifestPath(root, arg)
			if err != nil {
				return nil, err
			}
		}
		result = append(result, server)
	}
	return result, nil
}

func resolveManifestPath(root, value string) (string, error) {
	if !strings.HasPrefix(value, "./") &&
		!strings.HasPrefix(value, ".\\") &&
		!strings.HasPrefix(value, "../") &&
		!strings.HasPrefix(value, "..\\") {
		return value, nil
	}
	value = strings.ReplaceAll(value, "\\", string(filepath.Separator))
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	target, err := filepath.Abs(filepath.Join(rootAbs, filepath.Clean(value)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootAbs, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("manifest path %q escapes plugin root", value)
	}
	return target, nil
}

func firstHeadingBytes(body []byte, fallback string) string {
	rest := body
	for len(rest) > 0 {
		var raw []byte
		if idx := bytes.IndexByte(rest, '\n'); idx >= 0 {
			raw = rest[:idx]
			rest = rest[idx+1:]
		} else {
			raw = rest
			rest = nil
		}
		line := bytes.TrimSpace(bytes.TrimLeft(bytes.TrimSpace(raw), "#"))
		if len(line) > 0 {
			return string(line)
		}
	}
	return fallback
}
