# boot/shared

## 生态位

`boot/shared` 是各运行节点组合根共用、但无业务状态的窄能力：健康读数、拓扑词表、
sessiond 角色词表与跨节点错误哨兵。

## 职责与非职责

职责：共享纯策略和线上稳定词表。非职责：不持有 Store、Application、Backend、
Runtime、连接或任何运行状态。

## 文件结构

| 文件 | 职责 |
|---|---|
| `health.go` | Health、NewHealth、WriteVersion。 |
| `topology.go` | mono/split 拓扑解析。 |
| `sessiond.go` | sessiond role/kind/policy 词表。 |
| `errors.go` | 跨组合根错误哨兵。 |

## 核心实现与数据流

函数只做值转换或格式化；调用方在装配期读取结果，运行期不依赖全局可变状态。

## 依赖方向

只允许标准库与 `contract/hub`。禁止依赖任何组合根、Application、Backend、Store 或前端。

## 并发、存储与安全语义

无后台 goroutine、无持久化、无秘密读取。错误与词表保持只读。

## 扩展方式与 Review 指南

仅当两个以上运行节点确实共用同一语义时新增内容；禁止把状态机或装配流程放进本包。

## 测试与验证

```text
go test ./boot/shared ./boot/hubapp ./boot/sessiondapp ./boot/frontendapp ./boot/supervisorapp -count=1
```

## 文件与函数索引

### health.go

- `func NewHealth(binary, version string, ready bool, notes ...string) Health`
- `func (h Health) WriteJSON(w io.Writer) error`
- `func WriteVersion(w io.Writer, version string) error`

### topology.go

- `func ParseTopology(value string) (Topology, error)`
- `func ResolveTopology(raw, frontend string, explicit bool) (Topology, error)`
