package registry

// tool_decl.go —— 权限 v2（S1）的工具声明**启动门禁**与动态声明叠加层。
//
// 事实源：
//   - docs/arch/permission-model-v2.md §1.4（声明：注册期填什么、调用期算什么）
//   - docs/arch/permission-v2-program.md §2.3（S1：未声明工具启动期报错）
//
// 分工：
//   - **静态工具面**的声明表只有一份，住 backend/limit/policy/decls.go；
//   - 本文件只做两件事：把运行时注册的工具（MCP 等）登记成保守声明，以及
//     在装配完成时校验"每个已注册工具都有声明"——缺失即启动失败（fail-closed）。
//
// 为什么校验放在注册表而不是判据包：注册表知道**实际注册了什么**（provider 快照），
// policy 只知道"应该声明什么"。把两者拼在一起需要运行期状态，而 policy 刻意
// 不持有运行期状态（见该包 README 的职责边界）。

import (
	"log"
	"sort"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
)

// ToolDecl 返回某已注册工具的事实声明：静态表优先，其次是动态叠加层。
//
// 两者都没有 ⇒ false（调用方必须按"未声明"处理，不许猜）。
func (s *RegistryState) ToolDecl(name string) (defaultpolicy.Decl, bool) {
	if decl, ok := policy.LookupToolDecl(name); ok {
		return decl, true
	}
	if s == nil {
		return defaultpolicy.Decl{}, false
	}
	s.declMu.RLock()
	defer s.declMu.RUnlock()
	decl, ok := s.dynamicDecls[name]
	return decl, ok
}

// DeclareDynamicTool 给一个运行时注册的工具登记保守声明。
//
// 返回 (声明, 是否本次新登记)。静态表已覆盖的名字不写叠加层（单一事实源），
// 重复登记幂等。新登记时打一条日志：动态工具没有源码里的注册点，日志是它
// "被保守收窄"的唯一可见证据。
func (s *RegistryState) DeclareDynamicTool(name string) (defaultpolicy.Decl, bool) {
	if s == nil || name == "" {
		return defaultpolicy.Decl{}, false
	}
	if decl, ok := policy.LookupToolDecl(name); ok {
		return decl, false
	}
	s.declMu.Lock()
	defer s.declMu.Unlock()
	if decl, ok := s.dynamicDecls[name]; ok {
		return decl, false
	}
	decl := policy.DynamicToolDecl()
	if s.dynamicDecls == nil {
		s.dynamicDecls = make(map[string]defaultpolicy.Decl)
	}
	s.dynamicDecls[name] = decl
	log.Printf("seelex: 动态工具 %q 无静态权限声明，按保守声明登记"+
		"（Effect=proc Risk=dangerous，来源=运行时注册适配器）", name)
	return decl, true
}

// DeclareProviderTools 给一个运行时挂载的 provider 里的每个工具登记保守声明。
//
// 返回本次新登记的工具名（稳定排序）：调用方（装配适配器）可据此打印汇总。
// provider 为 nil 时不做事。
func (s *RegistryState) DeclareProviderTools(provider frameworktools.ToolProvider) []string {
	if s == nil || provider == nil {
		return nil
	}
	var declared []string
	for _, entry := range provider.Tools() {
		name := entry.Definition.Function.Name
		if _, created := s.DeclareDynamicTool(name); created {
			declared = append(declared, name)
		}
	}
	sort.Strings(declared)
	return declared
}

// RegisteredToolNames 返回当前注册表快照里的全部工具名（稳定排序）。
//
// 这是"已注册"的唯一读面：注册表由 provider 快照组成，内联工具、作业面、
// MCP 与测试注入的 provider 都在里面。空名（provider 自身不合法）跳过。
func (s *RegistryState) RegisteredToolNames() []string {
	if s == nil || s.Registry == nil {
		return nil
	}
	tools := s.Registry.Tools()
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		if name := tool.Function.Name; name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// ValidateToolDeclarations 校验"每个已注册工具都有声明"。
//
// 装配完成时调用（boot/sessiondapp 的 RunSessionAssembly）：缺失 ⇒ 返回错误，
// 启动失败并点名工具名。**不做运行期降级**——未声明的工具既没有 Effect/Risk
// 事实，也没有可解释的判定来源，放它进工具面等于把权限判据交给工具自述。
func (s *RegistryState) ValidateToolDeclarations() error {
	if s == nil {
		return nil
	}
	names := s.RegisteredToolNames()
	missing := make([]string, 0)
	for _, name := range names {
		if _, ok := s.ToolDecl(name); !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return policy.MissingDeclError(missing)
}
