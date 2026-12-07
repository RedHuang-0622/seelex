package registry

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/backend/limit/sandbox"
	"github.com/RedHuang-0622/seelex/backend/tool/io/fs"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// Deps is the runtime callback set injected by the root package (Runtime).
type Deps struct {
	RegisterTool func(name, description string, schema map[string]interface{}, handler func(ctx context.Context, argsJSON string) (string, error))
	ProjectScope *security.ProjectScope
	// SessionKey 从执行 ctx 解析会话键（生产 = telemetry.SessionIDFromContext）。
	// 工具路径根按会话解析：后台/并行会话不得借用视图会话的项目根。
	SessionKey             func(context.Context) string
	FileSystem             fs.FileSystem
	GrepMaxResults         int
	WalkTimeoutSec         int
	ReadFileMaxBytes       int64
	ToolCallTimeout        time.Duration
	ToolCallTimeoutSec     int
	DisableDockerAutoStart bool
	ObserveBash            func(BashDiagnosticEvent)
	EnsureDocker           func(ctx context.Context) error
	DockerDaemonDown       func(stdout, stderr string) bool
	DockerCLIPath          func() string
	DockerHint             func(err error) string
	// AsyncExecEnabled 打开**作业面**（seele.yaml limits.async_exec.enabled，默认
	// false）：bash_bg / read_batch / bg_manage 注册，fork 的 async 模式可用。
	// 关闭时它们都不注册、bash 收到旧入参 background=true 直接报错——能力不可实施
	// 时必须拒绝，不得静默降级成同步执行（security/sandbox.go 同源口径）。
	AsyncExecEnabled bool
	// AsyncBatchID 解析某会话当前的 chat 请求 ID（= 工作表格的批次键）。后台执行
	// 派发时要盖上它，否则投影出来的行会掉进"早期任务"批次里，看不出是谁起的。
	AsyncBatchID func(sessionID string) string
	// Sandbox 是**沙箱执行面**（组合根注入 backend/limit/sandbox.Manager；nil =
	// NewRouter 内部构造默认 Manager）。进程类工具（bash/bash_bg）的执行必经
	// 它——"router 必须调 sandbox"由 execution_gateway.go 的调用结构保证，
	// 不再存在绕开执行链直接 exec.Command 的旁路。
	Sandbox SandboxRunner
	// SandboxMode 是沙箱强制档位（kernel/limit.Limits.Sandbox.Mode 解析后的值；
	// 空 = cwd_gate 迁移期默认）。
	SandboxMode string
}

// Router registers and executes the project-scoped tool family.
type Router struct {
	deps Deps
	// gateway 是执行网关：进程类工具的统一执行入口（probe → fail-closed →
	// start → wait），沙箱能力摘要的唯一来源。
	gateway *ExecutionGateway
	// async 是后台命令登记表（切片关闭时闲置）：句柄表、去重键、输出文件。
	// 装在一次 Runtime 装配的 Router 上（RegisterBuiltins 只调一次）。
	async *asyncRegistry
	// retireHook 在**销项**（`bg_manage(op=done)`）成功之后被调用一次。
	//
	// 为什么需要这条与 `SetJobObserver` 平行的窄口：观察者报的是"起/止"（begin/finish），
	// 而"销项"是另一个时刻——模型确认收到这一行、把它从打点表上划掉。子代理面把节点
	// 记录的删除时机钉在这个时刻（收口不删、销项才删，2026-11-25 生命周期修复 P2），
	// 所以这里要有一个能挂上去的口，而不是让 registry 认识"子代理记录"。
	retireMu   sync.RWMutex
	retireHook func(JobEvent)
}

// NewRouter constructs the scoped tool router with injected deps.
func NewRouter(deps Deps) *Router {
	runner, mode := sandboxRunnerFor(deps)
	return &Router{
		deps:    deps,
		gateway: NewExecutionGateway(runner, mode),
		async:   newAsyncRegistry(),
	}
}

// sandboxRunnerFor 解析本 Router 的沙箱执行面与档位：生产路径由组合根注入
// （Deps.Sandbox）；直接构造 Router 的旧用例/内嵌面拿默认 Manager（cwd_gate 档，
// 行为不变）。装配错误在这里 fail fast，而不是静默裸跑。
func sandboxRunnerFor(deps Deps) (SandboxRunner, dto.SandboxMode) {
	if deps.Sandbox != nil {
		mode, err := dto.SandboxModeFor(deps.SandboxMode)
		if err != nil {
			panic("registry: Deps.SandboxMode 非法: " + err.Error())
		}
		return deps.Sandbox, mode
	}
	manager, err := sandbox.NewManager(sandbox.Config{Mode: deps.SandboxMode})
	if err != nil {
		panic("registry: 默认沙箱 Manager 构造失败: " + err.Error())
	}
	return sandboxRunnerBridge{manager: manager}, manager.Mode()
}

// resolveNodePath 解析工具路径的根（口径见 resolveScopedPath）。
func (r *Router) resolveNodePath(ctx context.Context, path string, forWrite bool) (string, error) {
	return resolveScopedPath(r.deps, ctx, path, forWrite)
}

