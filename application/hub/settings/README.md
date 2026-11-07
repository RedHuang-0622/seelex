# application/hub/settings

## 生态位

hub 侧版本化设置 owner，为策略写入和宿主启动快照提供单调版本。

## 职责与边界

负责 scoped patch、全局版本递增和完整 Snapshot；不持久化业务配置，也不反向读取 sessiond 内存。

## 文件结构

- `owner.go`：Owner、Commit、Snapshot。
- `owner_test.go`：单调版本与 scope 校验。

## 核心实现

scope + scopeID 作为键，每次成功提交生成 `FromVersion/ToVersion` delta。

## 数据流

policy/write 成功 → Owner.Commit → 版本 delta → policy.changed / host.register 快照。

## 依赖方向

只依赖 contract/dto 与标准库。

## 并发与错误语义

Owner 内部锁保护版本与值表；非法 JSON、未知 scope、缺 scope id 显式失败。

## 扩展方式

新设置域必须定义 scope 和唯一 owner；sessiond 只持 materialized snapshot。

## Review 指南

检查没有第二处版本计数、没有 scope 混淆、旧 delta 不会覆盖新快照。

## 测试与验证

`go test ./application/hub/settings -count=1`
