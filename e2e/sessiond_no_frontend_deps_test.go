package e2e

import (
	"strings"
	"testing"
)

// sessiond_no_frontend_deps_test.go —— sessiond / dot-sessiond 的「无前端实现、无驱动实现」硬门禁。
//
// 判据（只判**链接闭包里有没有**，不判运行期行为）：
//
//  1. **前端 / 驱动实现包根不得进闭包**：gui、tui、driver、headless、console、im 与
//     infra/{gui,tui,hub,supervisor,legacy-launcher,startup-launcher}（含各自子包）。
//  2. **自述为渲染 / 主题 / 图标 / 窗口系统的包不得进闭包**：包路径段或包文档把自己描述成前端实现。
//     「渲染」单独出现**不算**——markdown / prompt 渲染是后端能力（store/memory 的确定性渲染件、
//     store/board 的 BOARD.md rendering、backend/engine/context/seelectx/memory 的 PromptBlock 渲染），
//     必须同时出现前端上下文词（前端 / 界面 / 视图 / 窗口 / gui / frontend / ui）才算「自述为前端渲染」。
//  3. **视图 / 前端面向的共享包必须登记**：路径段里含 view 的包是共享读面，允许进闭包，但必须在
//     sessiondViewFacingRegistry 里写清用途与删除里程碑。清单是棘轮：条数有上限常量；条目已不在
//     闭包里（陈旧）同样报错；新增登记必须同时抬上限并写理由。含 view 但**不是**视图读面的段
//     （目前只有 review）登记在 sessiondViewFacingSegmentExemptions，同样带理由、带上限、陈旧即红。
//
// 为什么共享读面允许进闭包：sessiond 是**无窗口宿主**，但它仍然要把用户可见快照产出来交给
// hub → 板 → 前端（application/session/viewstate），也要用三类会话共用的 View/Chat/Recover 能力面
// （middle/view/sessionaccess）。删掉它们等于让门禁绿在「宿主不再产快照」上，那是回归不是边界。
//
// 与既有门禁的分工（不重复实现）：包路径集合复用 facade_boundary_test.go 的 goListDependencies /
// stringSet / seelexModulePrefix，仓库根复用 governance_test.go 的 repoRoot，两个二进制的常量复用
// sessiond_binary_boundary_test.go 的 sessiondBinary / dotSessiondBinary。本文件只新增一件既有助手
// 做不到的事：带**包文档**的 go list 读取（goListDependencyDocs）——runGoList 是按行切的，而包文档
// 本身可能跨行，所以用一个带分隔标记的模板把「包路径 + 文档」切成可解析的记录。
//
// 与 P1（sessiond 角色拆分）的关系：P1 拆包后，sessionaccess 这类「三类会话共用能力面」应当按角色
// 拆成窄端口，届时本文件的登记清单要同步下调（删条目 + 降 sessiondViewFacingRegistryMax）；门禁判据
// 本身不需要改。
//
// 已知边界（不掩盖）：本门禁按**包路径段 + 包文档自述**判「前端面向」，因此一个既不含 view、
// 文档也不自述为视图/渲染的新共享读面进闭包时，不会被自动要求登记——它只会落进
// sessiond_binary_boundary_test.go 的闭包棘轮（新增 Seelex 包必须登记）。这一条要靠 review 兜住。
// 2026-12-06 收口：原先漏掉的 application/execution/subagentview（subagent 详情 / 树投影读面）
// 已纳入强制登记口径——判据从「路径段精确等于 view/views/viewstate」改成「路径段含 view 子串」。

// sessiondFrontendImplementationRoots 是**前端实现 / 驱动实现**的包根（模块相对路径）。
// 命中口径：相对路径等于该根，或以「根 + /」开头。
var sessiondFrontendImplementationRoots = []string{
	"gui",
	"tui",
	"driver",
	"headless",
	"console",
	"im",
	"infra/gui",
	"infra/tui",
	"infra/hub",
	"infra/supervisor",
	"infra/legacy-launcher",
	"infra/startup-launcher",
}

