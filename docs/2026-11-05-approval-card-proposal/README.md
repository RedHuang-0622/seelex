# wi-p5-proposal：审批卡片十字段 + 卡片式弹层

里程碑 `p5-hitl` · 一次工作包记录（证据在第一行，判据在最后）。

## 0. 一句话

把审批从"允许执行 X 吗"升级成**一张能一句话拍板的卡**：契约层强加 HITL 十字段
（`docs/arch/hitl-control-plane.md` §3.2 / §5 H0），缺格直接拒绝；生产侧由权限门
手里的真实请求把格子填满（取不到的显式 `unknown`）；GUI 弹层把四问摆在选项之上；
超时仍然**默认不执行**。

## 1. 改了什么（按层）

| 层 | 落点 | 内容 |
|---|---|---|
| 契约形状 | `contract/protocol/proposal.go`（新，250 行） | `Proposal` 十字段 + `Touches` 四格 + `Validate`（逐项报缺）+ `Unknown` 词表 + `ExpiredAt` |
| 契约载体 | `contract/protocol/state.go` | `Interaction.Proposal *Proposal`（+1 行，`nil` = 老调用方没带） |
| 契约入口 | `contract/approval.go` | `ApprovalRequest.Proposal` + `Validate()` + `ErrProposalMissing`；`Proposal`/`Touches` 别名（不造第二份形状） |
| 端口透传 | `backend/limit/approval/broker.go` | 请求的提案原样进 `Interaction`（放行/拒绝/超时判定一字未动） |
| 线上投影 | `contract/hub/read.go`、`boot/hub_approval.go` | `InteractionView.Proposal json.RawMessage`（板子只搬运不解释，`contract/hub` 仍只依赖标准库） |
| 协议版本 | `contract/hub/version.go` | `ProtoVersion 3 → 4`（版本史写了"为什么不升不行"） |
| 生产填充 | `boot/proposal.go`（新）+ `boot/permission.go` | `BuildPermissionProposal`：工具名/参数 JSON/预览/风险档 → 十字段；`NewPermissionBridge` 开卡前过 `Validate`，不齐就**不开卡**（返回错误 = 调用被拒） |
| 卡片渲染 | `gui/frontend/dist/interaction-card.js`（新）+ `index.html` + `app.js` | 四问（做什么/凭什么/最坏如何/怎么撤）+ 四格影响面 + 证据档位 + 来由与"超时默认不执行" |

口径三句话：
- **必填或显式 `unknown`**：空字符串=漏填（拒绝），`"unknown"`=申报者承认说不清（通过，但卡面上必须标出来）。
- **能取到的必须是客观事实**：路径取自调用参数 JSON；可逆性只对只读白名单写 `reversible`，其余一律 `unknown`；不用 `Risk` 档冒充"最坏会怎样"（那是 Fog）。
- **提案不改判定**：broker 的超时/放行逻辑零改动。

## 2. 判据 1：缺字段时契约显式拒绝（贴拒绝错误）

```
$ go test ./contract/ -run TestApprovalRequest -v
--- PASS: TestApprovalRequestWithoutProposalIsRejected
    approval_test.go:29: 拒绝读数：contract: 审批请求缺少十字段提案（intent/lineage/touches/blast_radius/
      reversibility/rollback_plan/evidence_refs/cost/idempotency_key/expires_at 必填或显式 "unknown"）
--- PASS: TestApprovalRequestWithIncompleteProposalIsRejected
    approval_test.go:48: 拒绝读数：contract/protocol: 提案十字段不完整：缺 lineage, touches.paths,
      touches.commands, touches.hosts, touches.permissions, blast_radius, reversibility, rollback_plan,
      evidence_refs, cost, idempotency_key, expires_at（十项必填或显式 "unknown"，不许留空）
```

逐项挖空也有用例（`contract/protocol/proposal_test.go`，13 个子用例，每一项都要求错误里点出那一格），
另有两个反向用例：词表外的 `reversibility`（`"大概能撤"`）被拒、拼错的格名（`"path"`）不算"申报过了"。

## 3. 判据 2：卡片能回答四问（贴一张真卡片）

