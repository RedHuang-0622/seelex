package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/store/internal/filelock"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// lease_epoch.go — 每会话写权 epoch 的持久行（实施规格 §1 D9/D12、§4 wi-p0-lease）。
//
// 一句话：**epoch 必须是磁盘上的事实，且只能在"读-改-写"的互斥临界区里 +1**。
//
// 落点：`<sessions-json 根>/lease/session-<hash(session_id)>/lease_epoch.json`
//
// 为什么不是 `project-<ph>/session-<sh>/metadata/` 里：现有会话树的物理路径是
// (project_id, session_id) 两级，而控制板侧只以 session_id 寻址 —— `contract/hub`
// 的 `SessionEntry` 不带 project_id，`LeaseArbiter` 端口的每个方法也只有 sessionID。
// 把 epoch 放进项目子树会逼 hub 在拿租约前先知道 project，或者退化成"扫目录猜项目"；
// 后者在同一个 sessionID 出现在两个项目下时会选中错的那一行，而 **epoch 选错就等于双写**
// —— 那正是 D12 要防的事。因此这里是**同一个 data root 内**的 per-session 目录，
// 与既有 `project-*` 平级、复用既有 `session-<hash>` 命名；root 只由 `Config.Path`
// 决定（`Config.Normalize` → `<defaultPath>/sessions-json`），没有第二个可配置路径，
// 也就没有第二套数据根。
//
// 跨进程为什么安全（这是本文件的唯一硬承诺，四条缺一不可）：
//  1. **互斥落在 OS 文件锁上，不在进程内存里**：每个会话一把 `<dir>/lease_epoch.lock`，
//     临界区是"取独占锁 → 读行 → 改行 → 发布 → 放锁"。文件锁由内核记账、随句柄关闭
//     （含进程被 kill）自动释放，所以不需要"锁文件存在即持有"那种需要判活的设计，
//     也就没有 PID 复用窗口（D10 明确禁止用 PID 判活）。
//  2. **分配依据每次从盘上读**：进程不得缓存"我见过的最大 epoch"再据此分配；
//     唯一依据是锁内读到的行。于是"失去写权又重新当选"的进程不会发出重复 epoch
//     （D9 的 `max(store, 内存)` 上浮在这里退化成纯读盘：盘上永远不小于内存）。
//  3. **发布是整行替换**：临时文件 → `Sync` → `rename`。读者要么看到旧整行、要么看到
//     新整行，绝不会读到半行 JSON；`Sync` 让"epoch 已加但没落盘"的窗口在掉电下关闭
//     （模块 head 容忍 OS 刷页，epoch 不容忍：丢一次自增就是两个宿主同 epoch）。
//  4. **单调性由库自己兜底**：`Update` 拒绝任何让 `epoch` 变小的改写（`ErrLeaseEpochRegressed`），
//     所以即使调用方的语义写错，也不会把 epoch 退回去。
//
// 边界：这把锁**只管 epoch 行**，不等于"同会话只有一个写者"；写权结论由
// `LeaseArbiter`（lease + epoch）给出，D12 明确不靠文件锁做双写防护。

const (
	// leaseEpochSchemaVersion 是行文件的 schema 版本：加字段不升版本，改语义必须升。
	leaseEpochSchemaVersion = 1
	// leaseEpochDirName 是与 `project-*` 平级的租约子树（同一 data root 内）。
	leaseEpochDirName = "lease"
	// leaseEpochFileName 是每会话一行的 epoch/持有者快照。
	leaseEpochFileName = "lease_epoch.json"
	// leaseEpochLockName 是该行读改写临界区的 OS 文件锁（不是"锁文件存在即持有"）。
	leaseEpochLockName = "lease_epoch.lock"
)

// 判定为损坏而不是"没有租约"：把读不懂的行静默当 0 会让下一个宿主拿到重复 epoch。
var (
	// ErrLeaseEpochNotFound 表示该会话还没有任何 epoch 行。
	ErrLeaseEpochNotFound = errors.New("session storage: lease epoch not found")
	// ErrLeaseEpochCorrupt 表示行存在但读不懂（半写/手改/版本不认识）。
	ErrLeaseEpochCorrupt = errors.New("session storage: lease epoch row is corrupt")
	// ErrLeaseEpochRegressed 表示某次改写试图把 epoch 变小（库级不变式）。
	ErrLeaseEpochRegressed = errors.New("session storage: lease epoch would regress")
	// ErrLeaseEpochSessionRequired 表示调用方没给会话 ID。
	ErrLeaseEpochSessionRequired = errors.New("session storage: lease epoch: session ID is required")
)

