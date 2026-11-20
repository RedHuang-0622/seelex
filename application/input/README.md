# application/input

## 生态位

`application/input` 承载输入受理门禁、输入框建议塑形与输入前缀词法。主要调用方是
GUI 的 `Submitter` / `Completion` 消费方端口、TUI/headless/console 自己的输入依赖，
以及根门面的 `HasSigilPrefix` / `SigilOf` 稳定函数。

## 职责

- 定义输入前缀与建议域词表。
- 统一 closed/draining 受理门禁、空白裁剪与 dispatcher 委托。
- 组合命令、Skill、Plugin 三个权威目录的候选。
- `Catalog` 提供同一份目录的稳定副本，供 sessiond 快照携带到 split 驱动；
  split 端复用 `Suggestions` 的前缀过滤与排序，不另造补全规则。
- 按前缀过滤，并保持 command → skill → plugin 的稳定排序。
- 拥有未知命令提示、sigil 迁移提示和命令近似匹配；core 不再保留第二份
  输入发现判据。
- 提供 `HasSigilPrefix` / `SigilOf`；根 `application` 门面直接再导出这两个
  词法函数，`application/assembly` 不再保留同义包装。
- 参数区或未知前缀返回空建议。

## 非职责

- 不执行命令、Skill 或 Plugin。
- 不读取命令、Skill、Plugin 目录。
- 不解析普通对话，也不拥有 chat 状态。
- 不导入 `application/assembly`。

## 文件结构

- `suggestions.go`：sigil 解析、`Suggestion` DTO、`Deps`、候选塑形与未知命令
  恢复提示。
- `submission.go`：`SubmissionApplication`，只持生命周期读回调和 dispatcher，不拥
  有命令、Skill 或 Conversation 路由。
- `command/`：基础内置命令注册与 `contract.CommandResult` 适配。
- `dispatch/`：slash 输入的命令、Skill 与显式工具三路 Application 分发。
- `suggestions_test.go`：跨域排序、过滤和参数区拒绝。

## 核心实现

`Deps` 只提供目录读取与三项窄查询（Plugin/Skill 是否存在、工具是否可见）。
`Application` 无状态，不缓存目录；每次建议或提示请求读取调用方注入的当前目录值。

`Catalog` 只深拷贝当前目录；它不解析前缀，也不改变 `Suggestions` 的唯一判据地位。

## 数据流

根门面 `HasSigilPrefix` / `SigilOf` 和 `Frontend.Suggestions` →
`Application.Suggestions` → 命令/Skill/Plugin 目录 → 过滤与排序 →
前端输入建议。

`Frontend.Submit` → `SubmissionApplication.Submit` → closed/draining 门禁 →
`contract.InputDispatcher`。路由判据仍在 dispatcher，core 不再保留公开 `Submit`
方法。

`application/input/dispatch` → 命令 / Skill / 当前会话可见工具。工具调用只做准入与
持久化编排，具体注册、权限、执行、事件和 tracing 仍由 sessiond Runtime 拥有。

## 依赖方向

只依赖标准库。禁止依赖 `application/assembly`、backend、middle 或 UI。

## 并发与错误

纯读取、无内部锁；目录读取的并发语义由注入端口拥有。非法输入返回 nil，不产生
错误或副作用。

## 扩展方式

新增建议域时先冻结 sigil、目录端口和错误提示判据，再显式加入稳定优先级；
不得在 core 或 UI 复制排序表、编辑距离或迁移提示。

## Review 指南

- sigil 词表是否只有一份。
- `/` 是否仍只列命令与 Skill，不泄漏模型工具。
- `/tool <JSON>` 是否只接受当前会话可见工具，并对未知/隐藏名称显式失败。
- 参数区是否不触发目录读取。
- 返回切片是否与调用方目录解耦。

## 测试与验证

```text
go test ./application/input ./application/assembly -run 'Suggestions|Sigil' -count=1
go test ./application/... -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### completion_policy_test.go

- `func TestUnknownCommandNoticeUsesInputOwnedCatalog(t *testing.T)`
- `func TestSigilMigrationHintUsesInputOwnedCatalog(t *testing.T)`

### submission.go

- `func NewSubmission(deps SubmissionDeps) *SubmissionApplication`
- `func (application *SubmissionApplication) Submit(ctx context.Context, text string) error`

### submission_test.go

- `func TestSubmissionApplicationPreservesLifecycleAndDispatch(t *testing.T)`

### suggestions.go

- `func New(deps Deps) *Application` — New constructs the input suggestion application.
- `func Sigils() []string` — Sigils returns a copy of the authoritative sigil order.
- `func Parse(value string) (trigger, prefix string, ok bool)` — Parse splits an input sigil from its candidate prefix.
- `func HasSigilPrefix(value string) bool` — HasSigilPrefix reports whether input starts with an authoritative sigil.
- `func SigilOf(value string) string` — SigilOf returns the leading sigil, or an empty string for ordinary input.
- `func (application *Application) Suggestions(value string) ([]Suggestion, error)` — Suggestions combines candidates from the domain directories, filters by the
- `func (application *Application) SigilMigrationHint(used, name string) string` — SigilMigrationHint explains the correct sigil when a name exists in another
- `func (application *Application) UnknownCommandNotice(name string) string` — UnknownCommandNotice reports an unknown command and adds only applicable,
- `func (application *Application) commandCounterpart(name string) string` — commandCounterpart finds the closest registered command. Prefix and
- `func editDistanceAtMost(a, b string, limit int) bool` — editDistanceAtMost is the bounded Levenshtein check used only for command

### suggestions_test.go

- `func TestSuggestionsCombineAndSortDomains(t *testing.T)`
- `func TestSuggestionsRejectArgumentsAndUnknownSigils(t *testing.T)`
- `func TestParsePreservesSigilOrder(t *testing.T)`
- `func TestSuggestionsExcludeModelSideToolsFromExecutablePanel(t *testing.T)`