// resolveScopedPath 是工具路径解析的**唯一实现**（处理器与路径门前置检查共用）：
// worktree 节点（SceneScope.WorkspaceID 指向 worktree 根）→ 节点根；否则按执行
// ctx 的会话键取该会话自己的项目根（会话未绑定时回退进程默认根，保持旧会话语义）。
// worktree 目录由 git 创建（真实目录），resolveInside 内含 withinRoot 校验（越界拒绝）。
func resolveScopedPath(deps Deps, ctx context.Context, path string, forWrite bool) (string, error) {
	if scope, ok := dto.SceneScopeFromContext(ctx); ok && scope.SceneID != "" && scope.WorkspaceID != "" {
		candidate, err := security.ResolveInside(scope.WorkspaceID, path)
		if err != nil {
			return "", err
		}
		return candidate, nil
	}
	sessionKey := security.DefaultScopeKey
	if deps.SessionKey != nil {
		sessionKey = deps.SessionKey(ctx)
	}
	if forWrite {
		return deps.ProjectScope.ResolveWriteFor(sessionKey, path)
	}
	return deps.ProjectScope.ResolveReadFor(sessionKey, path)
}

// sessionKey 返回执行 ctx 的会话键；未注入解析面时返回空键（进程默认根）。
func (r *Router) sessionKey(ctx context.Context) string {
	if r.deps.SessionKey == nil {
		return security.DefaultScopeKey
	}
	return r.deps.SessionKey(ctx)
}

// registerProjectScopedTools overrides the Seele builtin filesystem tools.
// Holder inline providers take precedence over builtin providers with the same
// name, keeping this policy local to Seelex.
func (r *Router) Register() {
	// 名字用本包的常量（与 ProjectScopedToolName 同一份名单）：注册面与"项目作用域已占位"
	// 这条判据必须同源，否则增删一个工具会让两边漂移（见 scoped_names.go）。
	r.deps.RegisterTool(ReadFileToolName, readFileDescription(), readFileSchema(), r.scopedReadFile)
	r.deps.RegisterTool(GrepSearchToolName, "Search file contents inside the bound project.", grepSchema(), r.scopedGrep)
	r.deps.RegisterTool(GlobToolName, "Find matching files inside the bound project.", globSchema(), r.scopedGlob)
	r.deps.RegisterTool(WriteFileToolName, "Write a file inside the bound project.", writeFileSchema(), r.scopedWriteFile)
	r.deps.RegisterTool(EditFileToolName, "Edit a file inside the bound project.", editFileSchema(), r.scopedEditFile)
	allowBackground := r.asyncEnabled()
	// bash 工具族（设计文档 §A.4 / 打点 K-3）——两个名字，不是一个名字加开关：
	//   bash      串行、同步、**写类**（保守归类）：保留现状语义，但不再有
	//             background 开关（那一类由 bash_bg 承担，回执形状也不一样）。
	//   bash_bg   后台受管（JobTool.Add 的进程作业面）：派发即返回受理回执。
	//
	// **bash_read 已删除（2026-10-15 用户裁决）**：它是"只读名牌 + 服务端语法判定"的
	// 分裂面，实测 479 次调用里 165 次（34.4%）折在判定上（复合语法 102 / PowerShell
	// 命令面 38 / 白名单外子命令 18 / 其它 7）——模型按"只读 ⇒ bash_read"的常识写命令，
	// 判定按更窄的 POSIX 单命令口径拒绝。判定侧的另一半问题（白名单是 POSIX 词表、而
	// 本机执行壳退化成 PowerShell）意味着这些命令就算放行也会执行失败。命令面的
	// **免打断**规则表随权限 v2 S3b 删除（判定只走 Judge 的两旋钮），
	// 只读文件读取走 read_file / grep_search / glob——工具面因此只剩两个 bash 名字。
	r.deps.RegisterTool(BashToolName, bashDescription(), bashSchema(), r.scopedBash)
	if allowBackground {
		// 作业面只在能力常驻时注册：关闭时它们必然无句柄可取，注册几个只会报错的
		// 工具只是占模型的选项与 token。关就是关（见 Deps.AsyncExecEnabled 注释）。
		r.deps.RegisterTool("bash_bg", bashBgDescription(), bashBgSchema(), r.scopedBashBg)
		r.deps.RegisterTool("read_batch", readBatchDescription(), readBatchSchema(), r.scopedReadBatch)
		r.deps.RegisterTool(bgManageToolName, jobManageDescription(), jobManageSchema(), r.scopedJobManage)
	}
}

type scopedReadFileInput struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
}

func (r *Router) scopedReadFile(ctx context.Context, argsJSON string) (string, error) {
	var input scopedReadFileInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("read_file: invalid args: %w", err)
	}
	if input.Path == "" {
		return "", fmt.Errorf("read_file: path is required")
	}
	path, err := r.resolveNodePath(ctx, input.Path, false)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("read_file: read %q: %w", input.Path, err)
	}
	if maxBytes := r.deps.ReadFileMaxBytes; maxBytes > 0 && info.Size() > maxBytes {
		return "", fmt.Errorf("read_file: file %q size (%d bytes) exceeds configured limit (%d bytes); use read_tool_result to inspect archived large outputs or narrow the target file", input.Path, info.Size(), maxBytes)
	}
	if input.StartLine <= 0 && input.EndLine <= 0 {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read_file: read %q: %w", input.Path, err)
		}
		return string(data), nil
	}
	content, err := streamWindowLines(path, input.StartLine, input.EndLine)
	if err != nil {
		if strings.HasPrefix(err.Error(), "read_file:") {
			return "", err
		}
		return "", fmt.Errorf("read_file: read %q: %w", input.Path, err)
	}
	return content, nil
}

