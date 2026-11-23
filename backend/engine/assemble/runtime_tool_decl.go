package assemble

// runtime_tool_decl.go —— 权限 v2（S1）工具声明门禁的装配面。
//
// 事实源：docs/arch/permission-model-v2.md §1.4 / docs/arch/permission-v2-program.md §2.3。
// 判据与错误文案在 backend/limit/policy（声明表）与 backend/tool/registry
// （已注册快照 + 动态叠加层）；本文件只把门禁挂到 Runtime 读面上，供装配方调用。

// ValidateToolDeclarations 是权限 v2（S1）的**启动门禁**：每个已注册工具都必须
// 有 defaultpolicy.Decl（Effect / Risk / AlwaysAsk / PathArgs）；缺失即返回错误，
// 由装配方（boot/sessiondapp 的 RunSessionAssembly）中止启动并点名工具。
//
// 判定在注册表（它知道实际注册了什么），声明事实在 policy（静态表 + 动态叠加层）。
// 这是"未声明工具启动期报错"的唯一调用点，不做运行期降级。
func (r *Runtime) ValidateToolDeclarations() error {
	if r == nil || r.registry == nil {
		return nil
	}
	return r.registry.ValidateToolDeclarations()
}
