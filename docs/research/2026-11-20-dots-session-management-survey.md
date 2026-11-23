# Dots 会话管理开源调研：OpenAI Dots 与 OpenDots，以及 SeelexDot 说法核对（2026-11-20）

状态：**调研（外部一手来源 + 仓库既有文档取证）。本文不改任何代码，不裁决产品方向。**
题目来源（用户原话）：*"关于 dots 的会话管理有没有开源的文章或者开源的仓库来说明他的管理方式，
他是怎么做到在聊天的时候做任务的？"*

配套设计稿：[`docs/2026-11-20-seelex-dot-im/plan.md`](../2026-11-20-seelex-dot-im/plan.md)
（本文只回答"dots 是怎么管的、用户说法哪些对"，不写 Seelex 的实现设计）。

---

## 0. 结论（先读这个）

| # | 问题 | 结论 |
|---|---|---|
| 1 | "dots" 有没有开源实现 | **有**：OpenAI Dots 是闭源产品（2026-09-29 发布）；开源对应物是 **CopilotKit/OpenDots**（MIT，alpha 状态的模板，非成品）。 |
| 2 | 它怎么做到"聊天的时候做任务" | 核心是三件事：**常驻代理 + 独立执行环境（自己的云电脑）+ 后台轮次**。聊天只是入口之一；工作在自己的环境里持续跑，用户关掉聊天工作不中断。 |
| 3 | 是不是"聊天会话 + 任务会话"两个会话 | **产品行为上接近，实现上两家都没有公开"两个独立会话管理器"**。OpenDots 的后台任务是**原会话里的 server-side 定时轮次**；唯一明确的双代理分离是语音场景（realtime speech 代理与 compute 代理分开）。 |
| 4 | 是不是 master/worker 双 agent | **OpenAI 只公开了委派事实**（Dot 可把重活委托给 ChatGPT Work / Codex 执行并计费）；**OpenDots 在 README 里明确把"多 Dot 群聊与自动委派"列为 further work**。master/worker 拓扑在开源界没有现成实现。 |
| 5 | 角色是怎么"工厂化"创建的 | OpenDots 用**显式配置**（每个 Dot 一份 name/role/instructions/tools 白名单），不是模板工厂；Seelex 侧的对应物是 plugin 身份包（`plugins/<name>/plugin.md`），机制等价。 |
| 6 | SeelexDot 与 OpenAI Dots 的关系 | 仓库 2026-10-13 的 SeelexDot 星形拓扑头脑风暴与 OpenAI 一个月后发布的 Dots 产品**方向收敛**（常驻高管员工 + 委派 + 星形拓扑），且 Seelex 已有的 teamwork/jobs/workunit/三域常驻正好是 OpenDots 缺失的"自动委派"基座。 |

---

## 1. "dots" 是谁：先把同名物分开

| 名字 | 是什么 | 与本题关系 |
|---|---|---|
| **OpenAI Dots** | ChatGPT 内的常驻代理产品（2026-09-29 发布，Pro/Business Premium/Enterprise 先行），驱动 GPT-6 "Astra" | **本题主对象**（闭源，只有产品面与帮助文档可取证） |
| **CopilotKit/OpenDots** | 上述产品的开源对应物：MIT 许可的"常驻 AI 同事"模板（React + CopilotKit + AG-UI + TanStack AI），自托管，可换任意 OpenAI 兼容模型 | **本题主对象**（有一手 README 可取证） |
| SeelexDot | 仓库内未裁决概念（`docs/2026-10-13-seelex-dot-a2a-star-topology/README.md`，2026-10-13 头脑风暴，代码零命中） | 用户说"dots"时的本意；与 OpenAI Dots 收敛 |
| dot-agents / DoT | 配置统一 CLI / DNS over TLS | 无关同名物，已在 [`2026-10-15-agent-remote-collaboration-protocols.md`](2026-10-15-agent-remote-collaboration-protocols.md) §1 区分，不重复 |

---

## 2. OpenAI Dots 怎么管理会话（闭源，产品面证据）

来源：官方发布公告、帮助中心、第三方机制分析（见 §7）。注意 OpenAI 未公开内部实现，以下全部是**产品行为层面**的描述。

