package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sessiond_binary_boundary_test.go —— sessiond / dot-sessiond 两个二进制的边界门禁（2026-12-04）。
//
// 四条硬约束（CI 的 `go test ./...` 会跑，因此不需要额外接线）：
//
//  1. **测试文件不参与构建**：`go build` 按 `_test.go` 后缀排除测试文件是工具链的**隐式**行为，
//     本文件把它钉成**显式**判据——两个二进制的依赖闭包里不得出现任何测试专用包
//     （`testing`、`internal/pluginstest`、`internal/testutil`、`application/hub/{server,settings}`、
//     `application/hub/units/*`、根 `boot`）。有人把测试支撑代码搬进生产文件、或让生产文件
//     import 测试专用包时，这里立刻红。
//  2. **生产文件不得 import 测试专用包**：判据落在 `boot/sessiondapp` 的 `.Imports`（不含测试）
//     这条边上，报错能直接点名是哪个 import；并带反孤立检查——名单条目必须仍然只被测试文件
//     import，否则要求删条目（不留死规则）。
//  3. **二进制依赖闭包只许收缩**：两个二进制的 Seelex 闭包 ⊆ testdata allowlist；条目数有上限
//     常量，删依赖时必须同步删条目（陈旧条目同样报错）。
//     2026-12-17 记录：`backend/tool/io/attachment` 已整包并入 `backend/tool/io/media`
//     （后者本就在 allowlist 内），故本文件与 allowlist 都**没有**新增条目；代价是两包合一，
//     理由（`runtime_port.go` 是唯一消费方、登记就要抬 165/162/170 三个上限）写在
//     `backend/tool/io/media/README.md` 的 attachment.go 一节。
//  4. **退役 API / 死声明的调用点不许增长**：已宣告退役的符号与两个 unused 声明各自钉住当前
//     出现次数，只许下降（归零里程碑写在每条台账里）。
//
// 已知且**不在**本文件判据里的一条（2026-12-04 实测）：`net/http/httptest` 出现在两个二进制的
// 闭包里，唯一引入者是第三方 `github.com/mark3labs/mcp-go/server@v0.54.0`（它的生产代码 import
// 了 httptest）。这不是本仓库代码，不能用门禁要求删除——只能升级/替换依赖时一并解决。
//
// 与既有门禁的分工（不重复实现）：`go list` 助手、仓库根、字符串集合全部复用
// facade_boundary_test.go / governance_test.go 的那一份；根 `store` 的 import 棘轮仍由
// TestStoreDDDM10FacadeGate 单独钉，本文件不碰。

