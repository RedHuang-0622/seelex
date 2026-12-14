package agentprofile

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

const (
	AgentListToolName   = "agent_list"
	AgentGetToolName    = "agent_get"
	AgentCreateToolName = "agent_create"
	AgentUpdateToolName = "agent_update"
	AgentDeleteToolName = "agent_delete"
)

// ToolHandler matches the runtime tool registration callback signature.
type ToolHandler func(ctx context.Context, argsJSON string) (string, error)

// ToolRegistrar is the narrow registration port satisfied by assemble.Runtime.
type ToolRegistrar interface {
	RegisterTool(name, description string, schema map[string]interface{}, handler func(context.Context, string) (string, error))
}

// agentListItem 是 agent_list 的精简摘要：仅返回标识、展示名称与装配的 plugins，
// 完整提示词与参数通过 agent_get(id) 按需读取，避免列表输出撑爆上下文。
type agentListItem struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Plugins []string `json:"plugins,omitempty"`
}

// RegisterTools registers the five agent_manage catalog tools against reg.
func RegisterTools(registrar ToolRegistrar, registry *Registry) {
	if registrar == nil || registry == nil {
		return
	}
	registrar.RegisterTool(AgentListToolName, "List available Agent Profiles (compact: id, name, plugins). Use agent_get(id) for full details.", map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{},
	}, func(context.Context, string) (string, error) {
		profiles := registry.List()
		items := make([]agentListItem, 0, len(profiles))
		for _, p := range profiles {
			items = append(items, agentListItem{
				ID:      p.ID,
				Name:    p.Name,
				Plugins: p.Plugins,
			})
		}
		raw, err := json.Marshal(items)
		return string(raw), err
	})

	registrar.RegisterTool(AgentGetToolName, "Get full details of one Agent Profile by id.", map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id": map[string]interface{}{"type": "string"},
		},
		"required": []string{"id"},
	}, func(_ context.Context, argsJSON string) (string, error) {
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &in); err != nil {
			return "", fmt.Errorf("agent_get: %w", err)
		}
		p, ok := registry.Get(in.ID)
		if !ok {
			return "", fmt.Errorf("%w: %q", ErrProfileNotFound, in.ID)
		}
		raw, err := json.Marshal(p)
		return string(raw), err
	})

	registrar.RegisterTool(AgentCreateToolName, "Create a new user Agent Profile.", map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":            map[string]interface{}{"type": "string"},
			"name":          map[string]interface{}{"type": "string"},
			"domain":        map[string]interface{}{"type": "string"},
			"description":   map[string]interface{}{"type": "string"},
			"system_prompt": map[string]interface{}{"type": "string"},
			"plugins":       map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"tools_policy":  map[string]interface{}{"type": "string"},
		},
		"required": []string{"id"},
	}, func(_ context.Context, argsJSON string) (string, error) {
		var in dto.AgentProfile
		if err := json.Unmarshal([]byte(argsJSON), &in); err != nil {
			return "", fmt.Errorf("agent_create: %w", err)
		}
		created, err := registry.Create(in)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(created)
		return string(raw), err
	})

	registrar.RegisterTool(AgentUpdateToolName, "Update an existing Agent Profile.", map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":            map[string]interface{}{"type": "string"},
			"name":          map[string]interface{}{"type": "string"},
			"domain":        map[string]interface{}{"type": "string"},
			"description":   map[string]interface{}{"type": "string"},
			"system_prompt": map[string]interface{}{"type": "string"},
			"plugins":       map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"tools_policy":  map[string]interface{}{"type": "string"},
		},
		"required": []string{"id"},
	}, func(_ context.Context, argsJSON string) (string, error) {
		var in dto.AgentProfile
		if err := json.Unmarshal([]byte(argsJSON), &in); err != nil {
			return "", fmt.Errorf("agent_update: %w", err)
		}
		updated, err := registry.Update(in)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(updated)
		return string(raw), err
	})

	registrar.RegisterTool(AgentDeleteToolName, "Delete a user Agent Profile (builtin profiles cannot be deleted).", map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id": map[string]interface{}{"type": "string"},
		},
		"required": []string{"id"},
	}, func(_ context.Context, argsJSON string) (string, error) {
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &in); err != nil {
			return "", fmt.Errorf("agent_delete: %w", err)
		}
		if err := registry.Delete(in.ID); err != nil {
			return "", err
		}
		return `{"deleted":true}`, nil
	})
}
