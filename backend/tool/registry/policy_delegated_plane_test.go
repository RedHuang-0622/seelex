package registry

// policy_delegated_plane_test.go —— 能力面权限（I3）的回归：切换工具只对主代理面可见，
// 被委派执行面结构性看不到。设计文档见
// docs/2026-12-19-system-prompt-handoff-plugin-switch/plan.md（缺陷 D2，里程碑 M3）。
//
// D2 的形状：`sceneScopeExcludedTool` 只对**进程内子代理**（SceneScope）隐藏切换工具；
// 跨进程子会话（角色回合 / teammate 回合）的 ctx 带的是 `WithDelegatedExecution` 的
// 派工单，没有 SceneScope，于是 `general-purpose`（plugins=[default]）、`mbd-studio`
// 系角色的子会话仍看得到 `switch_plugin`，父无上限时调用成功并翻了进程全局激活。
// 插件 include 兜不住它：`default` 这类不写 include 的插件本就不收窄工具面。

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// capabilitySwitchToolNames 是「改变能力面本身」的两个切换工具名（2026-12-20
// 用户裁决：skill_activate 对委派面可见且可调用，只按角色装配插件范围查找，不再
// 属于被委派面隐藏集）。用例不读 capabilitySwitchTool 来生成期望值——那样用例
// 只会跟实现一起漂。
var capabilitySwitchToolNames = []string{"switch_plugin", "switch_mode"}

// delegatedSkillActivateTool 是委派面必须保留的技能激活入口。
const delegatedSkillActivateTool = "skill_activate"

// delegatedPlaneCase 是一种跨进程派工单形态（角色 × 派工口径 × 父上限）。
type delegatedPlaneCase struct {
	name string
	ctx  context.Context
}

// delegatedPlaneContexts 列出跨进程子会话的三种派工单。父上限一格覆盖"无 / confirm /
// full"：隐藏切换工具是结构性的，不看父有多宽。
func delegatedPlaneContexts() []delegatedPlaneCase {
	return []delegatedPlaneCase{
		{"general-purpose 无父上限", WithDelegatedExecution(context.Background(), "general-purpose", "readwrite", "")},
		{"hardware-cad 父 confirm", WithDelegatedExecution(context.Background(), "hardware-cad", "readwrite", "confirm")},
		{"继承宿主档 父 full", WithDelegatedExecution(context.Background(), "x", "readwrite", "full")},
	}
}

// capabilitySwitchProbeTools 是每个用例共用的输入：三个切换工具 + 两个干活工具。
func capabilitySwitchProbeTools() []types.Tool {
	return []types.Tool{
		planTool("switch_plugin"), planTool("switch_mode"), planTool("skill_activate"),
		planTool("read_file"), planTool("bash"),
	}
}

// TestPolicyDelegatedPlaneHidesCapabilitySwitchTools 钉住 I3 + 2026-12-20 裁决：
// 被委派执行面看不到 switch_plugin / switch_mode，但 skill_activate 可见且可调用
// （激活范围由角色装配插件集合约束），干活工具照常可见。PolicyDeps 全空
// （ToolFace / PluginFace / PluginFilter 都是 nil）= 权限层与插件层都不收窄——正是
// "靠 include 兜不住"的那个形态：`default` 不写 include，切换工具仍必须在这里被藏掉。
func TestPolicyDelegatedPlaneHidesCapabilitySwitchTools(t *testing.T) {
	policy := NewPolicy(PolicyDeps{})
	for _, tc := range delegatedPlaneContexts() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := names(policy.Filter(tc.ctx, capabilitySwitchProbeTools()))
			for _, hidden := range capabilitySwitchToolNames {
				if faceHasName(got, hidden) {
					t.Fatalf("被委派面看得到 %q：visible = %v", hidden, got)
				}
			}
			for _, kept := range []string{delegatedSkillActivateTool, "read_file", "bash"} {
				if !faceHasName(got, kept) {
					t.Fatalf("被委派面必须保留 %q：visible = %v", kept, got)
				}
			}
			if len(got) != 3 || got[0] != delegatedSkillActivateTool || got[1] != "read_file" || got[2] != "bash" {
				t.Fatalf("被委派面可见工具 = %v, want [skill_activate read_file bash]", got)
			}
		})
	}
}

// TestPolicyRootPlaneKeepsCapabilitySwitchTools 是阴性对照：主代理面（有人可问的 root，
// ctx 上既无派工单也无子代理作用域）三个切换工具全部可见。用户裁决（2026-12-19）是
// "子代理不能切、main agent 可自切、可切回"，不是"谁都不能切"。
func TestPolicyRootPlaneKeepsCapabilitySwitchTools(t *testing.T) {
	policy := NewPolicy(PolicyDeps{})
	got := names(policy.Filter(context.Background(), capabilitySwitchProbeTools()))
	want := []string{"switch_plugin", "switch_mode", "skill_activate", "read_file", "bash"}
	if len(got) != len(want) {
		t.Fatalf("主代理面可见工具 = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("主代理面可见工具 = %v, want %v", got, want)
		}
	}
}

// TestDelegatedPlanesAgreeOnCapabilitySwitchTools 钉住跨实现一致性（同一份输入跑两遍）：
// 进程内子代理（SceneScope）与跨进程委派面（派工单 ctx）对 switch 工具、skill_activate
// 与干活工具必须给出同一判决。D2 的成因正是这两条路各判各的——SceneScope 那条藏了，
// 派工单那条漏了；2026-12-20 后两条路都放行 skill_activate 但继续隐藏 switch_*。
func TestDelegatedPlanesAgreeOnCapabilitySwitchTools(t *testing.T) {
	policy := NewPolicy(PolicyDeps{})
	inProcess := dto.WithSceneScope(context.Background(), dto.SceneScope{SceneID: "s1", Role: dto.RoleSubAgent})
	inProcessVisible := names(policy.Filter(inProcess, capabilitySwitchProbeTools()))
	for _, tc := range delegatedPlaneContexts() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			delegatedVisible := names(policy.Filter(tc.ctx, capabilitySwitchProbeTools()))
			for _, name := range capabilitySwitchToolNames {
				inProcessGot, delegatedGot := faceHasName(inProcessVisible, name), faceHasName(delegatedVisible, name)
				if inProcessGot != delegatedGot {
					t.Fatalf("%q 两个被委派面判决不一致：进程内子代理可见=%v，跨进程委派面可见=%v",
						name, inProcessGot, delegatedGot)
				}
				if delegatedGot {
					t.Fatalf("%q 对被委派面必须不可见：visible = %v", name, delegatedVisible)
				}
			}
			// skill_activate 与干活工具两边都必须可见（否则上面的"一致"可能是两个空集相等）。
			for _, name := range []string{delegatedSkillActivateTool, "read_file", "bash"} {
				if !faceHasName(inProcessVisible, name) || !faceHasName(delegatedVisible, name) {
					t.Fatalf("工具 %q 必须对两个被委派面都可见：进程内=%v，跨进程=%v",
						name, inProcessVisible, delegatedVisible)
				}
			}
		})
	}
}
