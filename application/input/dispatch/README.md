# application/input/dispatch

## 生态位

`application/input/dispatch` 拥有 `/` 输入在 Application 内的三路分发：Skill、
内置命令、显式工具。主要调用方是 `application/assembly` 的输入路由回调。

## 职责

- 解析 slash 名称与参数区；
- `$` 与 `/` 的 Skill 路由都只激活 Skill；参数区若有正文，只把参数正文交给
  conversation submit，绝不把 `$skill` / `/skill` 原文当聊天发送；
- 命令路由执行既有 `contract.Command` 并投影 notice/interaction/exit；
- 工具路由校验会话、可见工具和 JSON 参数，调用真实工具执行口，再持久化会话。

## 非职责

- 不注册命令、不发现 Skill、不执行具体工具；
- 不拥有会话、视图、Runtime 或 store；
- 不把斜杠工具降级成普通聊天提示词。

## 数据流

`InputDispatcher -> Application.Dispatch -> Skill/Command/Tool -> 注入回调`。

## 核心实现

- `Application` 无状态，只保存窄回调；不持有 Service、会话或 Runtime。
- `Dispatch` 先做 Skill 名称匹配，再查命令表，最后进入显式工具执行。
- `DispatchSkill` 承接 `$` 面和 `/skill` 的同一套 Skill 语义。
- 工具参数必须是 JSON；空参数归一为 `{}`，执行成功或失败都走会话持久化。

## 依赖方向

只依赖 `contract` 与 `contract/protocol`；宿主状态和副作用全部由窄回调注入。
禁止 import `application/assembly`。

## 并发与错误语义

应用无内部状态；每次分发独立。未知名称、不可见工具和非法 JSON 都返回显式错误。
工具执行后无论成功失败都尝试持久化会话，持久化失败参与最终错误。

## 扩展方式

新增 slash 目标必须先证明它属于输入路由域，再扩展 `Deps` 的真实回调与行为测试。
参数解析、Skill 提示或工具执行规则只能留在各自 owner；本包不增加第二份判据。

## Review 指南

- 检查 `/tool` 是否真的进入 Runtime 工具面，而不是拼接用户提示词；
- 检查 `$skill` 与 `/skill` 是否提交同一份参数正文；
- 检查未知名称和不可见工具是否显式失败；
- 检查工具结果持久化失败是否仍向上报告。

## 测试

```text
go test ./application/input/dispatch -count=1
go test ./application/assembly/integration -run 'ToolInput|SkillRouting' -count=1
```

## 文件与函数索引

- `application.go`
  - `func New(Deps) *Application`：构造 slash 输入分发器。
  - `func (*Application) Dispatch(context.Context, string) error`：分发 `/` 输入。
  - `func (*Application) DispatchSkill(context.Context, string, []string, string) error`：
    分发 `$` Skill 召回。
