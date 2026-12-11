package conversation_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// queue_append_only_test.go — 就绪队列（pending）的 **append-only 结构门禁**。
//
// 两段队列模型（设计稿 §1.2）：编辑队列在前端（本地事实），就绪队列在服务端
// （权威、append-only）。就绪队列一旦入队就只读：**没有排序、没有撤回**——
// 那两件事属于前端那一段（编辑队列）。
//
// 因此"就绪队列的写入口集合"必须是一份**显式登记**的清单：多一个写入口就红。
// 本门禁按生产源码里的实际调用点核对这份清单（新出现的 remove/reorder 生产者
// 立刻红），并要求每个已登记的废弃入口都带删除里程碑与归零命令。
//
// 门禁范围：
//   - application/conversation：就绪队列的编排者（谁在追加/清空/丢弃）；
//   - application/session/state：就绪队列的所有者（谁在移除/换序元素）。

// queueWriter 是就绪队列的一个写入口登记。
type queueWriter struct {
	// Kind 是写入口类别（append / clear / drop / deprecated-remove / deprecated-reorder）。
	Kind string
	// Methods 是该写入口允许触碰的会话域方法（逐字；多一个即红）。
	Methods []string
	// Note 是登记说明（旧面 / 新面 / 调用方 / 删除里程碑 / 归零命令）。
	Note string
	// Deprecated 标记这是**已登记的废弃入口**：必须写明删除里程碑与归零命令。
	Deprecated bool
}

// allowedQueueWriters 是就绪队列写入口的**唯一**登记表。
//
// 归零验证命令（全部写入口归零后应当归零的引用面）：
//
//	go test ./application/conversation ./application/session/state ./gui ./application/hub/server ./driver/... -count=1
//
// 删除里程碑：M3（前端两段队列落地、编辑队列停用旧端口）之后即可删除
// deprecated-remove / deprecated-reorder 两格；其余各格是**长期**写入口。
var allowedQueueWriters = map[string]queueWriter{
	// ── application/conversation ───────────────────────────────────────
	"QueueCommit": {
		Kind:       "append",
		Methods:    []string{"EnqueueBatch"},
		Note:       "就绪队列的唯一追加入口（M2 新面：queue.commit 整批提交）；旧面 = 无（新建）；调用方 = gui.Bridge.QueueCommit / hub queue.commit；删除里程碑 = 长期保留",
		Deprecated: false,
	},
	"EnqueueLocked": {
		Kind:       "append",
		Methods:    []string{"Enqueue"},
		Note:       "运行中单条直提的遗留追加入口（旧面 = 直接提交；新面 = QueueCommit 整批提交）；调用方 = application/conversation/turn_start.go 的 startLocked；删除里程碑 = M3 前端改走 commit 后降级为废弃入口；归零命令 = go test ./application/conversation ./gui ./application/hub/server ./driver/... -count=1",
		Deprecated: true,
	},
	"startLocked": {
		Kind:       "legacy-single-append",
		Methods:    []string{"EnqueueLocked"},
		Note:       "运行中单条直提的调用点（旧面 = 直接提交；新面 = QueueCommit 整批提交）；调用方 = application/conversation/turn_start.go；删除里程碑 = M3 前端改走 commit 后降级为废弃入口；归零命令 = go test ./application/conversation ./gui ./application/hub/server ./driver/... -count=1",
		Deprecated: true,
	},
	"RecoverInputs": {
		Kind:       "append",
		Methods:    []string{"Enqueue"},
		Note:       "崩溃恢复重灌（已发送未确认的行回到就绪队列）；调用方 = application/conversation 的冷恢复路径；删除里程碑 = 长期保留（不是编辑入口）",
		Deprecated: false,
	},
	"PromoteLocked": {
		Kind:       "clear",
		Methods:    []string{"SetRequests"},
		Note:       "ReAct loop 轮边界清空就绪队列（唯一清空点）；调用方 = turn_process；删除里程碑 = 长期保留",
		Deprecated: false,
	},
	"DrainLocked": {
		Kind:       "clear",
		Methods:    []string{"SetRequests"},
		Note:       "起跑时把就绪队列合并进本轮并清空；调用方 = turn_start；删除里程碑 = 长期保留",
		Deprecated: false,
	},
	"StopQueueLocked": {
		Kind:       "drop",
		Methods:    []string{"SetRequests"},
		Note:       "急停第二阶段显式丢弃就绪队列（两阶段语义逐字不变）；调用方 = application/conversation/stop.go；删除里程碑 = 长期保留",
		Deprecated: false,
	},
	"ReorderQueuedInput": {
		Kind:       "deprecated-reorder",
		Methods:    []string{"ReorderRequests"},
		Note:       "旧面 = queue.reorder（Bridge + hub + driver port）；新面 = queue.commit 整批提交（就绪队列只读，不再排序）；调用方 = gui.Bridge.ReorderQueuedInput / driver/hubclient；删除里程碑 = M3 前端停用后删除；归零命令 = go test ./application/conversation ./gui ./application/hub/server ./driver/... -count=1",
		Deprecated: true,
	},
	"RecallQueuedInput": {
		Kind:       "deprecated-remove",
		Methods:    []string{"RecallRequest"},
		Note:       "旧面 = queue.recall（Bridge + hub + driver port）；新面 = queue.commit 整批提交（就绪队列只读，不再撤回）；调用方 = gui.Bridge.RecallQueuedInput / driver/hubclient；删除里程碑 = M3 前端停用后删除；归零命令 = go test ./application/conversation ./gui ./application/hub/server ./driver/... -count=1",
		Deprecated: true,
	},
}

