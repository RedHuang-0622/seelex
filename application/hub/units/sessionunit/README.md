# sessionunit —— 会话驻留单元的板侧实现

`application/hub/units` 下的第一个 unit。板（hub）自己不做会话驻留的判据，只把
`session.*` 这一组线上方法的**领域裁决**交给这个 unit：谁在驻留、谁该被驱逐、谁在忙。

## 这个包里有什么

| 文件 | 职责 |
|---|---|
| `residency.go` | 驻留表与驱逐判据：按最近活动与容量上限决定"下一个该下场的是谁"，以及"它还忙不忙所以不能下场" |
| `busy_facts.go` | 忙闲事实的取用：把一个会话"有没有在跑回合 / 有没有在飞的子代理 / 有没有未回执的交互"折成一条可判断的事实 |
| `draft_catalog.go` | 会话目录空草稿判据的兼容转发面：`IsCatalogEmptyDraft` / `VisibleCatalogEntries` / `IsPrunableEmptyDraft` / `EntryNewer`；唯一实现已下沉到 `application/hub/session_catalog.go`（传输层只能 import 根包） |
| `boundary_test.go` | 边界门禁：本 unit 只许依赖契约层与自己的领域类型，不许反向 import 板的路由/传输 |
| `doc.go` | 包级文档（放这里是为了让包注释与目录 README 指向同一份口径） |

## 口径

- **unit 不碰传输**：`application/hub/units/*` 里不出现帧、命名管道、hubclient 之类的东西；
  线上方法的路由与"板侧状态"留在 `application/hub/server`。
- **判据只有一份**：驱逐/驻留的判断只能写在 `residency.go`，别在 server 层再抄一遍——
  `boundary_test.go` 会在出现第二份判据时变红。
- **忙闲是事实不是猜测**：`busy_facts.go` 只汇总事实（回合数、子代理数、未回执交互），
  不自己推断"大概在忙"。

## 测试

```bash
go test ./application/hub/units/sessionunit/ -count=1
```

`residency_test.go` 覆盖容量驱逐、最近活动优先、忙则不下场三类；`boundary_test.go`
是结构门禁，改目录结构时先看它。
