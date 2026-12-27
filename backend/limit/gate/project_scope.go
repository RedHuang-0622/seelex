package security

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// ProjectScope resolves tool paths inside the project bound to the executing
// session. 根按**会话键**分格（见 BindFor）：多项目并行时，每个会话的
// read_file/write_file/bash 只解析自己的项目根；会话键为空（""）是进程默认
// 根（当前视图会话），供未声明会话键的调用面回退。
//
// 未绑定回退（2026-11-14 用户裁决）：会话键与进程默认根都未绑定时，若装配层
// 注册了 UnboundFallback（回退根来源），则按来源解析该会话的**沙箱工作目录**
// 并自动绑定（惰性、每会话一格）——权限允许的 bash 在沙箱内照常可执行，路径
// 围栏（withinRoot）原样生效；来源未注册时维持 fail-closed（旧行为）。回退根
// 由装配层指向数据根旁的沙箱目录（绝不指向会话存储/进程 CWD）。
type ProjectScope struct {
	mu    sync.RWMutex
	roots map[string]scopeRoot
	// revisions 是每个会话键的**绑定版本号**（2026-11-20 沙箱改造 M-C：审批绑定
	// 的审计锚）。BindFor 每次成功绑定/rebind 自增（切项目 = 新版本）；执行审计
	// 记录"这次跑在哪个版本的工作区上"，换项目/重绑后旧事实可追溯到旧版本。
	revisions       map[string]uint64
	unboundFallback func(sessionKey string) (string, error)
}

// scopeRoot 是一个已解析的项目根（原始绝对路径 + 真实路径，后者用于
// symlink 越界判定）。isFallback 标记该根是由 UnboundFallback 惰性绑定的
// 无工作区沙箱目录（用户未显式绑定项目）。
type scopeRoot struct {
	root       string
	realRoot   string
	isFallback bool
}

// DefaultScopeKey 是进程默认根（当前视图会话）的会话键。
const DefaultScopeKey = ""

func NewProjectScope() *ProjectScope {
	return &ProjectScope{roots: make(map[string]scopeRoot), revisions: make(map[string]uint64)}
}

// SetUnboundFallback 注册"未绑定会话"的回退根来源（装配层一次性调用）。来源返回
// 该会话的沙箱工作目录（调用方负责创建），ProjectScope 惰性 BindFor 缓存。
// nil = 维持 fail-closed。
func (scope *ProjectScope) SetUnboundFallback(source func(sessionKey string) (string, error)) {
	scope.mu.Lock()
	defer scope.mu.Unlock()
	scope.unboundFallback = source
}

func (scope *ProjectScope) Bind(rootPath string) error {
	return scope.BindFor(DefaultScopeKey, rootPath)
}

// BindFor 绑定指定会话键的项目根；sessionKey 为空 = 进程默认根。同键重绑
// 覆盖（切项目/恢复会话），不同键互不影响——这是"后台会话不再借用视图会话
// 项目根"的落点。
func (scope *ProjectScope) BindFor(sessionKey, rootPath string) error {
	return scope.bindFor(sessionKey, rootPath, false)
}