const (
	sessiondBinary      = "./infra/sessiond"
	dotSessiondBinary   = "./infra/dot-sessiond"
	sessiondAssemblyPkg = "./boot/sessiondapp"
	// sessiondClosureMax 是两个二进制 Seelex 依赖并集的上限。
	//
	// 演进账（只许收缩，不许为了转绿放宽）：
	//   - 2026-12-06 角色拆分后实测 180 / 176 / 174（并集 / sessiond / dot-sessiond）；
	//   - 2026-12-10 状态点批次 486be70c 曾把 `store/sessionstatus` 登记进闭包（+1）；
	//   - 2026-12-11 F4 走完删除里程碑（状态事实账本归 hub 唯一装配），条目与上限已降回
	//     180 / 176 / 174；
	//   - 2026-12-11 本批（Dot/工程工具归位）新增两个**单二进制专用组合根包**
	//     `boot/dotsessiondapp`（dot-sessiond 专属，并集 +1）与 `boot/sessiondworkerapp`
	//     （sessiond 专属，并集 +1）。这是**结构性 +1**：Dot/工程专属实现从 infra 薄层
	//     搬进对应产品的 boot 组合根，infra 才能回到"只解析/装配/Run"；不是为让某条
	//     门禁转绿而放宽上限。后续若两个单二进制组合根与 `boot/sessiondapp` 共享面继续
	//     合并/收敛，应随包合并再下调这三条上限。
	//   - 2026-12-12 B2-1「指针核下沉」经用户裁决授权：会话指针核（`Pointer`、词表、
	//     `Normalize*`、`FoldPointers`、唯一判定链 `AuthorizePointerOp`）从 `store/dot` 原样
	//     拆成独立机制包 `store/pointer`，dot-sessiond 与并集闭包各 +1（175→176、182→183；
	//     sessiond 不含 `store/dot`，保持 177）。这是**结构性 +1**：板侧 `boot/hubapp` 必须
	//     直接引用判定链且不许留转发层，指针核不能再留在 `store/dot` 里；不是为让某条
	//     门禁转绿而放宽上限。只此一次，不得顺手动别的上限或别的条目。
	//   - 2026-12-13 B10a「删除旧子代理工具、fork 编排与派发端口」：`backend/tool/fork`
	//     与 `application/workstream` 整包删除，并集 184→182、sessiond 179→177、
	//     dot-sessiond 177→175。只收缩，未新增任何条目。
	//   - 2026-12-13 B10b「删除旧子代理/teamwork 执行面」：随着旧执行面、派发器与
	//     相关支撑包退场，并集 182→172、sessiond 177→167、dot-sessiond 175→165。
	//     只收缩，未新增任何条目。
	//   - 2026-12-12 B5「下级会话常驻」经用户授权（按建议推进）：会话宿主首次启动要把
	//     自己的溯源写进档案、派发后往自己的拓扑表追加指针，因此 `boot/sessiondapp` 引入
	//     `store/sessiontopology`（并 `store/pointer` 随之进入 sessiond 闭包）。
	//     sessiond 177→179（+2：sessiontopology + pointer）、dot-sessiond 176→177（+1：
	//     sessiontopology；dot 侧早已含 pointer）、并集 183→184。这是**结构性 +N**：
	//     单写者要求这两侧由各自进程写盘，hub 不代写；不是为让门禁转绿。
	//   - 2026-12-13 B10d「删除 store/teamwork 与 teamworkboard」：删除
	//     `store/teamwork` 与 `application/execution/board/teamworkboard`，并集
	//     172→170、sessiond 167→165、dot-sessiond 165→163。只收缩，未新增条目。
	//   - 2026-12-13 B10e「清理 store/workunit 与 backend/workunit 旧执行面/记录存储」：
	//     摘除 `boot/sessiondapp` 对 `store/workunit` 的死引用，`store/workunit` 退出
	//     双二进制闭包，并集 170→169、sessiond 165→164、dot-sessiond 163→162。只收缩。
	//   - 2026-12-15 Browser Use 工程工具接入：`boot/sessiondworkerapp` 注册原生 CDP
	//     `backend/tool/browser`（仅工程会话宿主 `sessiond`，`dot-sessiond` 不链接），
	//     结构性 +1：并集 169→170、sessiond 164→165、dot-sessiond 保持 162。
	sessiondClosureMax          = 170
	sessiondBinaryClosureMax    = 165
	dotSessiondBinaryClosureMax = 162
)

// sessiondTestOnlyPackages 是**只许出现在测试编译单元里**的包（2026-12-04 实测：
// 它们都在 boot/sessiondapp 的测试 import 里，且都不在两个二进制的闭包里）。
var sessiondTestOnlyPackages = []string{
	"testing",
	"github.com/RedHuang-0622/seelex/internal/pluginstest",
	"github.com/RedHuang-0622/seelex/internal/testutil",
	"github.com/RedHuang-0622/seelex/boot",
}

// sessiondRetiredSymbolCaps 是退役符号 / 死声明的**出现次数台账**（只许下降）。
//
// 计数口径：boot/sessiondapp 的**生产** .go 文件里的字面出现次数（含注释，因此上限略高于
// staticcheck 的命中数）。每条写清"为什么它该消失"与归零里程碑。
var sessiondRetiredSymbolCaps = []struct {
	marker string
	cap    int
	why    string
}{
	{
		marker: "workunit.KindTeammate",
		cap:    0,
		why: "上游已宣告 legacy decode-only compatibility constant; removed in M8；" +
			"B10e 已在 boot/sessiondapp 归零并从 backend/workunit 删除该常量，上限钉死 0",
	},
	{
		marker: "MissingBit",
		cap:    1,
		why: "权限 v1 的 PermissionConfig 字段，上游注释写明保留到 v1.0.0、之后随旧模型一并移除；" +
			"本仓库权限体系已整体换成 v2（CHANGELOG 2026-11-22），这处兼容读取应随之删除",
	},
}

// TestSessiondBinariesExcludeTestOnlyPackages 钉判据 1：测试文件与测试支撑代码不得进生产二进制。
func TestSessiondBinariesExcludeTestOnlyPackages(t *testing.T) {
	deny := stringSet(sessiondTestOnlyPackages)
	for _, binary := range []string{sessiondBinary, dotSessiondBinary} {
		for _, dependency := range goListDependencies(t, binary) {
			if _, forbidden := deny[dependency]; forbidden {
				t.Errorf("%s 的依赖闭包出现测试专用包 %s：测试文件或测试支撑代码进了生产二进制"+
					"（要么把这段代码挪回 _test.go，要么从 sessiondTestOnlyPackages 删掉这条并说明理由）",
					binary, dependency)
			}
		}
	}
}

