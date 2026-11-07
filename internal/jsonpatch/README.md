# internal/jsonpatch

## 生态位

设置版本链共用的 JSON 合并机制，主要调用方是 `application/hub/settings` 与
`application/assembly` 的 sessiond materialized settings 视图。

## 职责与非职责

职责：把 scoped settings patch 合并到已有 JSON 对象，保留前一版本已写入的字段，
并用 `null` 删除字段。

非职责：不定义 settings scope、不读写文件、不发布事件、不解释业务操作。

## 目录结构

- `merge.go`：唯一的递归 merge 实现。
- `merge_test.go`：字段保留、递归合并、数组替换与 `null` 删除判据。

## 核心实现

`MergeObject` 接受已有对象和合法 JSON patch，返回合并后的对象。对象递归合并；
标量与数组替换；值为 `null` 的键删除。

## 数据流

hub settings commit → `MergeObject(existing, patch)` → 持久化完整 scope 状态；
sessiond delta apply → 同一实现 → materialized snapshot。

## 依赖方向

只依赖 Go 标准库。禁止 import `store`、`application`、`contract` 或前端实现。

## 并发与错误语义

包无状态、可并发调用。非法 JSON、非对象输入返回显式错误，不静默生成空对象。

## 扩展方式

若需要 RFC 6902 operation patch，应新增明确命名的入口，不能改变 `MergeObject`
现有 merge-patch 语义。

## Review 指南

检查调用方是否共享这一份实现、`null` 删除是否符合 settings 状态语义，以及是否
误把数组当对象深合并。

## 测试与验证

```text
go test ./internal/jsonpatch -count=1
```