### 2.1 会话组织：一个 Dot，多渠道汇入

- 每个 Dot 是**常驻代理**："Give it a goal, share the context, and it can keep making progress
  between conversations"——工作在**对话之间**持续推进，而不是 prompt→response→stop。
- **所有渠道汇入同一个 Dot**：ChatGPT 应用内对话、短信（Beta）、Slack、个人邮箱、电话。
  "Dots carry context across every channel"——从任何渠道接入都拿到完整上下文。
- Dot 维护持久上下文（项目、偏好、标准、当前状态）；用户可**不断抛新任务**，
  "receive new tasks without forcing the user to manage separate threads"——新任务汇入同一 Dot，
  用户不用自己开线程。

### 2.2 任务视图：In progress / Scheduled / Completed

- 桌面应用 Dot 资料页有任务分类 **"In progress, Scheduled, and Completed"**；
- 可随时 **Pause**（"You can pause it at any time"），Paused 可恢复；
- **中途干预**：在对话里补充信息或改请求；修正时"在受影响任务里直接给出期望结果和文件/链接"；
- 关键细节：**每个任务有独立对话，不会自动继承所有主对话内容**——这是最接近
  "聊天会话与任务会话分离"的官方表述。

### 2.3 执行环境与委派

- 每个 Dot 有**自己的云电脑和浏览器**，可随时打开查看与接管；
- 用户不在时做"proactive research"，该模式工具被限制为**只读**（不能发消息、改内容、控制电脑）；
- **委派**："May delegate / manage execution in ChatGPT Work or Codex"，完成后把进度/结果带回来
  继续负责；委派任务计入 Work/Codex 用量，与 Dot 本身的对话不计入 ChatGPT 限额——
  这说明**委派出去的是独立的执行单元**（有独立计量），支持"master 派发 worker"的读法；
- 第三方分析（Promptessor）的读法：结构接近 **supervisor 模式**——Dot 持有持续上下文与责任
  （supervisor），把多步执行下沉到 Work/Codex（worker 层），自己负责观察、验证（auto-review）、
  审批请求和汇报。**原文没有使用 master/worker 术语**，"teams of dots working together" 只是愿景。

### 2.4 权限与审批

- Custom rules 每条规则四选一："Take action without asking / Take action if pre-approved /
  Ask before taking action / Hand off to you"；
- 需要用户判断时 Dot **主动联系用户**（"It turns to you for decisions that need your judgment"），
  通过 ChatGPT/Slack/Teams 推审批；
- 本地电脑访问默认关闭，需显式 Allow access，可随时 Revoke。

### 2.5 结果交付

- 开发者场景：**完整 PR + 附演示视频**；产品场景：修订后的发布计划与素材草稿；
  科研场景：重跑分析、更新图表、标记需人工审核的部分；
- 结果回到任务对话与 Activity View，敏感动作走审批。

---

## 3. OpenDots 怎么管理会话（开源，一手 README 取证）

来源：`github.com/CopilotKit/OpenDots` README（2026-11-20 抓取）。状态 **alpha**，自述
"A template, not a hosted product. You run the application and configure its infrastructure."

### 3.1 架构组件

- 前端 Web app（pages / Spaces / Dots / chat）— **AG-UI** 协议 — CopilotKit runtime —
  TanStack AI — 任意 OpenAI 兼容模型；
- 每个 Dot 可有自己的 computer（OpenBot 的 container supervisor + computer service），
  隔离的浏览器/工作区，用户可随时接管；
- 语音走 WebRTC：**"Calls pair realtime speech with a separate compute agent, so the conversation
  can continue while longer work runs"**——通话代理与干活代理是**两个 agent**；
- Slack 走 Channels SDK（在 thread 里 mention 一个 Dot，它就在该 thread 接手）；
- 凭据留在 server 侧（"Credentials stay on the server"）。

### 3.2 会话与持久化（最重要的差异点）

- 会话用 **CopilotKit Threads**，**每页面 × 每专家一个独立 conversation**（"a separate conversation
  for each page and specialist"）；
- **OpenDots 没有独立的会话 SQLite 存储**："OpenDots has no standalone SQLite conversation store.
  SQLite stores pages, workspace metadata, and thread bindings separately"——对话线程存在配置的
  CopilotKit Intelligence 部署里；
