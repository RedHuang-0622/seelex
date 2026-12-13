// Package plugin loads and activates Seelex product plugins.
package plugin

import "github.com/RedHuang-0622/seelex/backend/engine/skill"

const CurrentSchemaVersion = 1

// MCPServer describes one framework MCP connection owned by a plugin.
type MCPServer struct {
	Name      string   `yaml:"name"`
	Transport string   `yaml:"transport"`
	Command   string   `yaml:"command"`
	Args      []string `yaml:"args"`
	Env       []string `yaml:"env"`
	URL       string   `yaml:"url"`
}

// Plugin is the parsed application-level plugin definition.
type Plugin struct {
	SchemaVersion int
	Name          string
	Description   string
	Include       []string
	Exclude       []string
	Prompt        string
	RootDir       string
	FilePath      string
	MCPServers    []MCPServer
	Skills        []skill.Skill

	// promptLazy marks a metadata-only catalog entry whose Markdown body should
	// be read on demand from FilePath when activated or queried via Manager.Current.
	promptLazy bool
	// contentSize and contentModTimeNano capture the file stat observed at load time
	// so reflect.DeepEqual (DiffState on reload) detects body-only edits.
	contentSize        int64
	contentModTimeNano int64
}

// LoadPrompt returns the plugin's Markdown prompt, loading it on demand from
// FilePath when the Plugin was loaded in metadata-only mode.
func (p Plugin) LoadPrompt() (string, error) {
	if !p.promptLazy || p.Prompt != "" || p.FilePath == "" {
		return p.Prompt, nil
	}
	return readPluginPrompt(p.FilePath)
}