// streamWindowLines 以流式按行读取的方式截取 1-based 闭区间 [startLine, endLine]，
// 语义与 windowLines 逐字节一致（支持超长单行，不预先把整个文件读进内存）。
func streamWindowLines(path string, startLine, endLine int) (string, error) {
	if startLine <= 0 {
		startLine = 1
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	effectiveEnd := 0
	if endLine > 0 && endLine >= startLine {
		effectiveEnd = endLine
	}

	var selected []string
	lineNum := 0
	endedWithNewline := false
	for {
		chunk, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return "", readErr
		}
		if len(chunk) > 0 {
			lineNum++
			hasNL := chunk[len(chunk)-1] == '\n'
			if hasNL {
				chunk = chunk[:len(chunk)-1]
			}
			endedWithNewline = hasNL
			if lineNum >= startLine && (effectiveEnd == 0 || lineNum <= effectiveEnd) {
				selected = append(selected, string(chunk))
			}
			if effectiveEnd > 0 && lineNum >= effectiveEnd {
				return strings.Join(selected, "\n"), nil
			}
		}
		if errors.Is(readErr, io.EOF) {
			if lineNum == 0 || endedWithNewline {
				lineNum++
				if lineNum >= startLine && (effectiveEnd == 0 || lineNum <= effectiveEnd) {
					selected = append(selected, "")
				}
			}
			break
		}
	}
	if startLine > lineNum {
		return "", fmt.Errorf("read_file: start_line %d exceeds file length %d", startLine, lineNum)
	}
	return strings.Join(selected, "\n"), nil
}

// windowLines 是 read_file 的**行窗口判据**（本地面与远端面同一份）。
//
// 行号 1 起、区间左闭右开；end_line 只在"给了、不小于 start、且小于总行数"时收窄
// （与历史行为逐字一致：end_line 超出总行数等于读到底）。
func windowLines(content string, startLine, endLine int) (string, int, error) {
	if startLine <= 0 {
		startLine = 1
	}
	lines := strings.Split(content, "\n")
	start := startLine - 1
	if start >= len(lines) {
		return "", len(lines), fmt.Errorf("read_file: start_line %d exceeds file length %d", startLine, len(lines))
	}
	end := len(lines)
	if endLine > 0 && endLine >= startLine && endLine < end {
		end = endLine
	}
	return strings.Join(lines[start:end], "\n"), len(lines), nil
}

type scopedGrepInput struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path,omitempty"`
	Glob       string `json:"glob,omitempty"`
	MaxResults int    `json:"max_results,omitempty"`
}
type scopedGrepResult struct {
	Path    string `json:"path"`
	LineNum int    `json:"line_num"`
	Content string `json:"content"`
}

func (r *Router) scopedGrep(ctx context.Context, argsJSON string) (string, error) {
	var input scopedGrepInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("grep_search: invalid args: %w", err)
	}
	if input.Pattern == "" {
		return "[]", nil
	}
	root, err := r.resolveNodePath(ctx, input.Path, false)
	if err != nil {
		return "", err
	}
	if input.MaxResults <= 0 {
		input.MaxResults = r.deps.GrepMaxResults // limits.grep_max_results（默认 20）
	}
	walkCtx, cancelWalk := walkContext(ctx, r.walkTimeout())
	defer cancelWalk()
	results := make([]scopedGrepResult, 0)
	err = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			if (strings.HasPrefix(info.Name(), ".") || heavyDirNames[info.Name()]) && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if input.Glob != "" {
			matched, matchErr := filepath.Match(input.Glob, info.Name())
			if matchErr != nil || !matched {
				return nil
			}
		}
		select {
		case <-walkCtx.Done():
			return filepath.SkipAll // 超时 = 另一种截断，返回已收集结果
		default:
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		for index, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, input.Pattern) {
				display, _ := r.deps.ProjectScope.RelativeFor(r.sessionKey(ctx), path)
				results = append(results, scopedGrepResult{Path: display, LineNum: index + 1, Content: strings.TrimSpace(line)})
				if len(results) >= input.MaxResults {
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil && len(results) == 0 {
		return "", fmt.Errorf("grep_search: walk: %w", err)
	}
	// 遍历超时：与 MaxResults 同语义的另一种截断——返回已收集的部分
	// 结果（契约保持数组；模型可从数量感知不完整）。
	output, err := json.Marshal(results)
	if err != nil {
		return "", fmt.Errorf("grep_search: marshal: %w", err)
	}
	return string(output), nil
}

type scopedGlobInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path,omitempty"`
}

