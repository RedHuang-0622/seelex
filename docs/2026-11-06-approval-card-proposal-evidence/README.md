# 提案十字段 + 卡片式弹层（wi-p5b-proposal）本轮证据

**权威口径**：`docs/arch/hitl-control-plane.md` §3.2 Proposal 行、§3.4 信息三档、§5 H0。
**前置**：`wi-p5-approval-truth` 已验收（`docs` 板面 `wi-p5-approval-truth` status=done），
本项在其之后复跑，不改审批通道本身（仍是既有 `ask_approve` / `awaiting_approval`，
不新增第二套审批面）。

十字段的形状事实源是 `contract/protocol/proposal.go`（`contract/approval.go` 只做再导出），
生产侧填充点 `boot/proposal.go`，卡片渲染 `gui/frontend/dist/interaction-card.js`。

## 本轮新增（§3.4 里此前没有机器可拒的那一条）

`§3.4`：*卡片上的每个论断必须标档；影响面必须是 Fact 或 Proof，不能是 Fog。*

改前：档位只以字符串前缀散落在 `lineage` / `evidence_refs` 里（`fact:` / `proof:` / `fog:`），
**影响面四格没有任何档位**，"拿推测当影响面"在契约上完全无法被拒绝。

改后：

| 位置 | 变化 |
|---|---|
| `contract/protocol/proposal.go` | 新增 `GradeFog/GradeFact/GradeProof` 三档常量；`Touches.Grades map[格名]档位`；校验：**带值的格必须标档**（缺档 → `touches.<格>.grade` 缺失），**影响面标成 fog 直接拒绝**；空着且申报 unknown 的格允许 fog（那一格没有论断） |
| `boot/proposal.go` | `permissionTouches` 给四格填档：带值的格 = `fact`（值来自这次调用的参数/预览），空着的格 = `fog`（承认说不清）。`BuildPermissionProposal` 在门内跑 `Validate()`，所以填错会当场自曝 |
| `gui/frontend/dist/interaction-card.js` | 影响面四格显示档位徽标；底部来由新增「影响面档位：命令=Fog · 路径=Fact」与「依据档位：Fact N · Proof N · Fog N」（按前缀统计）；带值格若带 fog 档（老数据）在卡面标违规，不装作读不到 |

## 判据 1：缺字段时契约显式拒绝

复跑：`go test ./contract/protocol -run 'TestProposal' -count=1 -v`（全 PASS）。

真拒绝读数（`-v` 的 `t.Logf` 原样）：

```
拒绝读数：contract/protocol: 提案十字段不完整：缺 intent（十项必填或显式 "unknown"，不许留空）
拒绝读数：contract/protocol: 提案十字段不完整：不合法 reversibility="大概能撤"（只认 reversible/irreversible/unknown）
拒绝读数：contract/protocol: 提案十字段不完整：不合法 touches.commands 标成 "fog"（§3.4：影响面必须是 fact 或 proof，不能是推测）
```

覆盖：

- `TestProposalRejectsEachMissingField`：13 个格名逐个挖空，每格都必须被点出来；
- `TestProposalAcceptsExplicitUnknown`：显式 `unknown` 合法（13 个格名全 unknown 通过）——"没填"与"承认说不清"在契约上是两件事；
- `TestProposalRequiresGradeOnDeclaredImpact` / `TestProposalRejectsFogOnDeclaredImpact` / `TestProposalRejectsGradeOutsideVocabulary` / `TestProposalAllowsFogOnUnknownImpactGrid`：本轮新增的档位判据。

生产侧不 violate 契约的证明：`boot -run TestBuildPermissionProposal` 五条全 PASS，
含新增 `TestBuildPermissionProposalGradesImpactSurface`（读数 `commands=fact / paths=fog / hosts=fog / permissions=fog`）。

## 判据 2：卡片能回答「做什么 / 凭什么 / 最坏如何 / 怎么撤」

真卡片（`boot -run TestBuildPermissionProposalFromPermissionGate -v`，来自权限门的真请求，写权限工具 `write_file`）：