// sessiondFrontendSelfDescribedSegments 是**自述为前端实现**的路径段（精确匹配，大小写不敏感）。
// 刻意不含裸 window：application/window 是**上下文窗口**（token window，实现落在
// kernel/contextcontrol），backend/limit/accountwindow 是账号上下文窗口，两者都与 UI 无关。
var sessiondFrontendSelfDescribedSegments = []string{
	"frontend",
	"ui",
	"theme",
	"themes",
	"icon",
	"icons",
	"renderer",
	"rendering",
	"widget",
	"widgets",
	"windowing",
	"windowsystem",
	"window-system",
}

// sessiondFrontendSelfDescribedDocPhrases 是**自述为前端实现**的包文档词（大小写不敏感；
// ASCII 词要求两侧不是字母数字，避免 icon 命中 iconography 之外的噪声、ui 命中 build）。
var sessiondFrontendSelfDescribedDocPhrases = []string{
	"主题",
	"图标",
	"窗口系统",
	"theme",
	"themes",
	"icon",
	"icons",
	"window system",
	"widget",
	"widgets",
}

// sessiondRenderingDocPhrases 是「渲染」词：单独出现是后端能力（markdown / prompt 渲染），不判违规；
// 只有与 sessiondFrontendContextMarkers 同时出现才算「自述为前端渲染」。
var sessiondRenderingDocPhrases = []string{
	"渲染",
	"rendering",
	"renderer",
}

// sessiondFrontendContextMarkers 是「前端上下文」词，只用于和渲染词做合取判断。
var sessiondFrontendContextMarkers = []string{
	"前端",
	"界面",
	"视图",
	"窗口",
	"gui",
	"frontend",
	"ui",
}

// sessiondViewFacingSegmentMarkers 是**必须登记**的视图面向路径段标记（子串匹配，大小写不敏感）：
// 命中即视为共享读面，必须在 sessiondViewFacingRegistry 里有条目（用途 + 删除里程碑）。
// 用子串而不是精确值，是为了不让 subagentview / teamworkview 这类复合段再无声漂移出去。
var sessiondViewFacingSegmentMarkers = []string{
	"view",
}

// sessiondViewFacingSegmentExemptionsMax 是豁免台账的条数上限（2026-12-06 实测 1 条）。
const sessiondViewFacingSegmentExemptionsMax = 1

// sessiondViewFacingSegmentExemption 是「路径段含 view 但不是视图读面」的豁免登记。
type sessiondViewFacingSegmentExemption struct {
	segment string
	why     string
}

// sessiondViewFacingSegmentExemptions 是豁免台账（只许收缩）：段必须仍在闭包里（陈旧即红），
// 必须写理由。
var sessiondViewFacingSegmentExemptions = []sessiondViewFacingSegmentExemption{
	{
		segment: "review",
		why: "application/review 与 backend/tool/review 是「文件审阅请求 / 请 GUI 在侧边资源管理器打开待审阅文件」" +
			"的应用与工具边界，不是视图读面",
	},
}

// sessiondRequiresViewFacingRegistration 报告相对路径是否属于必须登记的视图面向共享包，并返回命中的
// 路径段；命中豁免台账的段返回 false。纯函数，阴性对照直接调它。
func sessiondRequiresViewFacingRegistration(relativePath string) (string, bool) {
	exempt := make(map[string]struct{}, len(sessiondViewFacingSegmentExemptions))
	for _, entry := range sessiondViewFacingSegmentExemptions {
		exempt[strings.ToLower(entry.segment)] = struct{}{}
	}
	for _, segment := range strings.Split(relativePath, "/") {
		lower := strings.ToLower(segment)
		if _, ok := exempt[lower]; ok {
			continue
		}
		for _, marker := range sessiondViewFacingSegmentMarkers {
			if strings.Contains(lower, marker) {
				return segment, true
			}
		}
	}
	return "", false
}

// sessiondViewFacingRegistryMax 是登记清单的条数上限（2026-12-05 实测 3 条；
// 2026-12-06 纳入 application/execution/subagentview 后为 4 条）。
// 只许收缩：删依赖 / 拆包时把条目与本常量一起下调。
const sessiondViewFacingRegistryMax = 4

// sessiondViewFacingPackage 是一条登记：包路径（模块相对）+ 用途理由 + 删除里程碑。
type sessiondViewFacingPackage struct {
	path    string
	purpose string
	removal string
}

