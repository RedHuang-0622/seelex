# internal/pluginstest

测试辅助包：**「仓库里没有 `plugins/` 就跳过」的唯一判据**。

## 为什么存在

`plugins/` 是外包内容、随 Seelex 发布包分发，**不入库**（见根 `README.md` 的
「0. 先准备插件目录」与 `.gitignore` 的 `/plugins/`）。因此在克隆下来的仓库里，
这个目录可能根本不存在。

凡是"读真实插件根"的用例（加载器、curated 目录、provenance、插件文档 sigil、
sessiond 的插件能力面、e2e 布局…）都必须把这种情况表达成**显式跳过**，而不是
报一个看起来像缺陷的失败——否则插件缺件会被误读成代码坏了。

判据只写一次，就在这里。

## 用法

```go
func TestSomethingNeedsRealPlugins(t *testing.T) {
	pluginstest.SkipIfMissing(t) // 插件根缺件 ⇒ t.Skip，并说明原因
	// …之后照常断言，一条都不放松
}
```

`Dir()` 的解析顺序与生产的两步一致：先看 `$SEELEX_PLUGINS`（用例常自己 `t.Setenv`
指到临时根或仓库根），再从工作目录向上找 `go.mod` 定位仓库根，取其 `plugins/`。
`$SEELEX_PLUGINS` 指向不存在的路径时视为缺件（**不回退**到仓库根）——这正是
"模拟克隆缺件"跑用例的方式。

## 纪律

- 目录存在时**不许**因为这个守卫少断言任何东西：守卫只决定"跑不跑"，不决定"松不松"。
- 不要为了"让用例变绿"而往仓库里塞插件（`git add -f plugins/…`）；插件要走发布包与
  契约评审（见 `docs/arch` 的 plugin 段）。