func (scope *ProjectScope) bindFor(sessionKey, rootPath string, isFallback bool) error {
	rootPath = strings.TrimSpace(rootPath)
	if rootPath == "" {
		return fmt.Errorf("project scope: root path is required")
	}
	absPath, err := filepath.Abs(rootPath)
	if err != nil {
		return fmt.Errorf("project scope: resolve root: %w", err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return fmt.Errorf("project scope: inspect root: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("project scope: root is not a directory: %s", absPath)
	}
	realRoot, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return fmt.Errorf("project scope: resolve root links: %w", err)
	}
	resolved := scopeRoot{root: filepath.Clean(absPath), realRoot: filepath.Clean(realRoot), isFallback: isFallback}
	scope.mu.Lock()
	if scope.roots == nil {
		scope.roots = make(map[string]scopeRoot)
	}
	if scope.revisions == nil {
		scope.revisions = make(map[string]uint64)
	}
	scope.roots[sessionKey] = resolved
	scope.revisions[sessionKey]++
	scope.mu.Unlock()
	return nil
}

// RevisionFor 返回指定会话键的绑定版本号（未绑定 = 0）。每次 BindFor（含切项目
// 的重绑）自增；它是执行审计"这次跑在哪个版本的工作区上"的锚（M-C）。
func (scope *ProjectScope) RevisionFor(sessionKey string) uint64 {
	if scope == nil {
		return 0
	}
	scope.mu.RLock()
	defer scope.mu.RUnlock()
	return scope.revisions[sessionKey]
}

func (scope *ProjectScope) Unbind() {
	scope.UnbindFor(DefaultScopeKey)
}

// UnbindFor 清空指定会话键的项目根（会话解绑工作区/归档时调用；其它会话的
// 根不受影响）。
func (scope *ProjectScope) UnbindFor(sessionKey string) {
	scope.mu.Lock()
	if scope.roots != nil {
		delete(scope.roots, sessionKey)
	}
	// 版本号**不删除**：解绑/重绑是同一会话键上的版本演进，旧审计仍要能对上
	// "第几版"（清零会让"换项目前后"在审计里长得一样）。
	scope.mu.Unlock()
}

func (scope *ProjectScope) Root() string {
	return scope.RootFor(DefaultScopeKey)
}

// IsFallbackFor 报告指定会话键当前是否仅绑定在 UnboundFallback 沙箱根上（未显式绑定用户项目）。
func (scope *ProjectScope) IsFallbackFor(sessionKey string) bool {
	if scope == nil {
		return false
	}
	scope.mu.RLock()
	defer scope.mu.RUnlock()
	resolved, ok := scope.roots[sessionKey]
	if !ok {
		resolved, ok = scope.roots[DefaultScopeKey]
	}
	return ok && resolved.isFallback
}

// RootFor 返回指定会话键的项目根；该键未绑定时回退进程默认根（未绑定同样
// 返回空串）。
func (scope *ProjectScope) RootFor(sessionKey string) string {
	root, _, err := scope.rootsFor(sessionKey)
	if err != nil {
		return ""
	}
	return root
}

// Roots 返回当前绑定的全部项目根（进程默认根在前，其余按会话键排序；已去重）。
//
// 它回答的是"本进程认得哪些根"——worktree 的残留回收必须逐根跑
// （一个进程里有几份 `git worktree list` 就有几个根），漏掉一个根，那个根下的孤儿
// 就永远没人回收。排序只为读数稳定（诊断与用例据此断言）。
func (scope *ProjectScope) Roots() []string {
	if scope == nil {
		return nil
	}
	scope.mu.RLock()
	keys := make([]string, 0, len(scope.roots))
	for key := range scope.roots {
		keys = append(keys, key)
	}
	snapshot := make(map[string]scopeRoot, len(scope.roots))
	for key, root := range scope.roots {
		snapshot[key] = root
	}
	scope.mu.RUnlock()

	sort.Strings(keys)
	seen := make(map[string]struct{}, len(keys))
	roots := make([]string, 0, len(keys))
	add := func(root string) {
		root = strings.TrimSpace(root)
		if root == "" {
			return
		}
		clean := filepath.Clean(root)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		roots = append(roots, root)
	}
	// 进程默认根在前（它是"没声明会话键"的回落目标，读起来有确定的主语）。
	if def, ok := snapshot[DefaultScopeKey]; ok {
		add(def.root)
	}
	for _, key := range keys {
		if key == DefaultScopeKey {
			continue
		}
		add(snapshot[key].root)
	}
	return roots
}

func (scope *ProjectScope) ResolveRead(path string) (string, error) {
	return scope.ResolveReadFor(DefaultScopeKey, path)
}

// ResolveReadFor 在指定会话键的项目根内解析读路径。
//
// 逐段 reparse 检测（2026-11-21 junction 修复）：EvalSymlinks 在 Windows 上不解析
// junction（mount point），读路径过去只是被 EvalSymlinks 的解析错误"歪打正着"拦下；
// 现在读/写共用同一份逐段检测，junction 的拦截理由与 symlink 一致（形态不一致 = 逃逸面）。
func (scope *ProjectScope) ResolveReadFor(sessionKey, path string) (string, error) {
	root, realRoot, isFallback, err := scope.rootsForWithFallback(sessionKey)
	if err != nil {
		if resolved, handled, absErr := resolveUnboundAbsolutePath(err, path, false); handled {
			return resolved, absErr
		}
		return "", explainUnboundRelativePath(err, path)
	}
	if isFallback {
		if resolved, handled, absErr := resolveUnboundAbsolutePath(errUnboundSession, path, false); handled {
			return resolved, absErr
		}
	}
	candidate, err := resolveInside(root, path)
	if err != nil {
		return "", err
	}
	if err := checkNoReparseSegments(root, candidate); err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Errorf("project scope: resolve %q: %w", path, err)
	}
	if !withinRoot(realRoot, realPath) {
		return "", fmt.Errorf("project scope: path %q escapes the bound project", path)
	}
	return candidate, nil
}

// ResolveWrite permits a new path only when its nearest existing ancestor is
// inside the real project root. This prevents writes through a symlinked
// directory while still allowing write_file to create missing parents.
func (scope *ProjectScope) ResolveWrite(path string) (string, error) {
	return scope.ResolveWriteFor(DefaultScopeKey, path)
}