// sessiondViewFacingRegistry 是允许进 sessiond 闭包的**视图 / 前端面向共享包**登记表。
var sessiondViewFacingRegistry = []sessiondViewFacingPackage{
	{
		path: "middle/protocol/model",
		purpose: "前端兼容 facade：wire 协议模型的 identity alias（类型身份与 contract/protocol 相同，" +
			"不引入第二份实现），sessiond 经它读模型形状",
		removal: "前端全部改用 contract/protocol 后删掉这层 alias；与 P1 无关，P1 拆包时本条不动",
	},
	{
		path: "middle/view/sessionaccess",
		purpose: "主会话 / subagent / teammate 三类会话共用的 View/Chat/Recover 能力面（共享读面）；" +
			"sessiond 宿主靠它读会话可见状态",
		removal: "P1（sessiond 角色拆分）把三类会话的能力面按角色拆成窄端口后，本条随之拆开，" +
			"并把 sessiondViewFacingRegistryMax 一起下调",
	},
	{
		path: "application/session/viewstate",
		purpose: "用户可见 Snapshot 的读写与事件发布（SnapshotView / Subscribe / AppendMessageLocked / " +
			"BumpLocked …）：无窗口宿主也必须产快照给 hub → 板 → 前端，属必需项",
		removal: "无删除计划（必需项）；仅当 hub 改为直接消费 store 事件、不再需要 Snapshot 时重评",
	},
	{
		path: "application/execution/subagentview",
		purpose: "subagent 详情 / 树投影读面：截断会话 + 上下文快照 + worktree 回读 + 有界工具事件增量写回 " +
			"Plan 节点快照；无窗口宿主经它产出 subagent 可见状态",
		removal: "P1（sessiond 角色拆分）把 subagent 读面并入按角色的窄端口后删除，并下调上限；" +
			"或 subagent 投影改由 hub 侧产出时重评",
	},
}

// sessiondPackageDocTemplate 把「包路径 + 包文档」切成可按行解析的记录。
// 文档本身可能跨行，所以用独占一行的标记包住，而不是靠分隔符猜。
const sessiondPackageDocTemplate = "{{.ImportPath}}\n<<<SEELEX-DOC>>>\n{{.Doc}}\n<<<SEELEX-END>>>\n"

// goListDependencyDocs 返回 `go list -deps -f <模板> <pattern>` 解析出的「包路径 → 包文档」。
//
// 为什么不复用 goListDependencies：它只取包路径；本门禁的判据 2 要读**包文档自述**。
// 为什么不自己 exec：go list 的执行与工作目录只有 runGoList 一份实现，这里只换模板。
func goListDependencyDocs(t *testing.T, pattern string) map[string]string {
	t.Helper()
	lines := runGoList(t, "list", "-deps", "-f", sessiondPackageDocTemplate, pattern)
	docs := make(map[string]string, len(lines))
	var (
		path       string
		collecting bool
		doc        []string
	)
	for _, line := range lines {
		switch line {
		case "<<<SEELEX-DOC>>>":
			collecting = true
			doc = doc[:0]
		case "<<<SEELEX-END>>>":
			if path != "" {
				docs[path] = strings.Join(doc, "\n")
			}
			path, collecting, doc = "", false, doc[:0]
		default:
			if collecting {
				doc = append(doc, line)
				continue
			}
			path = line
		}
	}
	return docs
}

// sessiondRelativePackagePath 把 import path 翻成模块相对路径；非本模块包返回 false。
func sessiondRelativePackagePath(importPath string) (string, bool) {
	if importPath == seelexModulePrefix {
		return "", true
	}
	if strings.HasPrefix(importPath, seelexModulePrefix+"/") {
		return strings.TrimPrefix(importPath, seelexModulePrefix+"/"), true
	}
	return "", false
}

