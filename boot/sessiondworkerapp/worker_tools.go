package sessiondworkerapp

import (
	"os"
	"path/filepath"
	"time"

	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	scheduletool "github.com/RedHuang-0622/seelex/backend/tool/schedule"
	"github.com/RedHuang-0622/seelex/backend/tool/search"
	"github.com/RedHuang-0622/seelex/backend/tool/websearch"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/internal/bootseed"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// registerWebSearchTool 为 WorkerAgent / 工程会话宿主注册 web_search（Q3：Dot 剔除，WorkerAgent 保留）。
// 该能力于 M4-2 从 boot/sessiondapp 下沉到工程入口（2026-12-11 归位本包），使 dot-sessiond
// 闭包完全不含 backend/tool/search 与 backend/tool/websearch。
func registerWebSearchTool(r *assemble.Runtime, _ string, table shared.RoleAssembly) {
	if r == nil || !table.RegisterProductTools {
		return
	}
	limits := limit.DefaultLimits()
	_, _, _, _, _, searchTimeout := limits.Durations()
	search.ApplyLimits(int(searchTimeout / time.Second))
	websearch.RegisterWithOptions(r, startup.EnsureConfigFile(bootseed.SearchEngineConfigName, bootseed.SearchEngineConfigPack()), websearch.Options{
		APIKeyFallback: func(vendor string) string {
			if vendor == "deepseek" {
				return startup.DeepSeekSearchKey()
			}
			return ""
		},
	})
}

// registerScheduledTaskTools 为工程会话宿主注册 scheduled_task_board 与 scheduled_task_manage。
func registerScheduledTaskTools(r *assemble.Runtime, _ string, table shared.RoleAssembly) {
	if r == nil || !table.RegisterScheduledTaskTools {
		return
	}
	scheduletool.RegisterScheduledTaskTools(r, r)
}

var _ scheduletool.Port = (*assemble.Runtime)(nil)

// registerAgentProfileTools 为工程会话宿主注册 Agent Profile 目录与 agent_* 工具面。
func registerAgentProfileTools(r *assemble.Runtime, storePath string, table shared.RoleAssembly) {
	if r == nil || !table.RegisterAgentProfileTools {
		return
	}
	if profiles, err := agentprofile.NewRegistry(resolveBuiltinAgentsDir(), filepath.Join(storePath, "..", "agents"), ""); err == nil {
		r.SetAgentProfileRegistry(profiles)
		agentprofile.RegisterTools(r, profiles)
		r.SetMainAgentOverlay(agentprofile.MainAgentOverlay(profiles))
	}
}

func resolveBuiltinAgentsDir() string {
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