下面这张**不是手写样例**：字段来自 `boot.BuildPermissionProposal` 对权限门真请求
（`write_file {"path":"docs/arch/hitl-control-plane.md"}`，Risk=high，窗口 2m）的输出，
由卡片的渲染函数 `approvalCardLines` 打出（与界面用同一批字段、同一个顺序）。

```
$ node docs/2026-11-05-approval-card-proposal/card-preview.mjs
做什么：调用工具 write_file：write_file {"path":"docs/arch/hitl-control-plane.md"}
凭什么：fact:tool:write_file · fact:session:sess-7 · proof:args-sha256:9883fa5a5e3c945b
最坏如何：未申报具体影响面：write_file 可能改动工作区文件或外部状态；这里只有工具簇的风险档 Risk=high 作为上界近似（属推测，非事实）。
能不能退：unknown  ← unknown
怎么撤：未申报回滚方案（可逆性 unknown）。放行前的正确做法是先立可逆点：wi-p5-checkpoint 的 worktree ref + 会话 revision 一建立，本动作就能一键回到批准前。
会跑命令：unknown  ← unknown
会碰路径：docs/arch/hitl-control-plane.md
会连主机：unknown  ← unknown
会用权限：unknown  ← unknown
证据：fact:tool-preview:write_file {"path":"docs/arch/hitl-control-plane.md"} · proof:args-sha256:9883fa5a5e3c945b · fog:risk-label:high · fact:permission-gate:write_file
代价：1 次工具调用（write_file）；等人的窗口 2m0s，超时后默认不执行。
到期：2026-11-05T09:32:00Z
幂等键：tool:write_file|session:sess-7|args:9883fa5a5e3c945b
来由：超时默认不执行：窗口内没人拍板，这次动作就不发生；本卡到期 2026-11-05T09:32:00Z；可逆性未申报——放行前建议先立可逆点。
```

四个问题逐条对上：**做什么**=intent（+四格影响面）、**凭什么**=lineage（带 fog/fact/proof 档）
+证据、**最坏如何**=blast_radius + reversibility、**怎么撤**=rollback_plan。
写工具那三格是 `unknown`——**这是要给人看的事实**，不是没填：权限门手里没有"这条命令会改哪些
路径之外的什么"的客观事实，编一个"大概不会出事"才是真危险。

同一张卡在界面里的样子：`gui/frontend/dist/interaction-card.js` 的 `approvalCardHtml`
（四问在上、四格与证据在下、来由在底），由 `app.js:renderInteraction` 在选项按钮**之前**渲染；
提案缺席时走 `approvalCardMissingHtml`，明写"本卡没有提案"，绝不拿 question/preview 凑。

接线判据（不是"代码写了但没接上"）：`boot/permission_bridge_proposal_test.go` 走真 broker + 真
桥接器，在等窗口里从 `broker.Pending()` 读出那张卡逐格核对，再由测试点 `allow` 收尾。

## 4. 判据 3：超时默认不执行（贴超时后的读数）

```
$ go test ./backend/limit/approval/ -run 'TestApprovalTimeoutExecutesNothing|TestApprovalResolveExecutesOnce' -v
--- PASS: TestApprovalTimeoutExecutesNothing
    broker_proposal_test.go:77: 超时读数：err=context deadline exceeded option="" 动作次数=0 待批余量=0
--- PASS: TestApprovalResolveExecutesOnce
```

- 超时后 `Request` 返回 `context.DeadlineExceeded`，`OptionID` 为空——**没有替人放行**；
- 工具侧计数器（只有拿到 `allow` 才 +1）保持 0，待批集合回落到 0 笔；
- 反面对照（人真的点 allow）计数器 +1，证明上面那个 0 不是计数器坏了。

`ExpiresAt` 与此同源：`expires_at = 开卡时刻 + 超时窗口`，`Proposal.ExpiredAt(now)` 过期即判不执行
（`expires_at=unknown` **不算**过期——解析不出时间不许冒充到期）。

## 5. 判据 4：构建与测试