// sessiondFrontendDependencyReason 判定一个闭包包（模块相对路径 + 包文档）为什么违反
// 「无前端 / 驱动实现」；不违反返回空串。纯函数，阴性对照直接调它。
func sessiondFrontendDependencyReason(relativePath, doc string) string {
	for _, root := range sessiondFrontendImplementationRoots {
		if relativePath == root || strings.HasPrefix(relativePath, root+"/") {
			return "前端/驱动实现包根 " + root + " 进了 sessiond 依赖闭包"
		}
	}
	for _, segment := range strings.Split(relativePath, "/") {
		lower := strings.ToLower(segment)
		for _, marker := range sessiondFrontendSelfDescribedSegments {
			if lower == marker {
				return "包路径段 " + segment + " 自述为前端实现（渲染/主题/图标/窗口系统）"
			}
		}
	}
	lowerDoc := strings.ToLower(doc)
	for _, phrase := range sessiondFrontendSelfDescribedDocPhrases {
		if sessiondDocMentions(lowerDoc, strings.ToLower(phrase)) {
			return "包文档自述为前端实现（命中 " + phrase + "）"
		}
	}
	for _, phrase := range sessiondRenderingDocPhrases {
		if !sessiondDocMentions(lowerDoc, strings.ToLower(phrase)) {
			continue
		}
		for _, marker := range sessiondFrontendContextMarkers {
			if sessiondDocMentions(lowerDoc, strings.ToLower(marker)) {
				return "包文档自述为前端渲染（" + phrase + " + " + marker + "）"
			}
		}
	}
	return ""
}

// sessiondDocMentions 报告 lowerDoc 里是否出现 marker。
// ASCII 词要求两侧不是字母数字：否则 "ui" 会命中 build、"gui" 会命中 guide。
func sessiondDocMentions(lowerDoc, marker string) bool {
	if marker == "" {
		return false
	}
	for offset := 0; ; {
		index := strings.Index(lowerDoc[offset:], marker)
		if index < 0 {
			return false
		}
		start := offset + index
		end := start + len(marker)
		if !sessiondIsWordByte(lowerDoc, start-1) && !sessiondIsWordByte(lowerDoc, end) {
			return true
		}
		offset = start + 1
	}
}

