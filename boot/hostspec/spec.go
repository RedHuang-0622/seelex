package hostspec

// spec.go — `--spec` 的读取面：一个文件 = 一次宿主装配的全部输入（D3/D4/D21）。
//
// 本包是 boot 层的零依赖契约叶子：hub（launcher 生成 spec）与 sessiond（消费
// spec）两个进程共读同一份形状。只 import 标准库 + contract/dto + internal/fsretry
// ——出现 boot/sessiondapp、hubapp、backend、application 即分层塌了。
//
// 为什么 subsession 的装配走**文件**而不是 argv（D4 的取值，不是我的偏好）：
//   - argv 对同机进程可见（任务管理器 / WMI / `ps`）——员工提示词里往往写着"你是谁、
//     你能碰什么"，那不是给别人看的东西；
//   - argv 有 ~32KB 上限，而一份带正文与权限的装配很容易越过它；
//   - 引号与编码在 Windows 上尤其容易坏（PowerShell 转发一层就可能变形）。
//
// 生命周期就一句话：**读完即删**（D21）。删掉之后"这次到底装了什么"的唯一事实是
// 写进会话首个事件的 `spec_hash`——文件没了、argv 里只有路径，审计面仍然可核对。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/fsretry"
)

// SpecHashPrefix 是写进会话首事件的哈希前缀（与"这是 sha256"一起构成可核对的事实）。
const SpecHashPrefix = "sha256:"

// Site 是 spec 的**场地**段（一会话一 worktree / 站点保留期，见规格 D19）。
type Site struct {
	// Worktree 是本员工的产地（worktree 绝对路径）；空 = 不绑定项目根。
	//
	// 子进程与宿主不共享内存，旧注释“空 = 与宿主同一个产地”无法兑现。派工方有项目根时
	// 必须显式写绝对路径；空只保留给旧 spec 的兼容行为。
	Worktree string `json:"worktree,omitempty"`
	// RetainDays 是产地保留天数（`limits.site.retain_days`，出厂 7）；0 = 用出厂值。
	RetainDays int `json:"retain_days,omitempty"`
}

// Execution 是 spec 的**执行面**段：跑在哪、算谁的、能不能再派生。
type Execution struct {
	// Surface 是执行面口径（gui/tui/headless/hub）；只作读数，不驱动分支（D20）。
	Surface string `json:"surface,omitempty"`
	// SessionID 是本进程承载的会话（一会话一进程）；空 = 用 --session-id。
	SessionID string `json:"session_id,omitempty"`
	// ParentUPID 是父宿主身份（`--parent-upid` 的 spec 形态）。
	ParentUPID string `json:"parent_upid,omitempty"`
	// WorkItemID 是这一轮属于甘特图的哪个节点（派工方写下的事实）。
	//
	// 为什么它要随 spec 走：阶段 4 的子进程要**自己**把自己的记录写全（一文件一写者），
	// 而 `Record.Subsession.WorkItemID` 是"这件活是谁"的编制身份——这一格只有派工方
	// （父宿主的 `SubsessionSpawnRequest.WorkItemID`）知道。子进程从 argv 拿不到它，
	// 从派生的 sub session id 反推（`<role>-<itemID>` 拆前缀）在角色名含 `-` 时会算错，
	// 所以按"派工的人写下的那一份"原样搬过来。空 = 派工现场没给（非 Work Item 口径）。
	WorkItemID string `json:"work_item_id,omitempty"`
	// MaxSubsessions 是本员工允许派生的子会话数。**subsession 必须为 0**：
	// 嵌套两层之后"谁在替谁干活"就没有单一归属了（D2 的显式拒绝）。
	MaxSubsessions int `json:"max_subsessions,omitempty"`
	// ParentWorkspaceID 是父会话当前项目格（Router.Workspace()）。
	//
	// 子进程必须在任何 store 写入前把 Router 对齐到这一格，否则自己的记录会落到空项目，
	// 父侧按真实项目格回读时只能看到“子未写记录”。空 = 旧 spec，保持原有不猜行为。
	ParentWorkspaceID string `json:"parent_workspace_id,omitempty"`
	// OutputPath 是本轮正文的**产品自有落点**（绝对路径；空 = 无落点，沿用旧行为）。
	//
	// 为什么它必须走到 spec 上：正文全文只在子进程手里（`subsessionRecord.lastText`），
	// 而产物记录守着 8KiB 内联口径（`subsession_record.go` 的 `subsessionResultInlineLimit`）
	// ——超限时记录只留字节数+sha256。于是"正文归产品自有输出文件"这句话要成立，只有
	// 一个落点：派工方在请求上给路径，子进程收口时自己写。父侧读这份文件，不再拿
	// Summary 预览冒充正文。
	OutputPath string `json:"output_path,omitempty"`
	// ParentCap 是**父会话对子代理的权限上限** = 父会话的权限档（四模式 id；解码与
	// 预设展开在 backend/tool/registry；空 = 不设上限）。
	//
	// 为什么它必须走到 spec 上：父档只在**派发那一刻**的父进程里存在（派发方是唯一
	// 拿得到父会话模式的人），子进程与宿主不共享内存，重新算不出来。放 spec 的同一个
	// 理由与 ToolsPolicy 相同——造不出第二份事实。本层只搬运不解读。
	ParentCap string `json:"parent_cap,omitempty"`
}