- 后台任务的形式：**"Scheduled server-side turns in their original conversation, with pause and
  retry controls"**——后台工作是**原会话里的定时轮次**，不是另开任务会话；worker 中断后标记
  Interrupted，需显式 Retry；
- 文档工作区是 Spaces/Pages（带可视化编辑器），每页可挂一个 Dot 聊天。

### 3.3 任务派发：没有 master/worker

README 原文（局限自述）：

> "Specialist Dots have separate roles and conversations; **multi-Dot group conversations and
> automatic delegation are further work.**"

即 OpenDots 今天没有 master→worker 自动委派；用户直接和某个 specialist Dot 对话。工具接线是
**MCP**（"Give a Dot tools from any MCP server"），写操作要过审批卡（Approve & run）。

### 3.4 角色机制：显式配置，不是工厂

- "Give each Dot a name, role, instructions, and permitted tools"——每个 Dot 一份显式配置；
- 权限按 Dot 粒度设置（浏览器/文件/shell 白名单、MCP toolkit slug 限制）；
- Memory 是用户管理的偏好（permitted Dots 可用）；"Automatic Learning" 把对话转成可复用技能
  （审核发布后自动加载）。

---

## 4. 用户说法逐条核对

| # | 用户说法 | 判定 | 依据 |
|---|---|---|---|
| 1 | 有"和用户聊天的会话管理"+"派发任务完成的会话管理"两个管理面 | **方向正确，但不是字面事实**。OpenAI 侧"每个任务有独立对话"（帮助中心）+ 委派单元独立计量，说明任务确实有独立上下文；OpenDots 侧后台任务是原会话的 server-side 轮次。两家都没有公开"两套会话管理器"的实现。 | §2.2、§3.2 |
| 2 | master agent 负责聊天 + 派发；worker 负责干活 + 反馈结果 | **与产品行为一致，但两家都没开源这个实现**。OpenAI 的委派事实（Work/Codex 独立计量）+ 第三方 supervisor 读法支持这个模型；OpenDots 明说 automatic delegation 是 further work。 | §2.3、§3.3 |
| 3 | worker 结果包括 worktree rebase、设计文档等，交 master 转呈用户 | **OpenAI 对应物是"完整 PR + 视频/文档"交付到任务对话**；worktree/branch 机械是 Seelex 自己的延伸（对齐 teamwork D9：版本管理一律走 git）。 | §2.5 |
| 4 | master 复用 teamwork 的 A2A 链路 | **成立**（Seelex 侧事实）：teamwork 的 jobs 作业面 + `WorkerRequest` + `ConversationSessionRef{main|subagent|teammate}` 就是现成的 leader→worker 链路；DS-A2A 是另一条 EXEC/ADVISOR 不对称协议，不冲突。 | 仓库代码（见设计稿 §5） |
| 5 | master 是 seelex 的 MCP 使用者 | **当前不成立，是缺口**：Seelex 今天只有 MCP client（`config/mcp.yaml` 加载外部 server），没有把自身能力暴露成 MCP server 的面；对外暴露走 hub 自有帧协议。走 MCP 路线需要新建 server 面（2026-10-13 头脑风暴 Q-A 已点名）。 | 仓库代码 |
| 6 | master 位于 frontends 层、是 IM 聊天系统 | **要修正**：按仓库常驻口径（`docs/2026-11-09-residency-and-startup`），frontend 是可随时生灭的驱动；master 的 agent 循环必须放**常驻域**（sessiond 会话宿主），IM 连接器才是 frontend 驱动。"IM 聊天系统"作为产品形态成立，作为进程定位不成立。 | 设计稿 §2、§6 |
| 7 | 工厂模式按命名+提示词创建不同角色，本质一致，差异在会话管理的 plugin | **成立且 Seelex 已有机制**：`plugins/<name>/plugin.md` front matter（include/exclude/mcp_servers）+ 正文提示词 + 技能目录注入，就是"身份包工厂"；OpenDots 的等价物是 per-Dot 显式配置。 | §3.4、仓库 `plugins/README.md` |
| 8 | master 获取并异步解析多媒体，发送图片/文档 | **产品对齐**：OpenAI 侧文件/照片经对话附件进入，结果交付含视频/文档；Seelex 侧 `driver/port` 已有 ComposerMedia 面与审批事件面，异步解析可作为 master 的后台工具（对齐"proactive research 只读后台"思路）。 | §2.2、§2.5 |