// sessiondIsWordByte 判断 lowerDoc 在 at 处的字节是不是 ASCII 字母数字（越界返回 false）。
func sessiondIsWordByte(text string, at int) bool {
	if at < 0 || at >= len(text) {
		return false
	}
	c := text[at]
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

// TestSessiondBinariesLinkNoFrontendOrDriverImplementation 钉判据 1+2：
// 两个二进制的链接闭包里不得出现前端实现 / 驱动实现 / 自述为渲染主题图标窗口系统的包。
func TestSessiondBinariesLinkNoFrontendOrDriverImplementation(t *testing.T) {
	for _, binary := range []string{sessiondBinary, dotSessiondBinary} {
		docs := goListDependencyDocs(t, binary)
		dependencies := goListDependencies(t, binary)
		documented := 0
		for _, dependency := range dependencies {
			doc, ok := docs[dependency]
			if !ok {
				t.Errorf("%s 的包文档读取漏了 %s：判据 2（文档自述）在这条边上失效", binary, dependency)
				continue
			}
			relative, own := sessiondRelativePackagePath(dependency)
			if !own {
				continue
			}
			if doc != "" {
				documented++
			}
			if reason := sessiondFrontendDependencyReason(relative, doc); reason != "" {
				t.Errorf("%s 的依赖闭包出现前端/驱动实现包 %s：%s"+
					"（要么改掉这条依赖，要么——如果它其实是共享读面——改成不自称前端的路径/文档并登记）",
					binary, dependency, reason)
			}
		}
		if documented == 0 {
			t.Fatalf("%s 的闭包里没有任何带包文档的 Seelex 包：判据 2 变成死规则（先查 goListDependencyDocs 的模板）", binary)
		}
	}
}

// TestSessiondViewFacingSharedPackagesAreRegistered 钉判据 3：
// 视图面向的共享包必须登记，登记清单只许收缩且不许留陈旧条目。
func TestSessiondViewFacingSharedPackagesAreRegistered(t *testing.T) {
	if len(sessiondViewFacingRegistry) > sessiondViewFacingRegistryMax {
		t.Errorf("登记清单有 %d 条，超过上限 %d：这张表只许收缩——拆包/删依赖时把条目与上限一起下调",
			len(sessiondViewFacingRegistry), sessiondViewFacingRegistryMax)
	}
	if len(sessiondViewFacingSegmentExemptions) > sessiondViewFacingSegmentExemptionsMax {
		t.Errorf("豁免台账有 %d 条，超过上限 %d：豁免只许收缩——删掉不再需要的段并下调上限",
			len(sessiondViewFacingSegmentExemptions), sessiondViewFacingSegmentExemptionsMax)
	}

	closure := make(map[string]struct{})
	segmentsInClosure := make(map[string]struct{})
	for _, binary := range []string{sessiondBinary, dotSessiondBinary} {
		for _, dependency := range goListDependencies(t, binary) {
			relative, own := sessiondRelativePackagePath(dependency)
			if !own {
				continue
			}
			closure[relative] = struct{}{}
			for _, segment := range strings.Split(relative, "/") {
				segmentsInClosure[strings.ToLower(segment)] = struct{}{}
			}
		}
	}

	paths := make([]string, 0, len(sessiondViewFacingRegistry))
	for _, entry := range sessiondViewFacingRegistry {
		paths = append(paths, entry.path)
	}
	registered := stringSet(paths)
	if len(registered) != len(paths) {
		t.Errorf("登记清单有重复条目：%d 条路径只有 %d 个不同值", len(paths), len(registered))
	}
	for _, entry := range sessiondViewFacingRegistry {
		if strings.TrimSpace(entry.purpose) == "" {
			t.Errorf("登记条目 %s 没写用途理由：共享读面进闭包必须说清它为什么是共享的", entry.path)
		}
		if strings.TrimSpace(entry.removal) == "" {
			t.Errorf("登记条目 %s 没写删除里程碑：不许留没有死亡条件的登记", entry.path)
		}
		if _, ok := closure[entry.path]; !ok {
			t.Errorf("登记清单含陈旧条目 %s：两个二进制都不再依赖它，请从清单删除（并下调上限）", entry.path)
		}
	}

	exempted := make(map[string]struct{}, len(sessiondViewFacingSegmentExemptions))
	for _, entry := range sessiondViewFacingSegmentExemptions {
		if strings.TrimSpace(entry.why) == "" {
			t.Errorf("豁免条目 %q 没写理由：含 view 的段要豁免，必须说清它为什么不是视图读面", entry.segment)
		}
		lower := strings.ToLower(entry.segment)
		if _, duplicate := exempted[lower]; duplicate {
			t.Errorf("豁免台账重复登记 %q：一条路径段只登记一次", entry.segment)
		}
		exempted[lower] = struct{}{}
		if _, ok := segmentsInClosure[lower]; !ok {
			t.Errorf("豁免台账含陈旧条目 %q：闭包里已没有这个路径段，请删掉（豁免只许收缩）", entry.segment)
		}
	}

	for relative := range closure {
		segment, required := sessiondRequiresViewFacingRegistration(relative)
		if !required {
			continue
		}
		if _, ok := registered[relative]; !ok {
			t.Errorf("闭包里的视图面向共享包 %s 没有登记：路径段 %q 含 view，"+
				"必须在 sessiondViewFacingRegistry 里写清用途与删除里程碑（新增登记要同时抬上限）",
				relative, segment)
		}
	}
}

// TestSessiondFrontendDependencyCriteriaCatchesViolations 是判据的**阴性对照**：
// 每个词表项都必须真的能让判据变红（不许留死规则），且已定性的非前端包不许被误伤。
func TestSessiondFrontendDependencyCriteriaCatchesViolations(t *testing.T) {
	for _, root := range sessiondFrontendImplementationRoots {
		for _, relative := range []string{root, root + "/impl"} {
			if reason := sessiondFrontendDependencyReason(relative, ""); reason == "" {
				t.Errorf("判据漏了前端/驱动实现包根 %q：门禁会放过它", relative)
			}
		}
	}
	for _, segment := range sessiondFrontendSelfDescribedSegments {
		relative := "somewhere/" + segment + "/impl"
		if reason := sessiondFrontendDependencyReason(relative, ""); reason == "" {
			t.Errorf("判据漏了自述为前端的路径段 %q：门禁会放过它", relative)
		}
	}
	for _, phrase := range sessiondFrontendSelfDescribedDocPhrases {
		doc := "Package impl 提供 " + phrase + " 能力。"
		if reason := sessiondFrontendDependencyReason("somewhere/impl", doc); reason == "" {
			t.Errorf("判据漏了自述为前端的文档词 %q：门禁会放过它", phrase)
		}
	}
	for _, phrase := range sessiondRenderingDocPhrases {
		alone := "Package impl 负责 " + phrase + " markdown 与 prompt 文本。"
		if reason := sessiondFrontendDependencyReason("somewhere/impl", alone); reason != "" {
			t.Errorf("判据误伤了纯后端渲染 %q：%s", phrase, reason)
		}
		for _, marker := range sessiondFrontendContextMarkers {
			doc := "Package impl 负责" + marker + "的 " + phrase + "。"
			if reason := sessiondFrontendDependencyReason("somewhere/impl", doc); reason == "" {
				t.Errorf("判据漏了「%s + %s」的前端渲染自述：门禁会放过它", phrase, marker)
			}
		}
	}

	// 强制登记判据：含 view 的段必须要求登记，豁免段与非视图包不许被要求登记。
	mustRegister := []string{
		"middle/view/sessionaccess",
		"application/session/viewstate",
		"application/execution/subagentview",
		"somewhere/teamworkview",
	}
	for _, relative := range mustRegister {
		if segment, required := sessiondRequiresViewFacingRegistration(relative); !required {
			t.Errorf("强制登记判据漏了 %s（路径段含 view）：门禁不会要求它登记", relative)
		} else if segment == "" {
			t.Errorf("强制登记判据对 %s 没返回命中的路径段：报错会指不出是哪一段", relative)
		}
	}
	mustNotRegister := []string{
		"application/review",
		"backend/tool/review",
		"application/window",
		"store/internal/layout",
	}
	for _, relative := range mustNotRegister {
		if segment, required := sessiondRequiresViewFacingRegistration(relative); required {
			t.Errorf("强制登记判据误伤了 %s（路径段 %q）：它不是视图读面", relative, segment)
		}
	}

	// 已定性为「与 UI 无关 / 后端渲染 / 共享契约」的闭包包不许被误伤（判据写宽了会变噪声）。
	mustNotMatch := []struct {
		relative string
		doc      string
		why      string
	}{
		{"application/window", "Package window exposes the Application-facing context-window policy types while keeping the one implementation in Engine input/contextcontrol.", "上下文窗口（token window），与 UI 无关"},
		{"backend/limit/accountwindow", "Package accountwindow 是「每账号上下文窗口」的唯一判据处：界面挡位表与自定义值的校验边界。", "账号上下文窗口，非 UI"},
		{"internal/winhide", "Package winhide 隐藏 Windows 子进程控制台窗口（CREATE_NO_WINDOW）：GUI 应用在加载项目（git）、执行 bash 工具或沙箱命令时，避免弹出黑色终端窗口；非 Windows 平台为空操作。", "进程启动标志，不是窗口系统"},
		{"store/memory", "Package memory 是 Seelex 的**长期记忆落点**：项目记忆与全局记忆同构的一份追加式账本（append-only ledger）+ 一份确定性渲染件。", "markdown 渲染件是后端能力"},
		{"store/board", "Package board owns the append-only project-board projection, its bounded reads, compaction, per-path locks, and deterministic BOARD.md rendering.", "BOARD.md 渲染是后端能力"},
		{"backend/engine/context/seelectx/memory", "Package memory 提供超长上下文的历史记忆选取：按当前请求从压缩栈帧（CompactStack）中选出相关过往记忆，渲染为有界的「相关记忆」PromptBlock。", "PromptBlock 渲染是后端能力"},
		{"backend/tool/computer", "Package computer 提供桌面 computer use 原语：屏幕截图、鼠标与键盘输入、窗口枚举与聚焦。", "工具原语，不是窗口系统实现"},
		{"contract/dto", "account.go — 账号的界面契约（添加账号 / 查余额）。", "共享 wire 契约"},
		{"application/errorpresentation", "Package errorpresentation 是 Application 的**错误呈现**落点：把引擎/工具产生的错误分类成稳定的用户可见文本（模块 + 方法 + 摘要 + 下一步），供工具错误出口与视图使用。", "错误文本呈现，不是渲染层"},
		{"kernel/limit/profile", "Package profile 是「主会话权限模式」的落点：会话级持久化、生效模式解析，以及执行门 / 审批面 / 视图快照的同步口径。", "权限档位判据，不是视图实现"},
	}
	for _, sample := range mustNotMatch {
		if reason := sessiondFrontendDependencyReason(sample.relative, sample.doc); reason != "" {
			t.Errorf("判据误伤了 %s（%s）：%s", sample.relative, sample.why, reason)
		}
	}
}
