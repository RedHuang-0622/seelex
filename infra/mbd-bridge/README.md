# infra/mbd-bridge

## 生态位

`plugins/mbd-studio` 自带的 stdio MCP 适配器，两个模式由第一个参数选择：

- `mbd-bridge omedit` — 把 OMEdit 内建 MCP（仅 Streamable HTTP）转成 stdio，收窄工具面、图片落盘
- `mbd-bridge freecad` — 按本机配置拉起 `freecad-mcp`，纯 stdio 透传

主要调用方是 Seelex 的 MCP 客户端（插件激活时按 `plugin.md` 的 `mcp_servers` 拉起两次），
以及开发者手工排障。建模与 CAD 的语义都在外部工具与插件 Skill 里，本程序只做传输与降级。

## 职责与非职责

- 做：探测 OpenModelica、幂等开启 OMEdit 的 MCP 节、按需拉起 GUI、等待端口、转发 JSON-RPC、
  按白名单裁剪 `tools/list`、把 image 落盘为路径、截断超长文本、拉起/降级 FreeCAD MCP。
- 不做：不校验模型物理正确性、不生成 CAD 几何、不改外部安装目录、不管理 MCP 会话。

## 文件结构

| 文件 | 职责 |
|---|---|
| `main.go` | 模式分派；建模面失败时转入降级面 |
| `config.go` | 配置类型、路径解析、首次加载与写回模板（含 CAD 字段） |
| `probe.go` | OpenModelica 安装路径探测（可注入依赖） |
| `omedit.go` | `omedit.ini` 的 `[modelContextProtocol]` 幂等维护 |
| `omedit_run.go` | 进程探测、拉起 GUI、端口等待、`ensureReady` |
| `proxy.go` | HTTP 转发、SSE 解析、stdio 主循环 |
| `rewrite.go` | 白名单过滤、图片物化、文本截断、错误响应 |
| `launcher.go` | `freecad` 模式：外部进程透传与缺失降级 |
| `stub.go` | 空工具面的 MCP 应答（依赖缺失时的唯一出口） |

## 核心实现

- **降级是主路径之一**：插件激活是全有或全无（任一 server 附加失败即回滚整个插件），
  所以两个模式在依赖缺失时都不退出，而是用 `stub.go` 回答 `initialize`，
  把原因放进 `instructions`，工具列表为空。
- `load()`：读 `<plugin>/<plugin 目录名>.local.yaml`；不存在则探测 OpenModelica 并写回。
  配置里只配 CAD（无 `install_path`）也是合法状态。
- `ensureMCPSection`：只改目标段内的四个键；OMEdit 退出时会重写 ini 并丢节，故每次启动前重写。
- `ensureReady`：以**端口是否响应**判定可用，不用进程名（Windows 会残留已退出进程）。
- `proxy.rewrite`：`tools/list` 只留白名单；白名单外的 `tools/call` 在桥接层拒绝；
  image 落盘后替换为 `[image saved] <path>`（Seelex 会把非 text 内容 `Sprintf("%v")` 塞进上下文）。
- `runFreeCAD`：文件存在才透传；缺失或启动失败降级，并在 stderr 说明。

## 数据流

```text
omedit:  stdin → forward(POST /mcp) → 过滤/物化 → stdout
freecad: stdin ──────────────── exec freecad-mcp ────────────────→ stdout
```

## 依赖方向

只依赖标准库与 `gopkg.in/yaml.v3`；**不 import 仓库任何包**，插件载荷可独立构建。

## 并发、存储与错误语义

- 单 goroutine 串行处理，无共享可变状态；`freecad` 模式把 stdio 直接交给子进程。
- 写入面仅两处：插件目录的本机配置、`output_dir`（默认系统临时目录）。
- 降级不是静默：原因同时进 `instructions`（模型可见）与 stderr（日志可见）。

## 扩展方式

- 调整建模工具面：改 `config.go` 的 `DefaultTools`（或用户配置 `tools`），同步插件文档。
- 新增 server 模式：在 `main.go` 的 switch 加分支，并在 `plugin.md` 用 `./bin/mbd-bridge <mode>`
  声明；不要另起二进制。
- 新增配置项：`Config` 加字段 + `applyDefaults` 给默认值 + `renderConfig` 写回。

## Review 指南

- 是否又按进程名判断 OMEdit 状态？（会被空壳进程骗）
- 两个模式是否都保持"依赖缺失 → 空工具面"？任何硬退都会让整个插件装不上。
- 白名单外的工具调用是否在桥接层就拒绝？
- ini 写入是否只动目标段、是否幂等？
- 是否往外部安装目录写了东西？

## 测试与验证

```bash
go test ./infra/mbd-bridge/... -count=1
go test ./infra/mbd-bridge/... -race -count=1
```

关键用例：`config_test.go`（探测写回、不覆盖手改、CAD-only 配置）、`omedit_test.go`（ini 幂等）、
`rewrite_test.go`（白名单、图片物化、截断）、`proxy_test.go`（往返、通知无响应）、
`stub_test.go`（降级面合法、env 默认值不覆盖用户值）。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### config.go

- `func configFileName() string` — configFileName is derived from the plugin directory name so renaming the
- `func configPath() (string, error)` — configPath resolves <plugin>/<plugin>.local.yaml, or the explicit override
- `func load() (Config, error)` — load returns the config, probing and persisting one on first use.
- `func readConfig(path string) (Config, error)`
- `func (c *Config) applyDefaults()`
- `func writeConfig(path string, cfg Config) error`
- `func renderConfig(cfg Config) string` — renderConfig writes a commented template: the file is meant to be edited by

### config_test.go