func (r *Router) scopedGlob(ctx context.Context, argsJSON string) (string, error) {
	var input scopedGlobInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("glob: invalid args: %w", err)
	}
	if input.Pattern == "" {
		return "[]", nil
	}
	root, err := r.resolveNodePath(ctx, input.Path, false)
	if err != nil {
		return "", err
	}
	walkCtx, cancelWalk := walkContext(ctx, r.walkTimeout())
	defer cancelWalk()
	results := make([]string, 0)
	err = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			// 跳过隐藏目录与重目录（构建产物/依赖/版本控制），避免
			// **/* 全树遍历卡顿（对齐 ripgrep 默认忽略语义）。
			if (strings.HasPrefix(info.Name(), ".") || heavyDirNames[info.Name()]) && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		select {
		case <-walkCtx.Done():
			return filepath.SkipAll // 超时 = 另一种截断，返回已收集结果
		default:
		}
		if matchGlobPattern(input.Pattern, path) || matchGlobPattern(input.Pattern, info.Name()) {
			display, _ := r.deps.ProjectScope.RelativeFor(r.sessionKey(ctx), path)
			results = append(results, display)
		}
		return nil
	})
	if err != nil && len(results) == 0 {
		return "", fmt.Errorf("glob: walk: %w", err)
	}
	output, err := json.Marshal(results)
	if err != nil {
		return "", fmt.Errorf("glob: marshal: %w", err)
	}
	return string(output), nil
}

// walkTimeout 返回 glob/grep 目录遍历超时（limits.walk_timeout，默认 30s；
// 0 = 不限制）。遍历是 IO 密集操作，慢盘/大仓库下必须有界。
func (r *Router) walkTimeout() time.Duration {
	if r.deps.WalkTimeoutSec <= 0 {
		return 0
	}
	return time.Duration(r.deps.WalkTimeoutSec) * time.Second
}

// walkContext 构造遍历上下文：超时 >0 时包 WithTimeout；0 = 不限制
// （直接返回原 ctx——WithTimeout(ctx, 0) 会立即过期，语义错误）。
func walkContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

// heavyDirNames 是遍历时跳过的重目录（构建产物/依赖/版本控制；对齐
// ripgrep 默认忽略，避免全树遍历在慢盘上卡顿）。
var heavyDirNames = map[string]bool{
	"node_modules": true, "build": true, "out": true, "vendor": true,
	"__pycache__": true, ".venv": true, "venv": true, "target": true,
	"obj": true, "bin": true, "coverage": true, "dist": true,
}

// matchGlobPattern 是 glob 模式匹配（正斜杠语义，路径统一 ToSlash 后
// 匹配；支持 ** 递归通配——filepath.Match 不支持 ** 且 Windows 上模式
// 正斜杠与路径反斜杠不匹配，导致 **/* 恒空）。
func matchGlobPattern(pattern, path string) bool {
	return globMatch(filepath.ToSlash(pattern), filepath.ToSlash(path))
}

// globMatch 递归匹配按 "/" 切分的 glob 模式与路径：
//   - ** 匹配任意段（0+）；**/ 匹配 0+ 段前缀；
//   - * 匹配单段内任意字符；? 匹配单字符；
//   - 其余字符字面匹配。
func globMatch(pattern, path string) bool {
	if pattern == "" {
		return path == ""
	}
	if path == "" {
		return pattern == "**"
	}
	if pattern == "**" {
		return true
	}
	if strings.HasPrefix(pattern, "**/") {
		// **/ 匹配 0 段（跳过）或 1 段（消费路径首段后继续）。
		return globMatch(pattern[3:], path) || globMatch(pattern, afterFirstSegment(path))
	}
	if !globSegmentMatch(beforeFirstSegment(pattern), beforeFirstSegment(path)) {
		return false
	}
	return globMatch(afterFirstSegment(pattern), afterFirstSegment(path))
}

// globSegmentMatch 匹配单段（无分隔符；* 任意、? 单字符、字面）。
func globSegmentMatch(pattern, segment string) bool {
	if pattern == "" {
		return segment == ""
	}
	if segment == "" {
		return allStars(pattern)
	}
	switch pattern[0] {
	case '*':
		// 贪心：* 匹配 0+ 字符，剩余模式继续。
		return globSegmentMatch(pattern[1:], segment) || globSegmentMatch(pattern, segment[1:])
	case '?':
		return globSegmentMatch(pattern[1:], segment[1:])
	default:
		if pattern[0] != segment[0] {
			return false
		}
		return globSegmentMatch(pattern[1:], segment[1:])
	}
}

func beforeFirstSegment(value string) string {
	if index := strings.IndexByte(value, '/'); index >= 0 {
		return value[:index]
	}
	return value
}

func afterFirstSegment(value string) string {
	if index := strings.IndexByte(value, '/'); index >= 0 {
		return value[index+1:]
	}
	return ""
}

func allStars(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] != '*' {
			return false
		}
	}
	return len(value) > 0
}

type scopedWriteFileInput struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (r *Router) scopedWriteFile(ctx context.Context, argsJSON string) (string, error) {
	var input scopedWriteFileInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("write_file: invalid args: %w", err)
	}
	if input.Path == "" {
		return "", fmt.Errorf("write_file: path is required")
	}
	path, err := r.resolveNodePath(ctx, input.Path, true)
	if err != nil {
		return "", err
	}
	// 写路径经文件系统 actor（per-path 串行化——并行子代理写同一文件互斥，
	// 见 P0 文件操作 Actor 化设计）。
	if err := r.deps.FileSystem.Write(path, []byte(input.Content)); err != nil {
		return "", fmt.Errorf("write_file: write %q: %w", input.Path, err)
	}
	return receiptJSON("write_file", map[string]any{
		"status": "ok", "path": input.Path, "size": len(input.Content),
	})
}