```
做什么（intent）：调用工具 write_file：write_file {"path":"docs/arch/hitl-control-plane.md"}
凭什么（lineage）：fact:tool:write_file / fact:session:sess-7 / proof:args-sha256:9883fa5a5e3c945b
会碰路径（touches.paths）：docs/arch/hitl-control-plane.md
会跑命令（touches.commands）：unknown
会连主机（touches.hosts）：unknown
会用权限（touches.permissions）：unknown
最坏如何（blast_radius）：未申报具体影响面：write_file 可能改动工作区文件或外部状态；这里只有工具簇的风险档 Risk=high 作为上界近似（属推测，非事实）。
能不能退（reversibility）：unknown
怎么撤（rollback_plan）：未申报回滚方案（可逆性 unknown）。放行前的正确做法是先立可逆点：wi-p5-checkpoint 的 worktree ref + 会话 revision 一建立，本动作就能一键回到批准前。
证据（evidence_refs）：fact:tool-preview:... / proof:args-sha256:9883fa5a5e3c945b / fog:risk-label:high / fact:permission-gate:write_file
代价（cost）：1 次工具调用（write_file）；等人的窗口 2m0s，超时后默认不执行。
幂等键（idempotency_key）：tool:write_file|session:sess-7|args:9883fa5a5e3c945b
到期（expires_at，过期默认不执行）：2026-11-05T09:32:00Z
[unknown 格]：reversibility / touches.commands / touches.hosts / touches.permissions
[影响面档位]：commands=fog / paths=fact / hosts=fog / permissions=fog
```

前端同源渲染此前只有一次性脚本（`docs/2026-11-05-approval-card-proposal/card-preview.mjs`），本轮补成回归用例
`gui/frontend/dist/interaction-card.test.mjs`（`node --test`，6/6 pass）：

- `卡片一屏回答四个问题`（四问 + 影响面四格都在一屏，不折叠）；
- `unknown 格标成 unknown 且打上标记`（留空会被读成"没问题"）；
- `底部来由写明超时默认不执行`；
- `影响面与依据都带档位，且 fog 的数量可数`；
- `带值影响面标成 Fog 时卡片标违规而不是装作没看见`；
- `没有提案时不编卡`（`null`/非对象 → 不渲染，`{}` → 全格显式 unknown）。

全量前端套件：`cd gui/frontend/dist && node --test` → **tests 1079 / pass 1079 / fail 0**。

## 判据 3：超时默认不执行

`go test ./backend/limit/approval -run TestApprovalTimeoutExecutesNothing -count=1` → PASS。
该用例用计数器代表真实动作：只有拿到 `allow` 决议才 +1；80ms 等待窗口过去后审批以错误结束、
待批集合清空、计数器仍为 0（"无动作发生"）。卡面上同一句话写在底部来由：
`超时默认不执行：窗口内没人拍板，这次动作就不发生`。

## 判据 4：构建与测试

| 命令 | 结果 |
|---|---|
| `go build ./...` | exit 0 |
| `go build -tags gui ./...` | exit 0 |
| `go vet ./contract/protocol ./boot ./backend/limit/approval` | exit 0 |
| `go test ./contract/... ./boot ./backend/limit/approval -count=1` | 六包全 ok（contract 1.740s / dto 1.562s / hub 1.656s / protocol 1.567s / boot 3.751s / approval 1.467s） |
| `node --test`（`gui/frontend/dist`） | 1079 pass / 0 fail |
| `gofmt -l contract/protocol boot backend/limit/approval` | 无输出 |

## 本轮未做（如实申报，交 leader 定夺）

1. **五条固定选项**（接受 / 缩小范围后接受 / 改为只读 / 回滚 / 停止）仍未落地：现行 `Interaction.Options`
   还是 `allow / deny / always`。卡面不是加四个按钮就行——"缩小范围"要对哪一层收窄（工具参数？权限位？路径集？）、
   "回滚"要绑 `wi-p5-checkpoint` 的哪次 ref、"停止"是否连带中断在途回合，都是执行面语义，属设计决定，本轮不擅自开工。
2. **档位只对影响面四格强制**。`blast_radius` / `reversibility` / `rollback_plan` 仍靠正文自述（`blast_radius`
   的写法已含"（属推测，非事实）"），没有机器可读档位。要不要把档位扩成"每个论断一档"，需先定 blast_radius
   属于影响面还是估计——若归影响面，`boot` 对写类工具就再也开不出卡（它只能给出 Risk 近似）。
3. **`touches.grades` 是可选字段，`ProtoVersion` 仍为 4**。老读面会忽略它（卡面不显示档位 = §3.4 的信息降级）。
   是否要为这条升版，涉及"旧板子静默降级 vs 握手上报 VERSION_UNSUPPORTED"的取舍，属 leader 口径，本轮不动。
