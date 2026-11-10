package gui

import (
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func (bridge *Bridge) CreateWorkspace(name, rootPath, gitRemote string) error {
	return bridge.deps.WorkspaceActions.CreateWorkspace(bridge.requestContext(), name, rootPath, gitRemote)
}

// CreateWorkspaces 批量登记项目（不绑定当前会话）；前端在确认 temp list 后一次提交。
func (bridge *Bridge) CreateWorkspaces(requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error) {
	return bridge.deps.WorkspaceCatalog.CreateWorkspaces(bridge.requestContext(), requests)
}

func (bridge *Bridge) BindWorkspace(workspaceID string) error {
	return bridge.deps.WorkspaceActions.BindWorkspace(bridge.requestContext(), workspaceID)
}

// UnbindWorkspace 解绑当前视图会话/草稿的工作区（D21：解绑要写视图投影，失败必须
// 让前端看见——静默失败会让界面继续显示旧工作区）。
func (bridge *Bridge) UnbindWorkspace() error {
	return bridge.deps.WorkspaceActions.UnbindWorkspace(bridge.requestContext())
}

// WorkspaceEnvironments 读指定项目的环境表与默认环境名。
func (bridge *Bridge) WorkspaceEnvironments(projectID string) ([]protocol.WorkspaceEnvironmentInfo, string, error) {
	if bridge.deps.WorkspaceCatalog == nil {
		return nil, "", errors.New("gui: WorkspaceCatalog 未装配")
	}
	return bridge.deps.WorkspaceCatalog.WorkspaceEnvironments(bridge.requestContext(), strings.TrimSpace(projectID))
}

// SetWorkspaceEnvironment 写一个项目环境（口令三态；Delete=true 则删除）。
func (bridge *Bridge) SetWorkspaceEnvironment(projectID, name string, change protocol.WorkspaceEnvironmentChange) (protocol.WorkspaceEnvironmentInfo, error) {
	if bridge.deps.WorkspaceCatalog == nil {
		return protocol.WorkspaceEnvironmentInfo{}, errors.New("gui: WorkspaceCatalog 未装配")
	}
	return bridge.deps.WorkspaceCatalog.SetWorkspaceEnvironment(bridge.requestContext(), strings.TrimSpace(projectID), name, change)
}

// DeleteWorkspaceEnvironment 删除一个项目环境（连同它的口令）。
func (bridge *Bridge) DeleteWorkspaceEnvironment(projectID, name string) error {
	if bridge.deps.WorkspaceCatalog == nil {
		return errors.New("gui: WorkspaceCatalog 未装配")
	}
	return bridge.deps.WorkspaceCatalog.DeleteWorkspaceEnvironment(bridge.requestContext(), strings.TrimSpace(projectID), name)
}

// SetDefaultWorkspaceEnvironment 指定项目默认环境（空串 = 取消默认）。
func (bridge *Bridge) SetDefaultWorkspaceEnvironment(projectID, name string) error {
	if bridge.deps.WorkspaceCatalog == nil {
		return errors.New("gui: WorkspaceCatalog 未装配")
	}
	return bridge.deps.WorkspaceCatalog.SetDefaultWorkspaceEnvironment(bridge.requestContext(), strings.TrimSpace(projectID), name)
}

// SessionSSHState 读当前视图会话的固定工作环境。
func (bridge *Bridge) SessionSSHState() (protocol.SessionSSHInfo, error) {
	if bridge.deps.SessionSSH == nil {
		return protocol.SessionSSHInfo{}, errors.New("gui: SessionSSH 未装配")
	}
	return bridge.deps.SessionSSH.State(bridge.requestContext(), bridge.viewSnapshot().Session.ID)
}

// SetSessionSSHEnv 首次固定当前视图会话的工作环境。绑定后不可修改或清空；
// 换环境必须新建会话。
func (bridge *Bridge) SetSessionSSHEnv(projectID, env string) (protocol.SessionSSHInfo, error) {
	if bridge.deps.SessionSSH == nil {
		return protocol.SessionSSHInfo{}, errors.New("gui: SessionSSH 未装配")
	}
	return bridge.deps.SessionSSH.SetEnv(bridge.requestContext(), bridge.viewSnapshot().Session.ID, strings.TrimSpace(projectID), env)
}

// SetSessionSSHAllowed 是旧会话放权状态的兼容写面；新流程以固定环境为准。
func (bridge *Bridge) SetSessionSSHAllowed(envs []string) (protocol.SessionSSHInfo, error) {
	if bridge.deps.SessionSSH == nil {
		return protocol.SessionSSHInfo{}, errors.New("gui: SessionSSH 未装配")
	}
	return bridge.deps.SessionSSH.SetAllowed(bridge.requestContext(), bridge.viewSnapshot().Session.ID, envs)
}

// WorkspaceTree 转发工作树目录列表（参数与业务校验在 application 层）。
func (bridge *Bridge) WorkspaceTree(relPath string, depth int) (dto.TreeListing, error) {
	return bridge.deps.WorkspaceActions.Tree(bridge.requestContext(), relPath, depth)
}

// WorkspaceFileCount 转发工作区文件统计。
func (bridge *Bridge) WorkspaceFileCount() (dto.TreeCount, error) {
	return bridge.deps.WorkspaceActions.FileCount(bridge.requestContext())
}

// WorkspaceGitRepos 转发「工作区内 git 仓库发现」（仓库标签栏数据源；扫描边界、
// 剪枝与预算在 workspace 域内保证，应用层只做端口断言与文案回落）。
func (bridge *Bridge) WorkspaceGitRepos() (dto.GitReposResult, error) {
	return bridge.deps.WorkspaceCatalog.WorkspaceGitRepos(bridge.requestContext())
}

// WorkspaceGitLog 转发指定仓库的 git 提交记录（repo 相对工作区根，"." = 工作
// 区根；最近 limit 条提交 + 父提交拓扑；只读元数据，不含 diff/文件内容；
// 非 git 仓库返回 Result.Error）。
func (bridge *Bridge) WorkspaceGitLog(repo string, limit int) (dto.GitLogResult, error) {
	return bridge.deps.WorkspaceCatalog.GitLog(bridge.requestContext(), repo, limit)
}

// WorkspaceChanges 转发指定仓库的未提交改动（repo 口径同 WorkspaceGitLog；暂存/
// 未暂存/未跟踪/冲突；只读元数据——路径与状态字符，不含 diff/文件内容；
// 非 git 仓库返回 Result.Error 供面板显示错误态）。
func (bridge *Bridge) WorkspaceChanges(repo string, limit int) (dto.WorkspaceChangesResult, error) {
	return bridge.deps.WorkspaceCatalog.Changes(bridge.requestContext(), repo, limit)
}

// WorkspaceDiff 转发指定仓库的**只读 unified diff** 拉取（HITL 证据面 H1）：
// 审批卡与 review chip 共用这一条通道。repo 口径同 WorkspaceChanges；targets 是
// 工作区相对路径（+ 可选原路径，重命名两侧都要给才配得上对）。可见性边界
// （containment / 忽略目录 / 敏感文件名）与字节·行数预算在 workspace 层统一裁决：
// 被拦下的条目计入 Result.Filtered（面板显式说"另有 N 条未展示"），超预算的条目
// 置 Truncated（不静默截半截）。**diff 正文不进快照**，只有按需拉取这一条路。
func (bridge *Bridge) WorkspaceDiff(repo string, query dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error) {
	return bridge.deps.WorkspaceCatalog.Diff(bridge.requestContext(), repo, query)
}

// WorkspaceGitCommitDetail 转发指定仓库某个提交的改动文件清单（提交记录「点开
// 某一条」数据源；只读元数据——状态/路径/重命名原路径/±行数，不含 diff 或文件
// 内容；非 git 仓库返回 Result.Error 供面板显示错误态）。
func (bridge *Bridge) WorkspaceGitCommitDetail(repo, hash string, limit int) (dto.GitCommitDetail, error) {
	return bridge.deps.WorkspaceCatalog.CommitDetail(bridge.requestContext(), repo, hash, limit)
}

// WorkspaceGitCommitFileContent 转发指定仓库"某文件在某个提交时的内容"读取
// （提交记录「点开某个文件」数据源；字节来自 git 对象库，可见性边界与工作树
// 预览同一条；只读受控字节，不进快照，也不写回工作区）。
func (bridge *Bridge) WorkspaceGitCommitFileContent(repo, hash, relPath string, limit int64) (dto.FileContent, error) {
	return bridge.deps.WorkspaceCatalog.CommitFileContent(bridge.requestContext(), repo, hash, relPath, limit)
}

// WorkspaceFileContent 转发工作树文件预览读取（containment/敏感过滤/上限
// 在 application + workspace 层保证；只读受控字节，不进快照）。
func (bridge *Bridge) WorkspaceFileContent(relPath string, limit int64) (dto.FileContent, error) {
	return bridge.deps.WorkspaceActions.FileContent(bridge.requestContext(), relPath, limit)
}

// WorkspaceWriteFile 转发工作树文件写入（「文件详情」面板的编辑保存）：用户
// 自己按下的保存，是用户动作而不是主代理动作——不经过权限档位与执行选择页面；
// 可见性边界、二进制拒绝与原子发布在 application + workspace 层保证。
func (bridge *Bridge) WorkspaceWriteFile(relPath, content string) (dto.FileWriteResult, error) {
	return bridge.deps.WorkspaceActions.WriteFile(bridge.requestContext(), relPath, content)
}