// sessionStateQueueOwners 是会话域里允许直接触碰 InputQueue 元素的函数
// （就绪队列的所有者在会话域：移除/换序只在这里实现一次）。
var sessionStateQueueOwners = map[string][]string{
	"Enqueue":         {"EnqueueWithClientMsgIDs"},
	"EnqueueBatch":    {"Enqueue"},
	"SetRequests":     {"Clear", "Enqueue"},
	"RecallRequest":   {"RemoveAt"},
	"ReorderRequests": {"Move"},
}

// mutatingQueueMethods 是"会改变就绪队列内容"的方法名（会话域窄面）。
var mutatingQueueMethods = map[string]bool{
	"Enqueue":                 true,
	"EnqueueBatch":            true,
	"EnqueueLocked":           true,
	"SetRequests":             true,
	"RecallRequest":           true,
	"ReorderRequests":         true,
	"RemoveAt":                true,
	"Move":                    true,
	"Clear":                   true,
	"Dequeue":                 true,
	"EnqueueWithClientMsgIDs": true,
}

// scanQueueWriters 扫一个包里所有**生产**文件，返回 "函数名 → 触碰到的写方法集合"。
func scanQueueWriters(t *testing.T, dir string) map[string]map[string]bool {
	t.Helper()
	found := map[string]map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(dir, name)
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range file.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				selector, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				method := selector.Sel.Name
				if !mutatingQueueMethods[method] {
					return true
				}
				if found[function.Name.Name] == nil {
					found[function.Name.Name] = map[string]bool{}
				}
				found[function.Name.Name][method] = true
				return true
			})
		}
	}
	return found
}

// TestReadyQueueHasOnlyRegisteredWriteEntrypoints 是 D1 的结构门禁：
// 就绪队列的写入口集合必须与登记表逐字一致——多一个 remove/reorder 生产者即红。
func TestReadyQueueHasOnlyRegisteredWriteEntrypoints(t *testing.T) {
	found := scanQueueWriters(t, ".")
	for function, methods := range found {
		registered, ok := allowedQueueWriters[function]
		if !ok {
			t.Errorf("就绪队列出现未登记的写入口 %s（触碰 %v）：登记后才能改就绪队列", function, sortedMethods(methods))
			continue
		}
		for method := range methods {
			if !containsString(registered.Methods, method) {
				t.Errorf("写入口 %s 触碰了未登记的方法 %s（登记类别 %s）", function, method, registered.Kind)
			}
		}
		for _, method := range registered.Methods {
			if !methods[method] {
				t.Errorf("写入口 %s 登记了方法 %s，但源码里没有该调用（登记表过期）", function, method)
			}
		}
	}
	for function, registered := range allowedQueueWriters {
		if _, ok := found[function]; !ok {
			t.Errorf("登记的写入口 %s 在源码里不存在（登记表过期）", function)
		}
		if registered.Deprecated && !strings.Contains(registered.Note, "删除里程碑") {
			t.Errorf("废弃写入口 %s 必须登记删除里程碑", function)
		}
		if registered.Deprecated && !strings.Contains(registered.Note, "归零命令") {
			t.Errorf("废弃写入口 %s 必须登记归零验证命令", function)
		}
	}
}

// TestSessionStateQueueMutationStaysInOwner 钉住会话域那一侧：移除/换序元素
// 的实现只在就绪队列的所有者里（domain.go），别的包不许直接动 InputQueue。
func TestSessionStateQueueMutationStaysInOwner(t *testing.T) {
	found := scanQueueWriters(t, filepath.Join("..", "session", "state"))
	for function, methods := range found {
		allowed, ok := sessionStateQueueOwners[function]
		if !ok {
			t.Errorf("会话域出现未登记的队列写入口 %s（触碰 %v）", function, sortedMethods(methods))
			continue
		}
		for method := range methods {
			if !containsString(allowed, method) {
				t.Errorf("会话域写入口 %s 触碰了未登记的方法 %s", function, method)
			}
		}
	}
}

func sortedMethods(methods map[string]bool) []string {
	out := make([]string, 0, len(methods))
	for method := range methods {
		out = append(out, method)
	}
	sort.Strings(out)
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
