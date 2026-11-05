# contract/hub

## 生态位

控制板（`seelex-hub`）、驱动（GUI/TUI/bot/debug）与会话宿主（`seelex-sessiond`）之间的**线协议契约**：
身份、写权、观察者、会话索引项、错误码、方法名，以及 JSONL 帧编解码。

依赖方向：只依赖 Go 标准库，**不得 import `backend/` 或 `application/`**（契约不反向依赖实现）。
实施依据：`../../docs/arch/session-split-implementation-spec.md` §1（D9/D10/D15/D16/D25）与 §3；
背景理由见 `../../docs/arch/control-board-and-driver-api.md`。

## 形状（§3 冻结项，逐字实现）

| 文件 | 内容 |
|---|---|
| `version.go` | `ProtoVersion`（值不在这里重写：唯一版本事实是同文件末尾常量 + 版本史）：帧头 `v`、`HubUPID.ProtoVersion`、endpoint 文件的 `proto_version` 只用这一个常量（D25） |
| `identity.go` | `UPID{SessionID,Epoch,PID,StartedAt}`、`HubUPID{InstallID,PID,StartedAt,BootID,ProtoVersion}`、`Lease{SessionID,Epoch,UPID,ExpiresAt}` + 校验（D9/D10） |
| `sessionid.go` | 根会话/派生执行会话的线上身份判据；`session.list` 隐藏派生行，索引仍保留路由项。 |
| `host.go` | `host.register` / `host.heartbeat` 的请求与回执唯一线上形状，带 Validate。 |
| `lease.go` | 宿主租约时长与续租节奏的唯一常量：`LeaseTTL`、`HeartbeatInterval`。 |
| `p1_reads.go` | P1 分组读面的请求/回执形状：tool record、tool reference、role session。 |
| `p1b_reads.go` | 账户非秘密读/选择形状与 `workspace.read{op}` 聚合形状。 |
| `board.go` | `SessionState` 六态、`BusyReason` / `PinReason` 五条不可淘汰理由（D14）、`ObservationFilter`、`Observation`、`SessionEntry` |
| `errors.go` | 13 个协议错误码 + `ProtocolError{code,message,remedy,data}`；本地拒绝码 `UNKNOWN_METHOD` 不在 13 个之内 |
| `methods.go` | §3 四张表的方法常量与方向查询（驱动↔板、宿主↔板），未知方法一律拒绝 |
| `frame.go` | 一行一条 JSON：`v/id/method/params/result/error`；未知字段忽略、未知方法显式拒绝、`MaxFrameBytes = 4MiB` |

## 判据（`go test ./contract/hub/...`）

- `TestUPIDUniquenessIsFourSegment`：四段联合唯一（同 PID 不同 `StartedAt` 是两个身份）；
- `TestHubUPIDValidateRejectsMissingBootID`：缺 `boot_id` 返回 `ErrMissingBootID`；
- `TestDecodeFrameIgnoresUnknownFields` / `TestDecodeFrameRejectsUnknownMethod`：未知字段忽略、未知方法拒绝；
- `TestErrorCodesMatchSpecTable`：13 个错误码与 §3 逐字一致（表驱动，顺序也一致）；
- `TestVersionHistoryIsSingleTruth`：版本史的每个版本号只一条、`ProtoVersion` 等于最大版本号、版本号从 1 起连续无跳号（两个 Work Item 并发各自把上一版升到同一个号时立刻红）。
- `TestFrameJSONLRoundTrip`：中文与 64KB 长字段往返一致；
- `TestMethodTablesMatchSpec` / `TestSessionEntryVocabularyAndValidation` / `TestLeaseValidation`：词表与自身一致性。
- `TestProtoVersionRejectsOldClientsWithVersionUnsupported`：当前帧可用、**上一档也必须被拒**（按常量推导历史版本，不写死列表）；
- `TestSubsessionSummaryUpdatedAtOmitsNilKey`：`SubsessionSummary.UpdatedAt`（`*time.Time`）nil 时不落键——零值时刻不许出现在回执里；
- `TestSessionEntryCloneCopiesSubsessionUpdatedAt`：`SessionEntry.Clone` 连指针字段一起深拷贝（锁外返回的副本不许与索引共用时刻）。
- `TestHostRegisterContractRoundTripAndValidation` / `TestHostHeartbeatContractRoundTripAndValidation`：
  四类 host 形状的 JSON 往返、nil `parent` 不落键与基础校验。
- `TestDerivedSessionIDVocabulary`：根会话与派生执行会话的线上身份词表；`session.list`
  隐藏派生项，索引与路由仍保留。
- `TestUPIDParseKey`：`UPID.Key()` 的严格四段解析；空段、错误 epoch/PID/时间和前后空白全部覆盖。
- v9 新增 `goal.pause` / `goal.continue`；v10 批量新增
  `tool_record.board`、`reference.tool_result`、`role_session.read`；v11 新增
  `account.list/select/balance` 与 `workspace.read`。这些方法都只经
  `host.invoke` 落到 sessiond owner；账户凭据字段不进入线上形状。

## 不做什么

- 不做线程/队列/重放（P1 `wi-p1-push`）；不做 lease 持久化与 epoch 上浮（`wi-p0-lease` 的 store 侧）。
- 不定义对外 Thread/Turn/Item 抽象（D8：本轮只做内部协议）。
- 不发放权限：权限判定仍在宿主侧（`contract/approval.go` 那条链），本包只描述"谁有权写"。