- `func fakeInstall(t *testing.T) string`
- `func TestProbeWritesLocalConfig(t *testing.T)` — D2：首次使用没有配置时，应探测到安装路径并写回 local.yaml。
- `func TestProbeFailsLoudly(t *testing.T)` — 探测全部失败时必须显式报错并指出 install_path，而不是静默使用空配置。
- `func TestProbeValidatesToolchain(t *testing.T)`
- `func TestReadConfigFillsDerivedPaths(t *testing.T)`
- `func TestReadConfigAcceptsCADOnly(t *testing.T)` — 只有 CAD 配置（没装 OpenModelica）也是合法配置：合并插件里两个依赖互不连坐。

### launcher.go

- `func runFreeCAD()` — runFreeCAD hands stdio to the external FreeCAD MCP process. There is no
- `func freecadEnv(extra []string) []string` — freecadEnv keeps the environment the old plugin.md declared, unless the user
- `func freecadHint(reason string) string`

### main.go

- `func main()`
- `func runOMEdit()` — runOMEdit proxies the modelling side. Any startup problem becomes an empty
- `func stub(instructions string)` — stub serves an empty MCP tool list and exits when the client closes stdin.
- `func fail(err error)`

### omedit.go

- `func omeditIniCandidates() []string` — omeditIniCandidates lists config locations in priority order. OMEdit writes
- `func ensureMCPSection(content string, port int) (string, bool)` — ensureMCPSection makes `[modelContextProtocol]` present and correct.
- `func sortStrings(values []string)`
- `func ensureMCPSectionFile(port int) (path string, changed bool, err error)` — ensureMCPSectionFile applies ensureMCPSection to the first existing ini,
- `func ensureMCPSectionFileIn(candidates []string, port int) (path string, changed bool, err error)` — ensureMCPSectionFileIn is the testable form: candidates are injected so the
- `func mcpURL(port int) string`

### omedit_run.go

- `func omeditRunning() bool` — omeditRunning reports whether an OMEdit process exists. We need it to tell
- `func launchOMEdit(cfg Config) error` — launchOMEdit starts the GUI detached so it outlives this bridge process.
- `func waitReady(port int, timeout time.Duration) error` — waitReady polls the MCP endpoint until it answers or the deadline passes.
- `func ensureReady(cfg Config, timeout time.Duration) error` — ensureReady makes the MCP endpoint usable: fix the ini, start the GUI when

### omedit_test.go

- `func TestEnsureMCPSectionCreatesSection(t *testing.T)` — 空文件：追加完整节。
- `func TestEnsureMCPSectionIdempotent(t *testing.T)` — 幂等：同一份内容再跑一次必须完全不变、且 changed=false。
- `func TestEnsureMCPSectionPatchesInPlace(t *testing.T)` — 已有节：只补缺失/改错值，不动其他键与其它节。
- `func TestEnsureMCPSectionFileTargetsExistingIni(t *testing.T)`

### probe.go

- `func systemProbeEnv() probeEnv`
- `func (e probeEnv) probe() (Config, error)` — probe looks for an OpenModelica installation, in order:
- `func (e probeEnv) candidates() []string`
- `func (e probeEnv) validate(home string) (Config, error)` — validate accepts only a directory that actually contains the tools we need.
- `func exeName(base string) string`
- `func dedupe(values []string) []string`

### proxy.go

- `func newProxy(cfg Config) *proxy`
- `func (p *proxy) forward(payload []byte) ([]byte, error)` — forward performs one round trip. The payload is passed through unchanged so
- `func lastSSEData(body []byte) []byte`
- `func (p *proxy) serve(in io.Reader, out io.Writer) error` — rewrite applies the allowlist and materializes images. It is a no-op for
- `func requestMethod(payload []byte) string`

### proxy_test.go

- `func testProxy(t *testing.T) *proxy`
- `func TestForwardPassesThroughAndHandlesNotification(t *testing.T)`
- `func TestServeEndToEnd(t *testing.T)`

### rewrite.go

- `func (p *proxy) rewrite(method string, req, resp []byte) []byte`
- `func (p *proxy) filterTools(resp []byte) []byte`
- `func (p *proxy) materialize(resp []byte) []byte`
- `func (p *proxy) saveImage(entry map[string]any, index int) string`
- `func toolCallName(req []byte) (string, bool)`
- `func errorResponse(req []byte, message string) []byte`
- `func sortedTools(set map[string]bool) []string`
- `func truncate(s string, limit int) string` — truncate cuts at a rune boundary so multi-byte text never ends mid-character.

### rewrite_test.go

- `func envelopeWithTools(names []string) []byte`
- `func TestToolsListFiltered(t *testing.T)` — D4：35 个工具必须被砍到白名单。
- `func TestToolCallRejectedWhenNotAllowed(t *testing.T)` — 白名单外的调用必须在桥接层就被拒绝，而不是打到 OMEdit。
- `func TestImageIsMaterialized(t *testing.T)` — D3：图片必须落盘成路径，base64 不得出现在结果里。
- `func TestTextTruncated(t *testing.T)`

### stub.go

- `func serveStub(in io.Reader, out io.Writer, instructions string) error` — serveStub answers the MCP handshake with an empty tool list. It exists so a
- `func stubResponse(payload []byte, instructions string) []byte`
- `func oneLine(s string) string`

### stub_test.go

- `func TestServeStubSpeaksMCP(t *testing.T)` — 降级面必须是一个合法的 MCP server：握手成功、工具为空、原因在 instructions 里。
- `func TestFreeCADEnvDefaultsDoNotOverrideUser(t *testing.T)` — 用户显式设置的 env 必须赢过默认值，默认值只在缺失时补。