// ResolveWriteFor 在指定会话键的项目根内解析写路径（语义同 ResolveWrite）。
//
// 逐段 reparse 检测（2026-11-21 junction 修复）先于祖先解析：EvalSymlinks 不解析
// junction，过去"最近存在祖先 = junction 本身"会原样通过 withinRoot——工具可经
// junction 写越界文件（红测 project_scope_junction_test.go 抓到）。
func (scope *ProjectScope) ResolveWriteFor(sessionKey, path string) (string, error) {
	root, realRoot, isFallback, err := scope.rootsForWithFallback(sessionKey)
	if err != nil {
		if resolved, handled, absErr := resolveUnboundAbsolutePath(err, path, true); handled {
			return resolved, absErr
		}
		return "", explainUnboundRelativePath(err, path)
	}
	if isFallback {
		if resolved, handled, absErr := resolveUnboundAbsolutePath(errUnboundSession, path, true); handled {
			return resolved, absErr
		}
	}
	candidate, err := resolveInside(root, path)
	if err != nil {
		return "", err
	}
	if err := checkNoReparseSegments(root, candidate); err != nil {
		return "", err
	}
	ancestor := candidate
	for {
		if _, statErr := os.Lstat(ancestor); statErr == nil {
			break
		} else if !os.IsNotExist(statErr) {
			return "", fmt.Errorf("project scope: inspect %q: %w", ancestor, statErr)
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", fmt.Errorf("project scope: no existing parent for %q", path)
		}
		ancestor = parent
	}
	realAncestor, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", fmt.Errorf("project scope: resolve parent for %q: %w", path, err)
	}
	if !withinRoot(realRoot, realAncestor) {
		return "", fmt.Errorf("project scope: path %q escapes the bound project", path)
	}
	return candidate, nil
}

func (scope *ProjectScope) ResolveWorkdir(path string) (string, error) {
	return scope.ResolveWorkdirFor(DefaultScopeKey, path)
}

// ResolveWorkdirFor 解析指定会话键下的工作目录（bash 的 cwd）。
func (scope *ProjectScope) ResolveWorkdirFor(sessionKey, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return scope.ResolveReadFor(sessionKey, ".")
	}
	return scope.ResolveReadFor(sessionKey, path)
}

// rootsFor 返回会话键对应的根：该键已绑定用该键，否则回退进程默认根（旧会话
// 与未声明会话键的调用面保持原语义）；两者都没有时若装配层注册了未绑定回退
// 来源，则解析该会话的沙箱工作目录并自动绑定（惰性一次，此后走正常绑定读数）；
// 来源未注册或解析失败维持 fail closed。
var errUnboundSession = fmt.Errorf("project scope: no project is bound to this session")

func (scope *ProjectScope) rootsFor(sessionKey string) (string, string, error) {
	root, realRoot, _, err := scope.rootsForWithFallback(sessionKey)
	return root, realRoot, err
}

func (scope *ProjectScope) rootsForWithFallback(sessionKey string) (string, string, bool, error) {
	scope.mu.RLock()
	resolved, ok := scope.roots[sessionKey]
	if !ok {
		resolved, ok = scope.roots[DefaultScopeKey]
	}
	scope.mu.RUnlock()
	if ok {
		return resolved.root, resolved.realRoot, resolved.isFallback, nil
	}
	// 未绑定：回退来源（权限允许即可用；回退根 = 会话级沙箱，保持路径围栏）
	if scope.unboundFallback != nil {
		path, err := scope.unboundFallback(sessionKey)
		if err != nil {
			return "", "", false, fmt.Errorf("project scope: resolve unbound fallback root: %w", err)
		}
		if err := scope.bindFor(sessionKey, path, true); err != nil {
			return "", "", false, fmt.Errorf("project scope: bind unbound fallback root: %w", err)
		}
		scope.mu.RLock()
		defer scope.mu.RUnlock()
		resolved, ok = scope.roots[sessionKey]
		if !ok {
			return "", "", false, fmt.Errorf("project scope: unbound fallback root did not bind for %q", sessionKey)
		}
		return resolved.root, resolved.realRoot, resolved.isFallback, nil
	}
	return "", "", false, errUnboundSession
}