type scopedEditFileInput struct {
	Path      string `json:"path"`
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

func (r *Router) scopedEditFile(ctx context.Context, argsJSON string) (string, error) {
	var input scopedEditFileInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("edit_file: invalid args: %w", err)
	}
	if input.Path == "" || input.OldString == "" {
		return "", fmt.Errorf("edit_file: path and old_string are required")
	}
	path, err := r.resolveNodePath(ctx, input.Path, true)
	if err != nil {
		return "", err
	}
	// 读-改-写经文件系统 actor 原子化（锁内 read-modify-write，同路径串行）。
	count, err := r.deps.FileSystem.Edit(path, input.OldString, input.NewString)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("edit_file: old_string not found in %q", input.Path)
		}
		return "", fmt.Errorf("edit_file: %q: %w", input.Path, err)
	}
	return receiptJSON("edit_file", map[string]any{
		"status": "ok", "path": input.Path, "replacements": count,
	})
}

type scopedBashInput struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
	Workdir string `json:"workdir,omitempty"`
	// Stdin 是**命令的 stdin 数据**（与 command 正交）：数据拼进命令正文就要过
	// shell 词法与代码页，任何一处漏转义都是静默改数据。
	Stdin string `json:"stdin,omitempty"`
	// Background 是**已废弃的旧入参**：它只被兼容解析，用来把老会话/老提示词送来的
	// `background=true` 明确拒掉并指向 bash_bg。保留字段而不是删掉，是为了让这次拒绝
	// 有话说——静默当成同步执行等于把"后台"偷偷变成"前台"。
	Background bool `json:"background,omitempty"`
	// Description 同上：旧 background 形态的行标题，现在只在 bash_bg 里有意义。
	Description string `json:"description,omitempty"`
}
type scopedBashResult struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

// BashDiagnosticEvent describes a boundary crossed by scopedBash. It is
// deliberately metadata-only: command text, arguments, working directories,
// output, and account data must never enter diagnostic logs.
//
// 形状的唯一事实源在 `contract/dto`（D-M1-7）：前端诊断面不再为一个只读事件
// 结构直接 import 本包。这里是同身份别名，调用点与签名零改动。
type BashDiagnosticEvent = dto.BashDiagnosticEvent

// BashDiagnosticObserver receives best-effort scoped bash stage events.
// Implementations should return promptly; observer failures are isolated from
// the tool call itself.
type BashDiagnosticObserver = dto.BashDiagnosticObserver

func (r *Router) scopedBash(ctx context.Context, argsJSON string) (output string, returnedErr error) {
	defer func() {
		if returnedErr != nil {
			r.observeBash(BashDiagnosticEvent{Stage: "bash.handler.return.error", Err: returnedErr})
			return
		}
		r.observeBash(BashDiagnosticEvent{Stage: "bash.handler.return"})
	}()
	var input scopedBashInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("bash: invalid args: %w", err)
	}
	// background 已经搬去 bash_bg。旧入参一律拒绝：静默当成同步执行是"请求的和执行的
	// 不是同一件事"，而静默转后台是"结果突然不在这一轮里"——两条都不能做。
	if input.Background && !r.asyncEnabled() {
		return "", fmt.Errorf("bash: %s", asyncDisabledText)
	}
	if input.Background {
		return "", fmt.Errorf("bash: background=true 已废弃；后台受管命令改用 bash_bg（派发即返回受理回执，取回/终止/销项走 bg_manage）")
	}
	if input.Command == "" {
		return receiptJSON("bash", map[string]any{
			"stdout": "", "stderr": "", "exit_code": 0,
		})
	}
	if err := r.auditSerialTimeout("bash", input.Timeout); err != nil {
		return "", err
	}
	r.observeBash(BashDiagnosticEvent{Stage: "bash.resolve.start"})
	workdir, err := r.resolveNodePath(ctx, input.Workdir, false)
	if err != nil {
		r.observeBash(BashDiagnosticEvent{Stage: "bash.resolve.error", Err: err})
		return "", err
	}
	r.observeBash(BashDiagnosticEvent{Stage: "bash.resolve.done"})
	return r.executeScopedBash(ctx, input.Command, input.Stdin, input.Timeout, workdir)
}