// LeaseEpochHolder 是当前持有者的坐标（D10/D12）。
//
// 两个键回答两个不同的问题，混用就是 bug：
//   - `Key` 是 `contract/hub.UPID.Key()` 的完整规范化串（会话+**期号**+PID+启动时刻），
//     与端口上返回的租约一一对应；
//   - `RunKey` 是同一段运行的坐标（会话+PID+启动时刻，**不含期号**）。期号是"这一届
//     租约"的编号，不属于进程身份；拿它参与"是不是同一个申请者"的判等，会让
//     "我在崩溃前 epoch 是 3、重启后还以为是 0"这类正常情况被误判成竞争者。
//
// 两者都用结构串比较而不是只比 PID：PID 会被复用，单独拿 PID 判等是双写的经典入口。
// Token 每次授予时新生成，供审计与"同 UPID 重新当选"的区分；它不参与授权判定
// （端口上没有这个字段），也就不会被当成第二套凭据。
type LeaseEpochHolder struct {
	Key       string    `json:"key"`
	RunKey    string    `json:"run_key"`
	PID       int       `json:"pid,omitempty"`
	StartedAt time.Time `json:"started_at"`
	Token     string    `json:"token,omitempty"`
}

// LeaseEpochRow 是磁盘上的一行：epoch 是**单调的分配计数**，与"当前有没有持有者"无关。
//
// 语义要点：`Epoch` 只增不减，`Holder` 可以为空（释放后仍是上一轮的 epoch）。
// 所以"读过 epoch 3 就得到 3"与"epoch 3 的持有者是我"是两件事 —— 前者是分配，
// 后者是授权，只有 `LeaseArbiter` 能给后者。
type LeaseEpochRow struct {
	SchemaVersion int               `json:"schema_version"`
	SessionID     string            `json:"session_id"`
	Epoch         uint64            `json:"epoch"`
	Holder        *LeaseEpochHolder `json:"holder,omitempty"`
	RenewedAt     time.Time         `json:"renewed_at"`
	ExpiresAt     time.Time         `json:"expires_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

// Expired 判断租约在给定时刻是否已过期。
//
// **只看墙钟上的到期时刻，不看 PID 是否存活**（D10）：判活一旦判错就会双写，
// 而"到期时间已过"是可以被所有进程一致观测到的事实。活着的持有者靠续租（Renew）
// 把 `ExpiresAt` 一直往前推；进程崩溃后自然到期，接管方随后拿到 epoch+1。
func (row LeaseEpochRow) Expired(now time.Time) bool {
	if row.Holder == nil || row.ExpiresAt.IsZero() {
		return true
	}
	return !row.ExpiresAt.After(now)
}

// HeldBy 判断这一行是否由给定持有者坐标（UPID.Key，含期号）持有（不判过期）。
func (row LeaseEpochRow) HeldBy(key string) bool {
	return row.Holder != nil && key != "" && row.Holder.Key == key
}

// HeldByRun 判断这一行是否由同一段运行（UPID 去掉期号后的坐标）持有（不判过期）。
func (row LeaseEpochRow) HeldByRun(runKey string) bool {
	return row.Holder != nil && runKey != "" && row.Holder.RunKey == runKey
}

// Live 判断在给定时刻是否存在有效租约（有持有者且未过期）。
func (row LeaseEpochRow) Live(now time.Time) bool {
	return row.Holder != nil && !row.Expired(now)
}

// LeaseEpochStore 是每会话 epoch 行的持久端口。
//
// 它不是并发安全的"乐观"实现：所有读写都在**每会话一把锁**的临界区里完成
// （进程内 mutex + OS 独占文件锁两层，见文件头四条理由）。因此它慢得诚实，
// 快得不必要 —— 调用频率是"授予/续租/接管"，不是热路径。
type LeaseEpochStore struct {
	root string
}

// NewLeaseEpochStore 在**既有 sessions-json 根**上打开 epoch 行（不得传第二个数据根）。
//
// 装配处应直接传 `jsonRepository.root`（见 `OpenStores` → `Stores.LeaseEpochs`），
// 这样 epoch 与会话数据同根：备份/迁移/淘汰会话时不会漏掉一侧。
func NewLeaseEpochStore(sessionsRoot string) *LeaseEpochStore {
	if strings.TrimSpace(sessionsRoot) == "" {
		return &LeaseEpochStore{}
	}
	return &LeaseEpochStore{root: filepath.Clean(sessionsRoot)}
}

// Root 返回 epochs 所在的 sessions-json 根（装配自检与测试断言用）。
func (store *LeaseEpochStore) Root() string {
	if store == nil {
		return ""
	}
	return store.root
}

// SessionDir 返回某会话的 epoch 目录（`<root>/lease/session-<hash>`）。
func (store *LeaseEpochStore) SessionDir(sessionID string) (string, error) {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return "", ErrLeaseEpochSessionRequired
	}
	if store == nil || store.root == "" {
		return "", errors.New("session storage: lease epoch store is not opened")
	}
	return filepath.Join(store.root, leaseEpochDirName, "session-"+storeroot.Hash(id)), nil
}

// Read 读出某会话的当前行（含 Holder 与 Epoch）。缺失返回 ErrLeaseEpochNotFound。
//
// 读**不进临界区**：行是 temp+rename 整行发布的，所以并发读者只会看到"上一版整行"
// 或"这一版整行"，不存在读到半行的可能；再把读塞进独占锁只会让读者排到写者后面，
// 还会顺手给不存在的会话建出空目录。读用的是 `store/root` 的共享读口径
// （Windows 上带 `FILE_SHARE_DELETE`，不会把写者的 rename 挡住）。
func (store *LeaseEpochStore) Read(sessionID string) (LeaseEpochRow, error) {
	id := strings.TrimSpace(sessionID)
	dir, err := store.SessionDir(id)
	if err != nil {
		return LeaseEpochRow{}, err
	}
	row, exists, err := readLeaseEpochRow(filepath.Join(dir, leaseEpochFileName))
	if err != nil {
		return LeaseEpochRow{}, err
	}
	if !exists {
		return LeaseEpochRow{}, fmt.Errorf("%w: %q", ErrLeaseEpochNotFound, id)
	}
	return row, nil
}

// Next 分配一个新 epoch（+1）并返回它；顺手清空持有者与到期时间。
//
// 它只服务"我需要一个比上一轮大的 epoch"这一件事（崩溃接管的口令、诊断脚本）。
// **授予写权请走 LeaseArbiter.Acquire**：它把 epoch 与持有者在同一次写入里落盘，
// 不会出现"epoch 已经加了但没人持有"的可被抢窗口。
func (store *LeaseEpochStore) Next(sessionID string) (uint64, error) {
	row, err := store.Update(sessionID, func(current LeaseEpochRow) (LeaseEpochRow, error) {
		current.Epoch++
		current.Holder = nil
		current.RenewedAt = time.Time{}
		current.ExpiresAt = time.Time{}
		return current, nil
	})
	if err != nil {
		return 0, err
	}
	return row.Epoch, nil
}

// Update 是 epoch 行唯一的写入口：在临界区里读当前行 → 交给 mutate → 整行发布。
//
// 契约：
//   - `mutate` 收到的是锁内读到的行；行不存在时是 `Epoch=0, Holder=nil` 的空行。
//   - mutate 返回 error 则不落盘（冲突/拒绝路径不产生任何副作用）。
//   - 返回行若 `Epoch` 小于当前行 → ErrLeaseEpochRegressed，不落盘（库级兜底）。
//   - `SchemaVersion`/`SessionID`/`UpdatedAt` 由本方法盖章，mutate 不需要管。
func (store *LeaseEpochStore) Update(sessionID string, mutate func(LeaseEpochRow) (LeaseEpochRow, error)) (LeaseEpochRow, error) {
	if mutate == nil {
		return LeaseEpochRow{}, errors.New("session storage: lease epoch update requires a mutate function")
	}
	return store.update(sessionID, func(current LeaseEpochRow) (LeaseEpochRow, bool, error) {
		next, err := mutate(current)
		return next, true, err
	})
}

// update 是 Update 的临界区实现：mutate 额外返回 persist=false 表示"校验通过且无需
// 改写磁盘行"。返回行始终是**盘上已持久化的事实**：persist=false 时交回锁内读到的
// current，绝不把 mutate 未落盘的提案当作已生效结果吐给调用方（Fail-closed）。
//
// 这一分支只服务 LeaseArbiter.Renew 的心跳续租合并：剩余租期仍在安全裕度内时
// 避免每次心跳都 temp+Sync+rename；epoch 分配（Next/Acquire/Release）永远 persist=true。
func (store *LeaseEpochStore) update(sessionID string, mutate func(LeaseEpochRow) (LeaseEpochRow, bool, error)) (LeaseEpochRow, error) {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return LeaseEpochRow{}, ErrLeaseEpochSessionRequired
	}
	var published LeaseEpochRow
	err := store.withSessionLock(id, func(dir string) error {
		path := filepath.Join(dir, leaseEpochFileName)
		current, exists, err := readLeaseEpochRow(path)
		if err != nil {
			return err
		}
		if !exists {
			current = LeaseEpochRow{SchemaVersion: leaseEpochSchemaVersion, SessionID: id}
		}
		if current.SessionID != "" && current.SessionID != id {
			// 目录名是哈希，撞了也不该把别人的行当成自己的：显式损坏，不静默改写。
			return fmt.Errorf("%w: row session %q != %q", ErrLeaseEpochCorrupt, current.SessionID, id)
		}
		next, persist, err := mutate(current)
		if err != nil {
			return err
		}
		if next.Epoch < current.Epoch {
			return fmt.Errorf("%w: %d -> %d", ErrLeaseEpochRegressed, current.Epoch, next.Epoch)
		}
		if !persist {
			if !exists {
				// 没有可返回的持久行就不允许"跳过写"：否则会把空行当成事实。
				return fmt.Errorf("%w: cannot skip persisting missing lease epoch row", ErrLeaseEpochCorrupt)
			}
			published = current
			return nil
		}
		next.SchemaVersion = leaseEpochSchemaVersion
		next.SessionID = id
		next.UpdatedAt = time.Now().UTC()
		if err := writeLeaseEpochRow(path, next); err != nil {
			return err
		}
		published = next
		return nil
	})
	if err != nil {
		return LeaseEpochRow{}, err
	}
	return published, nil
}

// withSessionLock 在一个会话的 epoch 临界区里执行 fn（两层锁都已持有）。
func (store *LeaseEpochStore) withSessionLock(sessionID string, fn func(dir string) error) error {
	dir, err := store.SessionDir(sessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("session storage: lease epoch dir %q: %w", dir, err)
	}
	lockPath := filepath.Join(dir, leaseEpochLockName)
	// 第一层：进程内按锁文件路径共享的 mutex。它不参与跨进程判据，只做两件事：
	// 让同进程内的竞争者不必排队进内核，以及不去依赖"同进程两个句柄的字节范围锁
	// 一定互斥"这种平台细节（Windows 的语义按文件对象记账，见 lease_epoch_lock_windows.go）。
	mutex := leaseEpochProcessLock(lockPath)
	mutex.Lock()
	defer mutex.Unlock()

	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("session storage: lease epoch lock %q: %w", lockPath, err)
	}
	defer file.Close()
	// 第二层：OS 独占文件锁（阻塞直到拿到）。进程被 kill 时内核随句柄关闭放锁，
	// 所以这里不存在需要判活的陈旧锁 —— 这正是 D10 禁止 PID 判活的替代做法。
	if err := filelock.Handle(file); err != nil {
		return fmt.Errorf("session storage: lease epoch lock %q: %w", lockPath, err)
	}
	defer func() { _ = filelock.UnlockHandle(file) }()
	return fn(dir)
}

// leaseEpochProcessLocks 是进程内锁表，按锁文件的绝对路径共享：同进程里两个
// LeaseEpochStore 指向同一根时也必须互斥（否则"重新打开 store"的路径会自己撞自己）。
// 键是路径、值是 mutex，不缓存任何 epoch 值 —— epoch 只从盘上读（文件头理由 2）。
var leaseEpochProcessLocks sync.Map // map[string]*sync.Mutex

func leaseEpochProcessLock(path string) *sync.Mutex {
	if cached, ok := leaseEpochProcessLocks.Load(path); ok {
		return cached.(*sync.Mutex)
	}
	mutex := &sync.Mutex{}
	actual, _ := leaseEpochProcessLocks.LoadOrStore(path, mutex)
	return actual.(*sync.Mutex)
}

// readLeaseEpochRow 读一整行；不存在用 (zero, false, nil)，读不懂用 ErrLeaseEpochCorrupt。
//
// 用 `storeroot.ReadSharedFile` 而不是 `os.ReadFile`：后者在 Windows 上固定
// `share=READ|WRITE`（不带 DELETE），而本行的发布是 rename —— 读者持柄会让写者的
// rename 报 Access denied（`store/root/file_shared_read_windows.go` 里记着实测）。
func readLeaseEpochRow(path string) (LeaseEpochRow, bool, error) {
	data, err := storeroot.ReadSharedFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LeaseEpochRow{}, false, nil
		}
		return LeaseEpochRow{}, false, fmt.Errorf("session storage: read lease epoch %q: %w", path, err)
	}
	if len(data) == 0 {
		return LeaseEpochRow{}, false, fmt.Errorf("%w: %q is empty", ErrLeaseEpochCorrupt, path)
	}
	var row LeaseEpochRow
	if err := json.Unmarshal(data, &row); err != nil {
		return LeaseEpochRow{}, false, fmt.Errorf("%w: %q: %v", ErrLeaseEpochCorrupt, path, err)
	}
	if row.SchemaVersion != leaseEpochSchemaVersion {
		return LeaseEpochRow{}, false, fmt.Errorf("%w: %q schema=%d want %d",
			ErrLeaseEpochCorrupt, path, row.SchemaVersion, leaseEpochSchemaVersion)
	}
	return row, true, nil
}

// leaseEpochRenameBackoff 与 `store/root.WriteAtomic` 同一量级的 rename 退避：
// Windows 上目标文件只要被任何句柄打开，rename 立即 Access denied（扫描器/索引器
// 常见），短退避即可；重试只落在 rename 本身（数据已经写好，重试整体写入会重复）。
var leaseEpochRenameBackoff = []time.Duration{
	0, 2 * time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond,
}

// writeLeaseEpochRow 整行发布：临时文件（同目录）→ Sync → rename。
//
// 为什么不直接复用 `storeroot.WriteAtomic`：那条路不 fsync，口径是"进程崩溃不丢
// 已写页、掉电丢未落盘页"（模块 head 接受这个口径）。epoch 不接受 —— 少一次自增
// 就等于两个宿主拿到同一个 epoch。所以这里多一次 `Sync`。代价是每次授予/接管/需
// 落盘的续租一次真实 fsync；心跳续租在持久行仍有安全裕度时由 `LeaseArbiter.Renew`
// 合并，不走到这里（见 lease_epoch_arbiter.go 的 `leaseRenewCoalesceMargin`）。
func writeLeaseEpochRow(path string, row LeaseEpochRow) error {
	data, err := json.MarshalIndent(row, "", "  ")
	if err != nil {
		return fmt.Errorf("session storage: encode lease epoch: %w", err)
	}
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("session storage: create lease epoch temp: %w", err)
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("session storage: write lease epoch temp: %w", err)
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("session storage: sync lease epoch temp: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("session storage: close lease epoch temp: %w", err)
	}
	if err := os.Chmod(tempPath, 0o600); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("session storage: chmod lease epoch temp: %w", err)
	}
	var lastErr error
	for _, wait := range leaseEpochRenameBackoff {
		if wait > 0 {
			time.Sleep(wait)
		}
		if err := os.Rename(tempPath, path); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	_ = os.Remove(tempPath)
	return fmt.Errorf("session storage: publish lease epoch %q: %w", path, lastErr)
}
