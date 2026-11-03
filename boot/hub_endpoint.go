package boot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// HubEndpointFileName 是发现文件的名字（实施规格 §3「发现文件」冻结项）。
const HubEndpointFileName = "hub.endpoint.json"

// ErrHubEndpointMissing 表示 stateDir 下没有 endpoint 文件（板子没起过，或已干净退出）。
var ErrHubEndpointMissing = errors.New("boot: hub.endpoint.json 不存在")

// HubEndpoint 是 `<stateDir>/hub.endpoint.json` 的内容，字段与 §3 逐字对应。
//
// 六个字段一个不多：install_id 不在这里——它由 stateDir 派生（DeriveInstallID），
// 所以「同一份 endpoint」与「同一个 install_id」是同一件事，多存一份反而会漂移。
type HubEndpoint struct {
	Pipe          string    `json:"pipe"`
	PID           int       `json:"pid"`
	StartedAt     time.Time `json:"started_at"`
	BootID        string    `json:"boot_id"`
	ProtoVersion  int       `json:"proto_version"`
	DebugEndpoint string    `json:"debug_endpoint,omitempty"`
}

// Validate 校验发现文件的形状：驱动拿到它就要能连，缺字段不许猜。
func (e HubEndpoint) Validate() error {
	if strings.TrimSpace(e.Pipe) == "" {
		return errors.New("boot: hub.endpoint.json 缺 pipe")
	}
	if e.PID <= 0 {
		return fmt.Errorf("boot: hub.endpoint.json pid=%d 非法", e.PID)
	}
	if e.StartedAt.IsZero() {
		return errors.New("boot: hub.endpoint.json 缺 started_at")
	}
	if strings.TrimSpace(e.BootID) == "" {
		return errors.New("boot: hub.endpoint.json 缺 boot_id")
	}
	if e.ProtoVersion != contracthub.ProtoVersion {
		return fmt.Errorf("boot: hub.endpoint.json proto_version=%d want %d: %w",
			e.ProtoVersion, contracthub.ProtoVersion, contracthub.ErrProtoVersionMismatch)
	}
	return nil
}

// HubUPID 把发现文件翻成板身份。debug_endpoint 不参与身份。
func (e HubEndpoint) HubUPID(installID string) contracthub.HubUPID {
	return contracthub.HubUPID{
		InstallID:    installID,
		PID:          e.PID,
		StartedAt:    e.StartedAt.UTC(),
		BootID:       e.BootID,
		ProtoVersion: e.ProtoVersion,
	}
}

// HubEndpointPath 返回发现文件路径。
func HubEndpointPath(stateDir string) string {
	return filepath.Join(stateDir, HubEndpointFileName)
}

// WriteHubEndpoint 原子发布发现文件：临时文件 → fsync → rename。
//
// 为什么必须原子：驱动可能在 hub 启动的同一毫秒里读这个文件。原地写会让它读到
// 半个 JSON（解析失败当"没起"），或读到新旧混合的字段（连到已经不存在的管道）。
// rename 在同一卷上是原子替换，读端要么看到旧的完整内容，要么看到新的。
func WriteHubEndpoint(stateDir string, endpoint HubEndpoint) error {
	if err := endpoint.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return fmt.Errorf("boot: 建 stateDir %s: %w", stateDir, err)
	}
	payload, err := json.MarshalIndent(endpoint, "", "  ")
	if err != nil {
		return fmt.Errorf("boot: 编码 endpoint: %w", err)
	}
	payload = append(payload, '\n')
	temp, err := os.CreateTemp(stateDir, HubEndpointFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("boot: 建临时文件: %w", err)
	}
	tempName := temp.Name()
	defer func() {
		// rename 成功后临时文件已不存在；失败路径上必须清掉，否则 stateDir 会积垃圾。
		_ = os.Remove(tempName)
	}()
	if _, err := temp.Write(payload); err != nil {
		_ = temp.Close()
		return fmt.Errorf("boot: 写临时文件: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("boot: fsync 临时文件: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("boot: 关临时文件: %w", err)
	}
	if err := renameWithRetry(tempName, HubEndpointPath(stateDir)); err != nil {
		return fmt.Errorf("boot: 发布 endpoint: %w", err)
	}
	return nil
}

// ReadHubEndpoint 读发现文件并校验形状。文件不存在返回 ErrHubEndpointMissing。
func ReadHubEndpoint(stateDir string) (HubEndpoint, error) {
	payload, err := os.ReadFile(HubEndpointPath(stateDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return HubEndpoint{}, ErrHubEndpointMissing
		}
		return HubEndpoint{}, fmt.Errorf("boot: 读 endpoint: %w", err)
	}
	var endpoint HubEndpoint
	if err := json.Unmarshal(payload, &endpoint); err != nil {
		return HubEndpoint{}, fmt.Errorf("boot: 解析 endpoint: %w", err)
	}
	if err := endpoint.Validate(); err != nil {
		return HubEndpoint{}, err
	}
	return endpoint, nil
}