// resolveUnboundAbsolutePath 按产品裁决放行「无工作区任务」下的显式绝对路径读写：
// 仍保留基础存在性与规范化校验；相对路径继续拒绝并提示改用绝对路径。
// 已绑定工作区的会话不会进入本分支（withinRoot / symlink / junction 防逃逸不变）。
func resolveUnboundAbsolutePath(err error, rawPath string, forWrite bool) (string, bool, error) {
	if err == nil || !strings.Contains(err.Error(), "no project is bound to this session") {
		return "", false, nil
	}
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || !filepath.IsAbs(trimmed) {
		return "", false, nil
	}
	absPath, absErr := filepath.Abs(trimmed)
	if absErr != nil {
		return "", true, fmt.Errorf("project scope: resolve absolute path %q: %w", rawPath, absErr)
	}
	absPath = filepath.Clean(absPath)
	if !forWrite {
		if _, evalErr := filepath.EvalSymlinks(absPath); evalErr != nil {
			return "", true, fmt.Errorf("project scope: resolve %q: %w", rawPath, evalErr)
		}
	}
	return absPath, true, nil
}

func explainUnboundRelativePath(err error, rawPath string) error {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed != "" && !filepath.IsAbs(trimmed) && strings.Contains(err.Error(), "no project is bound to this session") {
		return fmt.Errorf("无工作区任务请使用绝对路径（当前收到相对路径 %q）: %w", rawPath, err)
	}
	return err
}

func resolveInside(root, rawPath string) (string, error) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		rawPath = "."
	}
	candidate := rawPath
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	absPath, err := filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Errorf("project scope: resolve path %q: %w", rawPath, err)
	}
	absPath = filepath.Clean(absPath)
	if !withinRoot(root, absPath) {
		return "", fmt.Errorf("project scope: path %q is outside the bound project", rawPath)
	}
	return absPath, nil
}

// checkNoReparseSegments 逐段检测 root→candidate 路径上**已存在**的段是否为
// reparse point（symlink / junction / 挂载点）。这是 junction 拦截的**唯一判据**：
//
//	Windows 的 junction 在 os.Lstat 里既不是目录也不带 ModeSymlink（Go 不展开
//	mount point），所以"Lstat 与 Stat 的形态不一致"才是可靠识别——Lstat 不跟随、
//	Stat 跟随，对 junction：Lstat.IsDir=false 而 Stat.IsDir=true；对目录 symlink
//	同样成立；普通文件/目录两者一致。
//
// 不存在的段直接放行（写路径允许创建缺失父目录；新段成为 reparse point 的窗口
// 由"写前终件守卫"（backend/tool/io/fs）与下一次路径解析兜住——TOCTOU 全窗消除
// 需要 handle 级 openat/O_NOFOLLOW 链路，登记为 plan 步骤 7 的余项）。
func checkNoReparseSegments(root, candidate string) error {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return fmt.Errorf("project scope: relate %q: %w", candidate, err)
	}
	if rel == "." {
		return nil
	}
	current := root
	for _, segment := range strings.Split(filepath.ToSlash(rel), "/") {
		if segment == "" || segment == "." {
			continue
		}
		current = filepath.Join(current, segment)
		linkInfo, linkErr := os.Lstat(current)
		if os.IsNotExist(linkErr) {
			return nil // 后段不存在：写路径允许创建缺失父目录，检测到此为止。
		}
		if linkErr != nil {
			return fmt.Errorf("project scope: inspect %q: %w", current, linkErr)
		}
		if linkInfo.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return fmt.Errorf("project scope: path %q crosses a symlink at %q", candidate, current)
		}
		targetInfo, targetErr := os.Stat(current)
		if os.IsNotExist(targetErr) {
			// Lstat 在而 Stat 不在 = 悬空链接：跟随失败本身就是要拒绝的逃逸面。
			return fmt.Errorf("project scope: path %q crosses a dangling link at %q", candidate, current)
		}
		if targetErr != nil {
			return fmt.Errorf("project scope: inspect %q: %w", current, targetErr)
		}
		if linkInfo.IsDir() != targetInfo.IsDir() {
			return fmt.Errorf("project scope: path %q crosses a reparse point at %q", candidate, current)
		}
	}
	return nil
}

func withinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil || filepath.IsAbs(rel) || rel == ".." {
		return false
	}
	if strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(root), filepath.Clean(candidate)) || !strings.HasPrefix(strings.ToLower(rel), ".."+string(filepath.Separator))
	}
	return true
}

// Relative 返回 path 相对项目根的显示路径；path 在根内时返回相对形式。
func (scope *ProjectScope) Relative(path string) (string, error) {
	return scope.RelativeFor(DefaultScopeKey, path)
}

// RelativeFor 返回指定会话键下 path 相对其项目根的显示路径。
func (scope *ProjectScope) RelativeFor(sessionKey, path string) (string, error) {
	root, _, err := scope.rootsFor(sessionKey)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return filepath.Clean(path), err
	}
	return rel, nil
}

// ResolveInside 解析任意路径到根内绝对路径（供根包 scoped_tools 复用）。
func ResolveInside(root, rawPath string) (string, error) {
	return resolveInside(root, rawPath)
}