// executeScopedBash 是 bash 的同步执行路径：授权与路径解析已经在调用方完成，
// 这里是"已经批准之后的执行"。执行必经执行网关（2026-11-20 沙箱改造 M3）：
// 2026-08-04 的回滚撤销的是"沙箱接口装配了但没人调用"的死字段——现在是真实
// 接入（provider 按 Spec 实施并如实回报能力），strict 档能力不足 fail closed。
func (r *Router) executeScopedBash(ctx context.Context, command, stdinData string, timeoutSec int, workdir string) (string, error) {
	shell, shellArgs := scopedBashCommand(command)
	r.observeBash(BashDiagnosticEvent{Stage: "bash.command.prepared", Shell: filepath.Base(shell), Session: r.sessionKey(ctx)})
	timeout := r.scopedToolTimeout(timeoutSec)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	req := r.bashExecutionRequest(ctx, workdir, shell, shellArgs, stdinData, &stdout, &stderr)
	r.observeBash(BashDiagnosticEvent{Stage: "bash.process.starting", Shell: filepath.Base(shell), Session: r.sessionKey(ctx)})
	result, err := r.gateway.Run(runCtx, req)
	if err != nil {
		if _, ok := err.(*dto.CapabilityError); ok {
			// strict 能力不足：fail closed（这是结构化拒绝，不是执行失败）。
			r.observeBash(BashDiagnosticEvent{Stage: "bash.process.start.error", Shell: filepath.Base(shell), Session: r.sessionKey(ctx), Err: err})
			return "", fmt.Errorf("bash: %w", err)
		}
		r.observeBash(BashDiagnosticEvent{Stage: "bash.process.start.error", Shell: filepath.Base(shell), Session: r.sessionKey(ctx), Err: err})
		return "", fmt.Errorf("bash: %w", err)
	}
	r.observeBash(BashDiagnosticEvent{Stage: "bash.process.started", Shell: filepath.Base(shell), Session: r.sessionKey(ctx)})
	// 起命令之后的**唯一一处**退化读数（两条起命令点都读它）：树挂不上时把"终止只及直接
	// 子进程"说出去，否则这件事对调用方不可见（③U5）。
	r.noteProcessTreeDegraded(filepath.Base(shell), result.Degraded)
	if result.Exit.TimedOut {
		r.observeBash(BashDiagnosticEvent{Stage: "bash.timeout", Shell: filepath.Base(shell), Session: r.sessionKey(ctx), Err: runCtx.Err()})
		return "", fmt.Errorf("bash: timeout after %v", timeout)
	}
	if result.Exit.Canceled {
		r.observeBash(BashDiagnosticEvent{Stage: "bash.canceled", Shell: filepath.Base(shell), Session: r.sessionKey(ctx), Err: runCtx.Err()})
		return "", fmt.Errorf("bash: %w", runCtx.Err())
	}
	r.observeBash(BashDiagnosticEvent{Stage: "bash.process.exited", Shell: filepath.Base(shell), Session: r.sessionKey(ctx), ExitCode: result.Exit.ExitCode})
	bashResult := scopedBashResult{Stdout: strings.TrimSpace(stdout.String()), Stderr: strings.TrimSpace(stderr.String()), ExitCode: result.Exit.ExitCode}
	// docker 自动恢复（根治，2026-08-07）：真实环境有 docker CLI 但 Docker
	// Desktop 守护进程未运行时，命令失败并匹配 daemon-down 模式 → 自动启动
	// 守护进程（limits.disable_docker_auto_start 可关）→ 就绪后重跑一次（同一条网关）。
	if bashResult.ExitCode != 0 && !r.deps.DisableDockerAutoStart &&
		r.deps.DockerDaemonDown(bashResult.Stdout, bashResult.Stderr) && r.deps.DockerCLIPath() != "" {
		r.observeBash(BashDiagnosticEvent{Stage: "bash.docker.recovery", Shell: filepath.Base(shell), Session: r.sessionKey(ctx)})
		startErr := r.deps.EnsureDocker(ctx)
		if startErr == nil {
			// 重跑（新超时上下文；原 runCtx 可能已耗尽）。
			retryCtx, retryCancel := context.WithTimeout(ctx, timeout)
			var retryOut, retryErrBuf bytes.Buffer
			retryReq := r.bashExecutionRequest(ctx, workdir, shell, shellArgs, stdinData, &retryOut, &retryErrBuf)
			retryResult, retryErr := r.gateway.Run(retryCtx, retryReq)
			retryCancel()
			if retryErr == nil {
				r.noteProcessTreeDegraded(filepath.Base(shell), retryResult.Degraded)
				if !retryResult.Exit.TimedOut && !retryResult.Exit.Canceled {
					r.observeBash(BashDiagnosticEvent{Stage: "bash.docker.retry.ok", Shell: filepath.Base(shell)})
					return bashLocalReceipt(ctx, scopedBashResult{
						Stdout: strings.TrimSpace(retryOut.String()), Stderr: strings.TrimSpace(retryErrBuf.String()), ExitCode: 0,
					}, retryResult.Summary)
				}
			}
			r.observeBash(BashDiagnosticEvent{Stage: "bash.docker.retry.failed", Shell: filepath.Base(shell)})
			bashResult.Stderr = strings.TrimSpace(retryErrBuf.String()) + r.deps.DockerHint(nil)
			if retryOut.Len() > 0 {
				bashResult.Stdout = strings.TrimSpace(retryOut.String())
			}
			bashResult.ExitCode = 1
		} else {
			bashResult.Stderr = strings.TrimSpace(bashResult.Stderr) + r.deps.DockerHint(startErr)
			bashResult.ExitCode = 1
		}
	}
	return bashLocalReceipt(ctx, bashResult, result.Summary)
}

