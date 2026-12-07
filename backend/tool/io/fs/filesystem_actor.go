package fs

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// reparseGuard 是写路径的**终件守卫**（2026-11-21 沙箱改造 M-B，plan 步骤 7）：
// 路径门（backend/limit/gate）已做过全链逐段 reparse 检测，本守卫收窄"解析之后、
// 打开之前"的**换装窗口**（TOCTOU）：最后一刻终件被换成 symlink/junction 时，
// os.WriteFile/os.OpenFile 会**跟随**它写到根外。POSIX 用 O_NOFOLLOW 在 open 这
// 一步真正排除跟随（内核级，零窗口）；Windows 无 O_NOFOLLOW，用 Lstat/Stat 形态
// 一致判据在打开前复检（窗口收窄到两条指令之间；handle 级 O_NOFOLLOW 等价物
// 是 plan 步骤 7 的登记余项）。判据与路径门同源：形态不一致 = reparse point。
func reparseGuard(path string) error {
	linkInfo, linkErr := os.Lstat(path)
	if os.IsNotExist(linkErr) {
		return nil // 终件不存在 = 正常新建，无链接可跟随。
	}
	if linkErr != nil {
		return linkErr
	}
	if linkInfo.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return errReparseFinal(path)
	}
	targetInfo, targetErr := os.Stat(path)
	if targetErr != nil {
		return errReparseFinal(path) // 悬空链接或跟随失败：一律拒绝。
	}
	if linkInfo.IsDir() != targetInfo.IsDir() {
		return errReparseFinal(path)
	}
	return nil
}

func errReparseFinal(path string) error {
	return &reparseError{path: path}
}

// reparseError 是"写前发现终件为 reparse point"的结构化错误。
type reparseError struct{ path string }

func (e *reparseError) Error() string {
	return "filesystem actor: 写路径 " + e.path + " 的终件是符号链接/junction，拒绝跟随写入"
}

// ── 文件系统 Actor（资源操作的消息边界）─────────────────────
// 文件系统是多 actor（主代理 / 并行子代理 / 后台任务）共享的资源。按
// Actor 语义（actor.go 同构）：写路径（Write/Edit）经**按路径分片**的
// 串行队列——同一文件互斥、不同文件并行；读路径（Read）只读并发安全，
// 直读不进队列。
//
// 背景（P0 文件操作 Actor 化）：并行子代理直接
// 调用 os.WriteFile 时，write 相互覆盖；edit_file 的 read-modify-write
// 非原子，后写者覆盖先写者。本 actor 把写操作串行化并原子化 edit。
//
// bash 写命令无法静态判定是否写文件——保守策略见 P1（本期未纳入，
// 工具层注释注明）。

// FileSystem 是文件系统操作的 Actor 消息边界。
// 实现必须遵守：Write/Edit 同路径串行（互斥），Read 并发安全。
type FileSystem interface {
	// Read 读取文件（并发安全，直读）。
	Read(path string) ([]byte, error)
	// Write 创建/覆盖文件（同路径串行）。
	Write(path string, content []byte) error
	// Edit 读-替换-写回（同路径串行且原子：锁内完成 read-modify-write）。
	// old_string 不存在时返回错误；成功返回替换次数。
	Edit(path, oldString, newString string) (int, error)
}

// fileSystemActor 是 FileSystem 的默认实现：per-path 写锁（分片串行化）。
// 锁表按需增长，路径数 = 活跃写文件数，有界。
type fileSystemActor struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex // path → 写锁（同文件串行、不同文件并行）
}

// NewFileSystemActor 构造文件系统 actor（写路径分片串行化）。
func NewFileSystemActor() FileSystem {
	return &fileSystemActor{locks: make(map[string]*sync.Mutex)}
}

func (a *fileSystemActor) Read(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (a *fileSystemActor) Write(path string, content []byte) error {
	lock := a.lockFor(path)
	lock.Lock()
	defer lock.Unlock()
	if err := reparseGuard(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFileNoFollow(path, content)
}

func (a *fileSystemActor) Edit(path, oldString, newString string) (int, error) {
	lock := a.lockFor(path)
	lock.Lock()
	defer lock.Unlock()
	if err := reparseGuard(path); err != nil {
		return 0, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text := string(content)
	hasCRLF := strings.Contains(text, "\r\n")
	if strings.Contains(text, oldString) {
		count := strings.Count(text, oldString)
		replacement := newString
		if hasCRLF && strings.Contains(replacement, "\n") && !strings.Contains(replacement, "\r\n") {
			replacement = strings.ReplaceAll(replacement, "\n", "\r\n")
		}
		if err := writeFileNoFollow(path, []byte(strings.ReplaceAll(text, oldString, replacement))); err != nil {
			return 0, err
		}
		return count, nil
	}
	// Canonical EOL Adapter：当原文件与锚点的换行风格（CRLF vs LF）不一致时，
	// 统一为 LF 完成匹配与替换，再按原文件 EOL 风格还原写回。
	normText := strings.ReplaceAll(text, "\r\n", "\n")
	normOld := strings.ReplaceAll(oldString, "\r\n", "\n")
	if !strings.Contains(normText, normOld) {
		return 0, os.ErrNotExist // 调用方转译为 "old_string not found"
	}
	normNew := strings.ReplaceAll(newString, "\r\n", "\n")
	count := strings.Count(normText, normOld)
	updated := strings.ReplaceAll(normText, normOld, normNew)
	if hasCRLF {
		updated = strings.ReplaceAll(updated, "\n", "\r\n")
	}
	if err := writeFileNoFollow(path, []byte(updated)); err != nil {
		return 0, err
	}
	return count, nil
}

// lockFor 返回路径的写锁（按需创建）。
func (a *fileSystemActor) lockFor(path string) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	lock, ok := a.locks[path]
	if !ok {
		lock = &sync.Mutex{}
		a.locks[path] = lock
	}
	return lock
}
