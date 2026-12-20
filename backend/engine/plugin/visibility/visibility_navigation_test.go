package visibility

import (
	"testing"

	"github.com/RedHuang-0622/Seele/types"
)

// visibility_navigation_test.go —— 导航工具不被 include 吞掉。设计文档见
// docs/2026-12-19-system-prompt-handoff-plugin-switch/plan.md（缺陷 D3，里程碑 M3）。
//
// D3 的形状：include 卡所有原生工具；领域插件的 include 没列切换工具，于是主代理
// switch_plugin("academic-writing") 之后工具面只剩 include 里那几个，切不回去——
// 模型看不到 switch_plugin，猜名字去调也会在派发侧被同一策略判成 ErrToolNotVisible
// （单向门）。include 收窄的是「干活」的工具面；切回去的导航工具必须留着。
// `plugins/` 是 git-ignored 数据，只能在代码层修。

// navigationToolNames 是切回去的两个导航工具名。用例不读 navigationTool 来生成
// 期望值——那样用例只会跟实现一起漂。
var navigationToolNames = []string{"switch_plugin", "switch_mode"}

// academicWritingDef 是复现 D3 的最小插件定义：include 只列干活工具，没列切换工具。
func academicWritingDef() Def {
	return Def{Name: "academic-writing", Include: []string{"read_file", "write_file"}}
}

// academicWritingSurface 是主代理切进 academic-writing 之后的候选工具面。
func academicWritingSurface() []types.Tool {
	return faceTestTools("read_file", "write_file", "bash", "switch_plugin", "switch_mode", "plugins_list")
}

// TestFilterKeepsNavigationToolsOutsideInclude 钉住 I3 的后半句：include 只收窄「干活」
// 的工具面，不被 include 列到的 switch_plugin / switch_mode 必须留下（否则切进去就
// 切不回来）；include 之外的干活工具（bash、plugins_list）照常被挡。
func TestFilterKeepsNavigationToolsOutsideInclude(t *testing.T) {
	def := academicWritingDef()
	manager := NewManager()
	if err := manager.Define(def.Name, def.Description, def.Include, def.Exclude); err != nil {
		t.Fatal(err)
	}
	if err := manager.Activate(def.Name); err != nil {
		t.Fatal(err)
	}
	got := faceTestNames(manager.Filter(academicWritingSurface()))
	want := []string{"read_file", "write_file", "switch_plugin", "switch_mode"}
	if !faceTestSameNames(got, want) {
		t.Fatalf("visible = %v, want %v（include 不吞导航工具）", got, want)
	}
}

// TestExcludeStillVetoesNavigationTools 钉住另一半：导航工具只是不被 include 吞，
// exclude 仍是硬否决——要锁死工具面（含不让人切走）的插件用 exclude 显式否决。
// 全局激活态（Filter）与装配集合口径（VisibleName）同解。
func TestExcludeStillVetoesNavigationTools(t *testing.T) {
	def := Def{Name: "locked", Include: []string{"read_file"}, Exclude: []string{"switch_*"}}
	manager := NewManager()
	if err := manager.Define(def.Name, def.Description, def.Include, def.Exclude); err != nil {
		t.Fatal(err)
	}
	if err := manager.Activate(def.Name); err != nil {
		t.Fatal(err)
	}
	got := faceTestNames(manager.Filter(faceTestTools("read_file", "switch_plugin", "switch_mode")))
	if !faceTestSameNames(got, []string{"read_file"}) {
		t.Fatalf("exclude 必须硬否决导航工具：visible = %v, want [read_file]", got)
	}
	for _, name := range navigationToolNames {
		if VisibleName([]Def{def}, name) {
			t.Fatalf("装配集合口径也必须否决 %q（exclude: [switch_*]）", name)
		}
	}
}

// TestFaceAndFilterAgreeOnNavigationTools 钉住跨实现一致性（同一份输入跑两遍）：
// 同一份 Def，Face（按会话装配集合，读 VisibleName）与 Filter（全局激活态）给出的
// 工具名集合必须相等——单元素集合与 Filter 完全同解，否则读数与运行面对不上。
func TestFaceAndFilterAgreeOnNavigationTools(t *testing.T) {
	def := academicWritingDef()
	manager := NewManager()
	if err := manager.Define(def.Name, def.Description, def.Include, def.Exclude); err != nil {
		t.Fatal(err)
	}
	if err := manager.Activate(def.Name); err != nil {
		t.Fatal(err)
	}
	all := academicWritingSurface()
	face := faceTestNames(Face([]Def{def}, all))
	filter := faceTestNames(manager.Filter(all))
	if !faceTestSameNames(face, filter) {
		t.Fatalf("Face 与 Filter 必须同解：Face = %v, Filter = %v", face, filter)
	}
	// 前提自检：两个导航工具确实留在面里（否则上面的相等是空集对空集）。
	for _, name := range navigationToolNames {
		if !faceTestHasName(filter, name) {
			t.Fatalf("切进 academic-writing 后 %q 不可见（单向门）：visible = %v", name, filter)
		}
	}
}

// TestSkillActivateIsCapabilitySurfaceButExcludeVetoes 钉住语义变更（D7）：
// skill_activate 与导航工具同属主代理能力面，include 不再收走它（11/11 插件主代理
// 可见）；exclude 仍是硬否决。委派执行面对它的隐藏由 backend/tool/registry/policy.go
// 单独负责（policy_delegated_plane_test.go 回归），这里不放宽。
func TestSkillActivateIsCapabilitySurfaceButExcludeVetoes(t *testing.T) {
	if !VisibleName([]Def{academicWritingDef()}, "skill_activate") {
		t.Fatal("skill_activate 属主代理能力面：include 没列它也必须可见")
	}
	manager := NewManager()
	def := academicWritingDef()
	if err := manager.Define(def.Name, def.Description, def.Include, def.Exclude); err != nil {
		t.Fatal(err)
	}
	if err := manager.Activate(def.Name); err != nil {
		t.Fatal(err)
	}
	visible := faceTestNames(manager.Filter(faceTestTools("skill_activate", "read_file", "plugins_list")))
	if !faceTestHasName(visible, "skill_activate") {
		t.Fatalf("主代理面 include 不应隐藏 skill_activate：%v", visible)
	}

	vetoed := Def{Name: "locked", Include: []string{"read_file"}, Exclude: []string{"skill_*"}}
	if VisibleName([]Def{vetoed}, "skill_activate") {
		t.Fatal("exclude 必须硬否决能力面工具 skill_activate")
	}
	manager = NewManager()
	if err := manager.Define(vetoed.Name, vetoed.Description, vetoed.Include, vetoed.Exclude); err != nil {
		t.Fatal(err)
	}
	if err := manager.Activate(vetoed.Name); err != nil {
		t.Fatal(err)
	}
	if got := faceTestNames(manager.Filter(faceTestTools("read_file", "skill_activate"))); !faceTestSameNames(got, []string{"read_file"}) {
		t.Fatalf("exclude 必须硬否决 skill_activate：visible = %v", got)
	}
}

// faceTestHasName 报告工具名清单里是否有这个名字。
func faceTestHasName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}
