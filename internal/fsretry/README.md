# internal/fsretry

## 生态位

`internal/fsretry` 为共享数据根上的瞬时 Windows 文件占用提供唯一的有界重试实现。
主要调用方是 hub endpoint 发布与 sessiond 的 in-flight/spec 文件生命周期。

## 职责与非职责

职责：只在文件被并发读者/写者短暂占用时重试 `ReadFile`、`Remove`、`Rename`。

非职责：不重试权限、磁盘满、路径不存在等确定性错误，不拥有任何文件格式或业务状态。

## 核心实现

删除、替换、读取分别使用不同 errno 集合；窗口固定为 10 次 × 20ms。`Remove`
对不存在文件保持幂等成功。

## 依赖方向

只依赖 Go 标准库。禁止 import `application/`、`boot/`、`driver/` 或前端。

## Review 指南

- 是否把非瞬时错误加入了 busy errno 集合。
- 是否在调用方复制第二套重试窗口。
- `Remove` 是否仍保持不存在即成功。

## 测试与验证

```text
go test ./internal/fsretry -count=1
```

## 文件与函数索引

### fs_busy_retry.go

- `func ReadFile(path string) ([]byte, error)` — 读取文件，仅在瞬时占用错误上重试。
- `func Remove(path string) error` — 删除文件，占用时重试，不存在视为成功。
- `func Rename(from, to string) error` — 原子替换文件，占用时重试。