```
$ go build ./...                        # 0
$ go build -tags gui ./...              # 0
$ go vet ./contract/... ./boot/... ./backend/limit/approval/...   # 0
$ go test ./contract/... ./boot/... ./backend/limit/... \
         ./application/hub/... ./application/decision/...        # 除下列基线红外全绿
ok  contract/hub · contract/protocol · contract/dto
ok  boot · backend/limit/{approval,gate,policy,overlay,accountwindow}
ok  application/hub · application/hub/server · application/decision
ok  gui（4.6s）· application/assembly/integration -run 'Approval|Interaction'
```

`./test/` 整包**不是全绿**，但四个失败逐一在基线 `47dceb9b`（本轮提交的父提交）上
复现过——不是本轮引入的：

| 失败用例 | 基线复现 | 性质 |
|---|---|---|
| `TestInfraImportsStayOutOfBusinessLayers` | 是 | `infra/hub/main.go` import 了 `kernel/limit`（`d4c2238a` 引入），本轮未触碰 infra |
| `TestEnsureConfigFileSeedsDefaultThenReadsIt` | 是 | 内嵌默认档与仓库 `config/seelex.yaml` 不是逐字节相同，本轮未触碰 config |
| `TestTwoRunningViewThirdThenSwitchedFinishesCold` | 是 | 冷恢复状态机（cold C status=idle want restoring），本轮未触碰会话生命周期 |
| `TestSessiondHostRunsTurnAndPushesContinuousTimeline` | 否（**flaky**） | Windows 上 `data/sessiond/inflight/*.json` 句柄竞争（"being used by another process"），单跑即过 |

（基线核对方式：`git worktree add --detach tmp/baseline-check 47dceb9b` 后在那边跑同一批用例，
三个 `--- FAIL` 原样复现；核对完 worktree 已删除。）


## 6. 已知边界（如实标注）

0. 提交号：`0f98326c`（本工作包的全部代码与文档）；本 worktree 的 `post-commit` 按
   `scripts/build-dev.sh` 的联动口径**跳过了产物重建**（linked worktree 不重建 `dist/bin`），
   所以四产物要在合并回 main 后由那边的 post-commit 重建，本轮不假装"产物已更新"。

1. **`contract/protocol/state.go` 1353 > 1233**：本轮为承载提案加了 **1 行**（字段 + 尾注），
   该文件在基线就已是红灯（1352），未改预算表。真正的解法是把 `state.go`（1353 行）拆开，
   那是独立工作项，不在本轮范围。
2. **`contract/ports.go` 633 > 629、`runtime.go` 1036 > 1024、`runtime_role_turn.go` 800 > 783、
   `policy.go` 564 > 545、`worktree_manager.go` 1438 > 1153、`TestBM005 runtime_tool_epoch.go`**：
   均为**本轮未触碰**的基线红灯（与 `docs/arch/session-split-implementation-spec.md` 的债表一致）。
3. **`ProtoVersion 3 → 4`**：按 `boot/hub_approval.go` 与 `version.go` 的既有口径"扩进审批面必须
   同步升版"执行（理由与 v3 同一把尺：旧板子读不懂 `proposal` 会渲染出有按钮没证据的卡）。
   版本史已写清；旧客户端（1/2/3）全部 `VERSION_UNSUPPORTED`，用例覆盖面反而变宽。
4. **只有两个生产入口填提案**：权限门（`NewPermissionBridge`）与 hub 投影。其余老调用方
   （TUI 夹具、`e2e/scenario`、进程内旧面）仍可开**无提案**的卡——契约允许 `Proposal=nil`，
   读面如实显示"本卡没有提案"。要不要把它们也堵死，取决于 TUI 卡片面（`wi-p6-tui-knobs`）落地顺序。
   权限门这条**真路径**是堵死的：提案生成失败/校验不过 → 不开卡 → 工具不执行。
5. **`evidence_refs` 的档位是字符串前缀**（`fog:` / `fact:` / `proof:`），不是枚举字段：
   批次落点与 `dto.DecisionEvidence.Grade` 对齐（`application/decision`），没在本轮新增第二套词表。
6. **未做实机验证**：卡片外观只做了渲染函数与数据面自检（`node` 打文本 + HTML 片段长度），
   没有在真 GUI 窗口里截图——按红线不代跑 GUI。