**总判定**：用户的架构直觉与 OpenAI Dots 的产品形态高度一致，且比开源的 OpenDots 走得更远
（OpenDots 没做自动委派）。需要修正的两处：①"两个会话管理"应理解为**同一会话账本下的两种
会话类别**（主聊天 vs 任务作业），不是两套管理器；②"master 在 frontends"应修正为
**master 在常驻域、IM 连接器在 frontend 驱动域**。

---

## 5. 对 Seelex 的含义

1. **空白点即机会**：master→worker 自动委派 + IM 常驻入口，开源界（OpenDots）没做，闭源界
   （OpenAI）不可自托管。Seelex 的 teamwork/jobs/workunit/worktree/三域常驻正好是这套东西的
   地基——SeelexDot 不需要发明新协议，需要把既有件**装配**成产品形态。
2. **协议基线不动**：DS-A2A v0.1（`docs/2026-09-07-seele-a2a-framework-req/ds-a2a-protocol.md`）
   仍是唯一权威 A2A 协议；dots 的 master/worker 链路复用 teamwork 作业面，不改 DS-A2A 信封。
3. **待拍板继承**：2026-10-13 头脑风暴的 Q1–Q6（Dot/Role 关系、邮箱 transport 还是身份、
   发布边界、凭据层能力、missing_bit 语义、桌面互斥）在设计稿 §9 继续有效，其中 Q4
   （凭据是能力的物理载体）与 Q5 直接影响 dots worker 的权限装配。
4. **OpenDots 的反面教训可抄**：它把后台工作放在"原会话的定时轮次"，代价是任务上下文与聊天
   上下文互相污染、无法独立压缩与预算；Seelex 的 teammate/subsession 一件一进程/一会话的模型
   在这一点上更干净，设计稿把"任务会话独立"作为显式选择。

---

## 6. 术语速查（设计稿沿用）

| 词 | 本调研中的含义 |
|---|---|
| Dot | 一个常驻代理实例（OpenAI/OpenDots/SeelexDot 三处通用） |
| master | 仓库语境 = Dot 的常驻主会话（聊天入口 + 派发者）；OpenAI 未用此词 |
| worker | 委派执行单元（OpenAI=Work/Codex；OpenDots=无；Seelex=teammate/subsession） |
| Activity View | OpenAI 的后台工作观察面；Seelex 对应物 = workunit/teamwork 投影 |
| AG-UI / Threads | OpenDots 的前后端协议与会话单位；Seelex 对应物 = driver/port + ConversationSessionRef |

---

## 7. 来源清单（均 2026-11-20 抓取）

1. OpenAI，*Introducing dots*：<https://openai.com/index/introducing-dots>
2. OpenAI Help Center，*Getting started with your dot*：<https://help.openai.com/en/articles/20001530-getting-started-with-your-dot>
3. CopilotKit/OpenDots 仓库 README：<https://github.com/CopilotKit/OpenDots>
4. CopilotKit 博客，*Introducing OpenDots*：<https://www.copilotkit.ai/blog/introducing-opendots>
5. Promptessor，*OpenAI Dots: How It Works, Features & Use Cases*：<https://promptessor.com/blog/openai-dots>（第三方二手整理，文中自认"OpenAI has not published every internal implementation detail"）
6. DataCamp，*OpenAI Dots 中文详解*：<https://www.datacamp.com/zh/blog/openai-dots>
7. 仓库内对照文档：`docs/2026-10-13-seelex-dot-a2a-star-topology/README.md`、
   `docs/2026-09-07-seele-a2a-framework-req/ds-a2a-protocol.md`、
   `docs/research/2026-10-15-agent-remote-collaboration-protocols.md`、
   `docs/2026-11-09-residency-and-startup/README.md`、
   `docs/2026-11-08-subsession-isolation/HANDOFF.md`