// bashExecutionRequest 组装 bash 工具的执行请求（同步链与 docker 重试共用一份，
// 防止两条路径的字段漂移）。
func (r *Router) bashExecutionRequest(ctx context.Context, workdir, shell string, shellArgs []string, stdinData string, stdout, stderr io.Writer) ExecutionRequest {
	var stdin io.Reader
	if stdinData != "" {
		stdin = strings.NewReader(stdinData)
	}
	return ExecutionRequest{
		Tool:              BashToolName,
		Class:             classForTool(BashToolName),
		SessionID:         r.sessionKey(ctx),
		WorkspaceRoot:     r.workspaceRootFor(ctx),
		WorkspaceRevision: r.workspaceRevisionFor(ctx),
		Workdir:           workdir,
		ShellPath:         shell,
		ShellArgs:         shellArgs,
		Stdin:             stdin,
		Stdout:            stdout,
		Stderr:            stderr,
	}
}

// workspaceRevisionFor 解析作用根的绑定版本（M-C 审计锚；无 ProjectScope = 0）。
func (r *Router) workspaceRevisionFor(ctx context.Context) uint64 {
	if r.deps.ProjectScope == nil {
		return 0
	}
	return r.deps.ProjectScope.RevisionFor(r.sessionKey(ctx))
}

// workspaceRootFor 解析本次执行的作用根：worktree 节点用节点根；其余按会话键取
// 项目根，未绑定回退进程默认根。判据只在 scopedRootFor 一处（权限门 v2 的可写根
// 读同一份，见 PathFactsFor）。
func (r *Router) workspaceRootFor(ctx context.Context) string {
	return scopedRootFor(r.deps, ctx)
}

func (r *Router) observeBash(event BashDiagnosticEvent) {
	if r == nil || r.deps.ObserveBash == nil {
		return
	}
	// Diagnostics cannot alter a production tool call, even when a consumer
	// accidentally panics.
	defer func() { _ = recover() }()
	r.deps.ObserveBash(event)
}

// noteProcessTreeDegraded 是同步链**唯一的退化读数落点**：执行体报 Degraded 时，
// "这条命令的终止只及直接子进程"必须说得出口。
//
// 为什么要有它（③U5）：装配早就只有一份（现在在 backend/limit/sandbox 的 native
// provider），但读数只有后台链有——探针把 `Degraded` 折进 `AsyncRunInfo.Degraded`
// （工作表格那一栏）与观察行"· 进程树挂不上，终止只及直接子进程"（async_probe.go）。
// 同步链过去把树放在局部变量里，从头到尾没人读过 `Degraded()`，于是同一件事对前台
// 调用方**完全不可见**：命令照跑、输出照给，用户不知道"停止"打不到孙进程。
//
// 判据只有一处（执行体的 `Degraded()`），两条链读的是同一个事实；后台链不需要这条
// 事件（它的读数比一行日志细），所以这里只服务同步链。不退化时一个字都不说——正常
// 机器上 Job 建得出来，同步链的诊断阶段序列与从前一致。
func (r *Router) noteProcessTreeDegraded(shell string, degraded bool) {
	if r == nil || !degraded {
		return
	}
	r.observeBash(BashDiagnosticEvent{Stage: bashProcessDegradedStage, Shell: shell})
}

// bashProcessDegradedStage 是退化读数的阶段名（一个常量，免得两处起命令点各写一遍字面量）。
const bashProcessDegradedStage = "bash.process.degraded"

// scopedBashCommand 按**装配期解析出的那一份实际壳结论**起命令（见 shell_fact.go）。
//
// Git for Windows supplies Bash on supported Windows development hosts; using
// PowerShell first would reject ordinary model commands such as "pwd && ls -la".
// 探针（固定路径 → PATH → PowerShell/cmd 兜底）只在 ResolveShellFact 里跑一次；这里不再
// 每次调用现算——否则"执行层用哪个壳"与"模型面/权限表以为用的是哪个壳"会各算各的（审计 D4）。
func scopedBashCommand(command string) (string, []string) {
	fact := ResolveShellFact()
	return fact.Path, shellCommandArgs(fact.Kind, command)
}

// scopedToolTimeout 解析 bash 类工具的默认超时：优先显式 tool_call_timeout
// 配置（limits.tool_call_timeout；0 = 无限制）；当后台作业面常驻（asyncEnabled）
// 时，同步 bash 的有效上限严格受 serialBashBudget（2 分钟）约束，超长任务分流到 bash_bg。
func (r *Router) scopedToolTimeout(requestedSeconds int) time.Duration {
	timeout := r.deps.ToolCallTimeout
	if timeout <= 0 {
		timeout = time.Duration(r.deps.ToolCallTimeoutSec) * time.Second
	}
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	if requestedSeconds > 0 {
		timeout = time.Duration(requestedSeconds) * time.Second
	}
	if r.asyncEnabled() && timeout > serialBashBudget {
		timeout = serialBashBudget
	}
	return timeout
}

func readFileDescription() string {
	return "Read a file inside the bound project. Supports full-file reading (when both start_line and end_line are omitted) or 1-based inclusive line-range reading via optional start_line and/or end_line (specify neither, either, or both). Files exceeding the configured read_file_max_bytes size limit fail before reading; use read_tool_result to inspect archived large tool outputs."
}

func readFileSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Relative path to the file inside the bound project.",
			},
			"start_line": map[string]interface{}{
				"type":        "integer",
				"description": "Optional 1-based inclusive start line (omit to start from line 1).",
			},
			"end_line": map[string]interface{}{
				"type":        "integer",
				"description": "Optional 1-based inclusive end line (omit to read through end of file).",
			},
		},
		"required": []string{"path"},
	}
}
func grepSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"pattern": map[string]interface{}{"type": "string"}, "path": map[string]interface{}{"type": "string"}, "glob": map[string]interface{}{"type": "string"}, "max_results": map[string]interface{}{"type": "integer"}}, "required": []string{"pattern"}}
}
func globSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"pattern": map[string]interface{}{"type": "string"}, "path": map[string]interface{}{"type": "string"}}, "required": []string{"pattern"}}
}
func writeFileSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"path": map[string]interface{}{"type": "string"}, "content": map[string]interface{}{"type": "string"}}, "required": []string{"path", "content"}}
}
func editFileSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"path": map[string]interface{}{"type": "string"}, "old_string": map[string]interface{}{"type": "string"}, "new_string": map[string]interface{}{"type": "string"}}, "required": []string{"path", "old_string", "new_string"}}
}

// ── 串行 bash 的时长预算 ─────────────────────────────────────────────────

// serialBashBudget 是串行 bash 的时长预算：预期跑得更久的命令必须派发到后台作业面
// （bash_bg），而不是把串行入口的 timeout 抬上去。
//
// 2 分钟是串行同步命令的硬分流线：同步 bash 仅用于有界快速检查与单包定向验证，
// 超过 2 分钟的构建/测试/扫描一律分流到 bash_bg（派发即返回，由后台 board 自动回填）。
const serialBashBudget = 2 * time.Minute

// serialBashBudgetLabel 把预算写成给模型读的文案（"5 minutes"）。描述、错误消息与
// 系统提示词用的是同一个词，且都从这里派生——数字改了文案跟着改，改不动的只有
// assets/system/instructions.md 里那一处，由 TestSerialBashBudgetAgreesWithPrompt 钉住。
func serialBashBudgetLabel() string {
	return fmt.Sprintf("%d minutes", int(serialBashBudget/time.Minute))
}

// auditSerialTimeout 审查串行入口**声明的**时长：超预算就拒绝，不截断、也不静默跑下去。
//
// 为什么拒绝而不是按预算截断：截断是静默降级——模型以为给了 30 分钟，命令在第 5 分钟
// 被杀，工作白做且没有任何信号说明该换入口；拒绝则把唯一的正确动作（派发到 bash_bg）
// 直接写回给模型。
//
// 只在作业面常驻时审查：作业面关闭（limits.async_exec.enabled=false）时没有 bash_bg
// 可派发，此时拒绝一条长命令等于既不执行也不给替代路径——那时旧口径（显式 timeout
// 说了算）才是诚实的。没声明 timeout 的调用同样不受影响：没有"声明的时长"可审查，
// 长命令该走后台这件事由工具描述与系统提示词负责说明。
func (r *Router) auditSerialTimeout(toolName string, requestedSeconds int) error {
	if requestedSeconds <= 0 || !r.asyncEnabled() {
		return nil
	}
	if time.Duration(requestedSeconds)*time.Second <= serialBashBudget {
		return nil
	}
	return fmt.Errorf("%s: timeout %ds 超过串行预算 %s；预期跑得更久的命令改用 bash_bg 派发"+
		"（后台受管：派发即返回受理回执，取回走 bg_job_manage(op=fetch, handle)，终止走 op=kill）",
		toolName, requestedSeconds, serialBashBudgetLabel())
}

// bashDescription 说明 bash 的边界：**串行、同步**，写与读都走它（bash_read 已删除）。
//
// 时长边界（"超过预算的命令不属于串行入口"）必须写在描述里：服务端只拦得住显式声明的
// timeout，而没声明的那种正是最容易跑成 30 分钟串行的那一类。
func bashDescription() string {
	return "Run a command with its working directory constrained to the bound project. " +
		"This is not an OS sandbox. It is the one shell entry (read or write): read-only " +
		"inspection commands on the allow-list run without approval, everything else asks. " +
		"It is serial and synchronous — it holds the turn while the " +
		"command runs — and it refuses a `timeout` above its " + serialBashBudgetLabel() +
		" budget: commands expected to take longer belong to bash_bg, whose call returns only " +
		"an acceptance receipt. " +
		"Pass `stdin` for data the command should read on its standard input (byte-transparent); " +
		"never splice data into `command`. " +
		// 实际壳是**装配期解析一次的事实**（见 shell_fact.go）：模型写命令前必须知道
		// 自己写的是哪种方言，否则命令会"过闸即死"（审计 D4）。
		ResolveShellFact().DialectHint()
}

// bashSchema 下发 bash 入参。
func bashSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"command": map[string]interface{}{"type": "string"},
			"timeout": map[string]interface{}{"type": "integer"},
			"workdir": map[string]interface{}{"type": "string"},
			// stdin 是**数据通道**（与 command 正交）：数据拼进命令正文就要过 shell 词法
			// 与代码页，任何一处漏转义都是静默改数据；这里原样喂给进程的标准输入。
			"stdin": map[string]interface{}{
				"type": "string",
				"description": "Data piped to the command's stdin (byte-transparent). " +
					"Use it instead of splicing data into `command`.",
			},
		},
		"required": []string{"command"},
	}
}