// Lease 是 spec 的**租约**段：写权的预期身份（读完即删之后，这段是"派工
// 的人以为把写权交给了谁"的存档；真正的写权仍由 hub 在 register 时授予）。
type Lease struct {
	UPID      string    `json:"upid,omitempty"`
	Epoch     uint64    `json:"epoch,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

// Task 是 spec 的**任务**段：派工方把这一轮交给子进程（阶段 4「把活交出去」）。
//
// 为什么任务随 spec 走、而不等板推 `host.deliver`：`--spec` 已经是"派工的人写下的那一份"
// （与 `Lease` 同一个取向），一进程一活、spec 读完即删的口径正好匹配
// "这个进程只跑这一轮"。于是**不新增协议面**：父把正文写进 spec，子进程读完就跑。
//
// 两格都是搬运（`workunit.SubsessionSpawnRequest.Task` / `.TaskTurnID`）：
//   - Input 空 = 这一轮没有正文（子进程按既有口径等 `host.deliver`，旧行为逐字节不变）；
//   - TurnID 空 = 子进程按自己的会话 ID 派生一个（不编一个会被审计面读成"另一个人"的号）。
type Task struct {
	// TurnID 是这一轮在子会话时间线上的回合号。
	TurnID string `json:"turn_id,omitempty"`
	// Input 是要子进程跑完的那一轮正文（有界：spec 是文件，不受 argv 长度限制）。
	Input string `json:"input,omitempty"`
	// BudgetMS 是这一轮的**时间预算**（毫秒，0 = 不限）。
	//
	// 为什么让子进程自己知道预算：父侧 ctx 到期只能 kill，子侧连"我超时了"
	// 都写不进自己的记录（写收口的机会被 kill 掉了）。带上预算后子进程能
	// 自己计时、自己写 failed + 原因、自己退非零，父拿到的是一份**有解释的**
	// 终态，而不是"子未收口"。
	BudgetMS int `json:"budget_ms,omitempty"`
}

// DotIdentity 是 spec 的 **Dot 身份**段（v26，C-5；plan.md §3.2）。
//
// 为什么身份随 spec 走：spec 是"派工的人写下的那一份"（与 TeammateLease 同一取向）
// ——master 宿主从它读到"我是谁"（DotID + 展示名），用于 IM 语境的称呼、主动播报
// 路由与 host.register 的 pinned 自我声明（C-3）。channel 摘要**不**进 spec：
// spec 读完即删，而渠道绑定以 store/dot 注册表为唯一事实源（launcher 唤醒时按
// master 会话反查），spec 里抄一份必然漂移。
//
// Dot 段非空 = 本进程是 Dot master 宿主（role=session 的唯一合法 spec 形态）；
// role_name/plugins/system_prompt 沿用既有装配面（身份包 = plugin 身份包，plan §4）。
type DotIdentity struct {
	// ID 是 Dot 的唯一键（store/dot 注册表的身份；binding/存储操作只认它）。
	ID string `json:"id"`
	// Name 是展示名（IM 语境的称呼；不参与绑定判定）。
	Name string `json:"name"`
	// CustomPrompt 是自定义系统提示词（v30 D10）：身份包之外的个性化追加段。
	CustomPrompt string `json:"custom_prompt,omitempty"`
	// RoutingSummary 是多项目派工路由合并说明（v30 D9）：管家按它知道
	// "什么样的活派给哪个项目的 Worker"；宿主把它合成进系统提示词。
	RoutingSummary string `json:"routing_summary,omitempty"`
}

// IsZero 报告身份段是否为空（非 master 的 spec 没有这一段）。
func (d DotIdentity) IsZero() bool {
	return strings.TrimSpace(d.ID) == ""
}

// Spec 是 `--spec` 文件的完整形状：**TeamMember 形状**（内嵌，字段平铺）
// + 场地 / 执行面 / 租约 / 任务四段 + Dot 身份段（master 专用）。
//
// 内嵌而不是手抄一遍 TeamMember 的字段：手抄就是第二个"员工形状"，改一处漏一处，
// 而 `--spec` 的存在意义正是"派工的人写下的那一份"与"运行时认定的那一份"逐字相同。
//
// 兼容注意（DisallowUnknownFields）：`dot` 字段与旧二进制互斥——旧 sessiond 读
// 带 dot 的 spec 会显式拒绝（文件保留以便修正），两侧必须同版本发布（v26 同批）。
type Spec struct {
	dto.TeamMember
	// WorkerPlugin 是 Dot 派工 Worker 的生效插件名（空 = 旧 spec，由 sessiond 按
	// default 解析；非空时与 TeamMember.Plugins 的单元素同值）。只有 --role=worker
	// 的 spec 携带这一格。
	WorkerPlugin string      `json:"worker_plugin,omitempty"`
	Site         Site        `json:"site,omitempty"`
	Execution    Execution   `json:"execution,omitempty"`
	Lease        Lease       `json:"lease,omitempty"`
	Task         Task        `json:"task,omitempty"`
	Dot          DotIdentity `json:"dot,omitempty"`
}

// LoadSpec 读入一份 spec：校验 0600 → 读字节 → 算 hash → 解析 → **删文件**。
//
// 顺序是纪律：
//   - 权限位**先于**读内容判：一个组/其他人可读的文件，读它之前就该拒；
//   - 解析失败时**保留**文件（它不是"被读完的 spec"，是一份还没被接纳的草稿；它
//     已经不在 argv 里，不构成暴露面），成功则立刻删；
//   - 删除失败**硬失败**：spec 里可能有提示词与权限，留在盘上就是"读完没删"。
func LoadSpec(path string) (Spec, string, error) {
	var spec Spec
	info, err := os.Stat(path)
	if err != nil {
		return spec, "", fmt.Errorf("boot: --spec 读不到（%s）: %w", path, err)
	}
	if info.IsDir() {
		return spec, "", fmt.Errorf("boot: --spec=%s 是目录，要求一个 JSON 文件", path)
	}
	if OwnerOnlyEnforced() {
		if problem := OwnerOnlyProblem(info.Mode().Perm()); problem != "" {
			return spec, "", fmt.Errorf("boot: --spec=%s %s（chmod 600 后再启动）", path, problem)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return spec, "", fmt.Errorf("boot: --spec 读取失败（%s）: %w", path, err)
	}
	sum := sha256.Sum256(raw)
	hash := SpecHashPrefix + hex.EncodeToString(sum[:])

	decoder := json.NewDecoder(bytes.NewReader(raw))
	// 未声明的字段显式拒绝：拼错的 `tool_policy` 静默变空 = 按 readonly 起一个
	// 本该能写的员工（或反过来）。这类"看起来装上了"的差别只有显式拒绝能挡住。
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&spec); err != nil {
		return spec, hash, fmt.Errorf("boot: --spec 解析失败（%s，文件保留以便修正）: %w", path, err)
	}
	if err := fsretry.Remove(path); err != nil {
		return spec, hash, fmt.Errorf("boot: --spec 读完删除失败（%s）：spec 里有提示词与权限，不许留在盘上: %w", path, err)
	}
	return spec, hash, nil
}

// ReadSystemPromptFile 读一份员工提示词文件并校验它是 0600（D4）。
//
// 与 `--spec` 的差别只有一条：提示词文件**不删**（它是宿主长期持有的资产，
// 删掉会让重启无法复现）；校验 0600 的理由与 spec 同源——提示词不是公开信息。
func ReadSystemPromptFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("boot: --system-prompt-file 读不到（%s）: %w", path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("boot: --system-prompt-file=%s 是目录，要求一个文件", path)
	}
	if OwnerOnlyEnforced() {
		if problem := OwnerOnlyProblem(info.Mode().Perm()); problem != "" {
			return "", fmt.Errorf("boot: --system-prompt-file=%s %s（chmod 600 后再启动）", path, problem)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("boot: --system-prompt-file 读取失败（%s）: %w", path, err)
	}
	return string(raw), nil
}

// OwnerOnlyProblem 判一份权限位是否满足"只有属主可读写"（0600）：空串 = 通过。
//
// 做成**纯函数**（只看权限位，不看 GOOS）是为了让它可测——`os.FileMode` 是从
// stat 读来的输入，判据本身与平台无关；"这个平台有没有权限位"由调用方决定要不要
// 降级（见 OwnerOnlyEnforced）。
func OwnerOnlyProblem(perm os.FileMode) string {
	if perm&0o077 != 0 {
		return fmt.Sprintf("的权限是 %04o，必须是 0600（组/其他人可读 = 提示词与权限面向全机暴露）", perm)
	}
	return ""
}

// OwnerOnlyEnforced 报告当前平台是否能执行 0600 判据。
//
// Windows 的 Go 权限位是**合成的**（普通文件恒 0666），按位判会把每台 Windows 都
// 拒掉。那里的纪律是：不假装校验过——降级为一行明确的提示（请用目录 ACL 收紧），
// 而不是把"没法判"读成"判过了"（也不读成"拒了"）。
func OwnerOnlyEnforced() bool { return runtime.GOOS != "windows" }