// RemoveHubEndpoint 删除发现文件（hub 退出时调用）。不存在不算错：目标状态就是「没有」。
func RemoveHubEndpoint(stateDir string) error {
	if err := removeWithRetry(HubEndpointPath(stateDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("boot: 删 endpoint: %w", err)
	}
	return nil
}

// DefaultHubStateDir 返回本机的 hub 状态目录。
//
// 仓内此前没有 stateDir 约定（P1 阶段新建），取值按平台惯例：
//
//	SEELEX_HUB_STATE_DIR  显式覆盖（测试与多安装联调用）
//	Windows               %AppData%\seelex\hub（os.UserConfigDir）
//	Unix                  $XDG_STATE_HOME/seelex 或 ~/.local/state/seelex
//
// 为什么不放进数据根（store）：endpoint 是**进程级**易失状态，混进数据根会污染
// 备份/迁移语义；它只描述「现在这个 hub 在哪根管道上」。
func DefaultHubStateDir() string {
	if override := strings.TrimSpace(os.Getenv("SEELEX_HUB_STATE_DIR")); override != "" {
		return override
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "seelex", "hub")
	}
	return filepath.Join(os.TempDir(), "seelex-hub")
}

// DeriveInstallID 由 stateDir 派生安装标识。
//
// 它必须满足两条：同一台机器同一个 stateDir 恒定（驱动能自己算出来、无需读文件），
// 不同安装不同（两个 hub 不会互认）。Windows 路径大小写不敏感，所以先归一化。
func DeriveInstallID(stateDir string) string {
	normalized := filepath.Clean(stateDir)
	// 顺序是判据：先 Abs 再归一化大小写。反过来的话，`--state-dir .\state` 这类
	// 相对路径只会把末段小写，CWD 那一段保留原样大小写，于是同一个目录在
	// 「相对写法起的板」与「绝对路径连的驱动」之间派生出两个 install_id，
	// hello 判 HUB_MISMATCH（现场现象是「板在跑、诊断说认错板子」，见 W7 代跑记录）。
	if absolute, err := filepath.Abs(normalized); err == nil {
		normalized = absolute
	}
	if runtime.GOOS == "windows" {
		normalized = strings.ToLower(normalized)
	}
	sum := sha256.Sum256([]byte(normalized))
	return "seelex-" + hex.EncodeToString(sum[:8])
}

// EndpointStatus 是「这份发现文件还能不能用」的判定结果。
type EndpointStatus struct {
	Alive  bool
	Reason string
}

// endpointProbe 是判定所需的外部事实。做成结构体是为了让测试能注入每一格，
// 而不是为了让生产代码有分支（生产只有 defaultEndpointProbe 一个实现）。
type endpointProbe struct {
	BootID    string
	Now       time.Time
	Alive     func(pid int) bool
	StartedAt func(pid int) (time.Time, bool)
}

// startTimeTolerance 是 endpoint.started_at 与进程真实启动时间的允许偏差。
//
// hub 写 endpoint 的时刻晚于进程创建（Go 运行时初始化 + 装配），所以必须留余量；
// 留太大会放过 PID 复用，留太小会把存活的本进程判死。5s 是本机实测值的百倍量级。
const startTimeTolerance = 5 * time.Second

// Status 用真实探针判定这份 endpoint 是否指向一个活着的 hub。
func (e HubEndpoint) Status(now time.Time) EndpointStatus {
	return e.StatusWith(defaultEndpointProbe(now))
}

// StatusWith 用注入探针判定。判定顺序即失败优先级：
//
//  1. boot_id 不符 → 机器重启过，PID 命名空间已经换了一轮（**先判这个**：
//     pid 复用最常见的原因就是重启）；
//  2. pid 不存活 → 上一个 hub 已经死了；
//  3. 进程启动时间与 started_at 不符 → 同一个 pid 已经是另一个进程（PID 复用）。
//
// 三条都过才算活。这就是「不得仅凭 pid」的落点：第 1 与第 3 条都不是 pid 能回答的。
func (e HubEndpoint) StatusWith(probe endpointProbe) EndpointStatus {
	switch {
	case strings.TrimSpace(e.BootID) == "":
		return EndpointStatus{Reason: "endpoint 缺 boot_id，无法判定来源，按陈旧处理"}
	case probe.BootID != "" && e.BootID != probe.BootID:
		return EndpointStatus{Reason: fmt.Sprintf("boot_id 不符（endpoint=%s 当前=%s）：机器重启过，PID 已被复用",
			e.BootID, probe.BootID)}
	case e.PID <= 0:
		return EndpointStatus{Reason: fmt.Sprintf("pid=%d 非法", e.PID)}
	case probe.Alive != nil && !probe.Alive(e.PID):
		return EndpointStatus{Reason: fmt.Sprintf("pid=%d 不存活", e.PID)}
	case e.StartedAt.IsZero():
		return EndpointStatus{Reason: "endpoint 缺 started_at，无法排除 PID 复用"}
	case probe.StartedAt != nil && !e.StartedAt.IsZero():
		startedAt, ok := probe.StartedAt(e.PID)
		if ok {
			delta := startedAt.Sub(e.StartedAt)
			if delta < 0 {
				delta = -delta
			}
			if delta > startTimeTolerance {
				return EndpointStatus{Reason: fmt.Sprintf("pid=%d 的进程启动时间=%s 与 endpoint.started_at=%s 相差 %s：PID 已被复用",
					e.PID, startedAt.UTC().Format(time.RFC3339Nano),
					e.StartedAt.UTC().Format(time.RFC3339Nano), delta.Round(time.Millisecond))}
			}
		}
	}
	return EndpointStatus{Alive: true, Reason: "endpoint 指向存活的本机 hub"}
}

// defaultEndpointProbe 组装真实探针（平台相关部分在 hubprobe_*.go）。
func defaultEndpointProbe(now time.Time) endpointProbe {
	if now.IsZero() {
		now = time.Now()
	}
	return endpointProbe{
		BootID:    currentBootID(),
		Now:       now,
		Alive:     processAlive,
		StartedAt: processStartedAt,
	}
}