// TestSessiondProductionFilesDoNotImportTestOnlyPackages 钉判据 2：判据落在生产文件的 import 边上，
// 并带反孤立检查（名单条目必须仍然只被测试文件 import）。
func TestSessiondProductionFilesDoNotImportTestOnlyPackages(t *testing.T) {
	deny := stringSet(sessiondTestOnlyPackages)
	for _, imported := range goListDirectImports(t, sessiondAssemblyPkg) {
		if _, forbidden := deny[imported]; forbidden {
			t.Errorf("%s 的**生产**文件 import 了测试专用包 %s：测试支撑代码必须留在 _test.go 里",
				sessiondAssemblyPkg, imported)
		}
	}

	// 反孤立：名单里的每个包必须仍然出现在测试 import 里。它一旦变成生产依赖，上面两条会先红；
	// 那时应当把条目从名单删掉并说明理由，而不是留一条永远不再触发的死规则。
	//
	// 这里不用 goListTestImports：它的模板把 XTestImports 连在一起（没有分隔符），多出一个外部
	// 测试包时路径会被拼坏；本条需要逐行精确比较，所以直接用 runGoList 自带换行模板。
	testImports := stringSet(runGoList(t, "list", "-f",
		"{{range .TestImports}}{{.}}\n{{end}}{{range .XTestImports}}{{.}}\n{{end}}", sessiondAssemblyPkg))
	for _, name := range sessiondTestOnlyPackages {
		if _, ok := testImports[name]; !ok {
			t.Errorf("测试专用包名单含陈旧条目 %s：它已不在 %s 的测试 import 里，请从名单删除",
				name, sessiondAssemblyPkg)
		}
	}
}

// TestSessiondBinaryClosureRatchet 钉判据 3：两个二进制的 Seelex 依赖闭包只许收缩。
func TestSessiondBinaryClosureRatchet(t *testing.T) {
	path := filepath.Join(repoRoot(), "e2e", "testdata", "sessiond_binary_closure_allowlist.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	var manifest struct {
		Count    int      `json:"count"`
		Packages []string `json:"packages"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	if manifest.Count != len(manifest.Packages) {
		t.Errorf("allowlist count=%d，但条目数=%d（重复条目不计数）", manifest.Count, len(manifest.Packages))
	}
	if len(manifest.Packages) > sessiondClosureMax {
		t.Errorf("allowlist 有 %d 条，超过上限 %d：这张表只许收缩——删依赖时把条目与上限一起下调",
			len(manifest.Packages), sessiondClosureMax)
	}

	allowed := stringSet(manifest.Packages)
	actual := make(map[string]struct{}, len(manifest.Packages))
	perBinaryMax := map[string]int{
		sessiondBinary:    sessiondBinaryClosureMax,
		dotSessiondBinary: dotSessiondBinaryClosureMax,
	}
	for _, binary := range []string{sessiondBinary, dotSessiondBinary} {
		count := 0
		for _, dependency := range goListDependencies(t, binary) {
			if !strings.HasPrefix(dependency, seelexModulePrefix) {
				continue
			}
			count++
			actual[dependency] = struct{}{}
			if _, ok := allowed[dependency]; !ok {
				t.Errorf("%s 的依赖闭包新增了未登记的 Seelex 包 %s：要么改掉这条依赖，要么在 allowlist 里登记并说明理由（新增登记是例外，不是常态）",
					binary, dependency)
			}
		}
		if maxAllowed := perBinaryMax[binary]; count > maxAllowed {
			t.Errorf("%s Seelex 闭包包数 %d 超过单入口上限 %d（只许收缩）", binary, count, maxAllowed)
		}
	}
	for name := range allowed {
		if _, ok := actual[name]; !ok {
			t.Errorf("allowlist 含陈旧条目 %s：两个二进制都不再依赖它，请从 allowlist 删除", name)
		}
	}
}

// TestSessiondRetiredSymbolsDoNotGrow 钉判据 4：退役 API 与死声明的出现次数只许下降。
func TestSessiondRetiredSymbolsDoNotGrow(t *testing.T) {
	files := packageGoFiles(t, filepath.Join(repoRoot(), "boot", "sessiondapp"))
	for _, item := range sessiondRetiredSymbolCaps {
		total := 0
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("读取 %s: %v", file, err)
			}
			total += strings.Count(string(raw), item.marker)
		}
		if total > item.cap {
			t.Errorf("退役/死符号 %q 在 boot/sessiondapp 生产代码里出现 %d 次，超过台账上限 %d：%s",
				item.marker, total, item.cap, item.why)
		}
	}
}
