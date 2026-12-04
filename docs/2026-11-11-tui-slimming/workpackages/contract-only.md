# 工作包 M4：tui contract-only（kernel/event 出闭包）

批次: docs/2026-11-11-tui-slimming/（方案 plan.md M4 节；**决策 4：授权按改动面自动选路线**）
前置: M3b 根包退役与构建切换已冻结验收
执行器: opencode 单车道一波流 | token 预算 ~200k | 领域: tui/ 内部订阅形状

## 目标

`./tui` 闭包中唯一的引擎包 `kernel/event` 出闭包，`TestTUIClosureIsContractOnly`（M0 落盘）转绿。wire 契约零变化（golden 钉住），TUI 行为语义零变化（事件流仍同源同序）。

## 文件车道（独占）

| 文件 | 操作 |
|---|---|
| tui/dependencies.go | 修改（EventReader 接口按选定路线改造；:11 与 :66-75 的「没有搬」判据注释同步更新） |
| tui/driver_events.go | 修改（订阅/重放/replay-watermark 逻辑随路线改造） |
| tui/ 内消费 event.Subscription / event.Event 的全部文件（先 grep 确认：live_events.go、stream.go、state.go 等，以实际 grep 为准） | 修改 |
| tui/*_test.go 中引用 kernel/event 的测试 | 同步修改 |
| docs/2026-11-11-tui-slimming/devgoal流程.md | 只许追加「M4 路线选择登记」一节（见交付格式） |

## 禁止触碰

- contract/、kernel/、driver/（port 与 hubclient 只读——它们的形状是改造的约束面，不是改造对象）
- boot/、infra/、entry、scripts/、根文件、其它 test/
- git commit / push 一律禁止

## 路线选择协议（决策 4 授权自动选，先测后选、登记证据）

**第一步（必须先做）**：实测改造面——grep `event.Subscription|event.Event|\.Events\b|Subscribe(` in tui/，列出每个消费文件与消费点数，写成选路证据。

**第二步（按下面判据选）**：
- **路线 A（推荐）：port.Observations 观察面**。EventReader 改吃 `port.Observations`（driver/port/port.go:252 `Observe(ctx, ObservationOptions) (<-chan Push, error)`；:97 ObservationOptions；:128 Push）。GUI 侧已证明同一条板侧协议两种消费者都成立（双观察者测试）。判据：改造面 ≤ 6 个文件且订阅/重放/replay-watermark 逻辑可以在 DriverClient 内部完成 Push→内部事件的等价映射（wire 语义零变化）。
- **路线 B（兜底）：allowlist 特例**。保留 kernel/event，`TestTUIClosureIsContractOnly` 的 allowlist 登记特例 + 在 devgoal流程.md 写明「活对象行为、非 wire 契约」的入档理由与死亡条件（何时必须重开：如 kernel/event 语义变化波及 TUI、或产物闭包需要进一步收缩）。判据：改造面 > 6 个文件，或重放/水位逻辑需要复制（触犯 §8 单一实现）。

**红线约束（两条路线共同）**：
1. **hubclient 每连接只允许一个观察者**——`Observe` 注册次数语义逐字保留（一次注册，DriverClient 内部扇出）。
2. event.Subscription 是活对象（channel + 三个闭包，dependencies.go:68 注释）——替换时取消/关闭语义（谁关 channel、Ack 何时调）必须显式写进新代码注释，不得泄漏。
3. wire 零变化：contract/protocol 与 contract/dto 不动；GUI 侧 golden 不动。
4. 不许新增适配层把 kernel/event 包一层继续用（那不是出闭包，是改名）。

## 非显然事实

- `contract/protocol` 目录包声明名是 `model`，import 需显式别名 `protocol`。
- DriverPortSet.Observations 已由 entry 接线（boot/frontendapp/entry/split_tui_dependencies.go），tui 不缺端口，缺的是内部消费形状。
- tui/driver_events.go:9 注释记录了「一次注册」约束的来源——改造时保留该注释的语义。
- 测试纪律：`test/` 包 TestMain 以仓库根为 cwd；tui 包内测试随包走。
- AGENTS §8.7 红灯先行：若发现「同一判据两处实现」类漂移缺陷，先写红测复现再修——本波以 M0 门禁为红灯。

## 验证命令（交付证据必附）

```bash
# 闭包门禁转绿（路线 A）或按特例登记转绿（路线 B）
go test ./test/ -run "TestTUIClosureIsContractOnly" -count=1
go list -deps ./tui | grep "seelex/"   # 交付里贴真实闭包清单
# 行为面全绿
go test ./tui/... -count=1
go test ./test/ -run "TestTUI" -count=1 && go test -tags tui ./test/ -run "TestTUI" -count=1
go test ./test/ -run "TestRuntimeTopologyBaseline|TestTUIProductEntryHasNoSiblingFrontends" -count=1
gofmt -l tui/ && go vet ./tui/... && go build -tags tui ./...
```

## 交付格式（写回 docs/2026-11-11-tui-slimming/agent-logs/contract-only/output.md）

1. **路线选择登记**：选了 A 还是 B + 改造面实测数据（文件×消费点表）+ 判据引用
2. 路线 B 时：allowlist 特例入档文案 + 死亡条件（同步追加到 devgoal流程.md）
3. 验证命令输出（含最终闭包清单）
4. 改动文件清单 + 删除/合并的重复实现清单（§8.6 交付证据）+ 未触碰声明
5. 取消/关闭语义的新注释位置（文件:行）
6. 阻塞与未决语义（如有）

## 红线

- 不 commit、不碰车道外文件、wire 不动
- 观察者注册次数语义、重放/水位语义逐字保持；拿不准就停标上报，不得猜
