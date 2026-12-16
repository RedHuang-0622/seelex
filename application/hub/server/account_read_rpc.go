package server

import (
	"context"
	"encoding/json"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func handleAccountList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.AccountRouteParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.list 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-..."}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.list 参数非法: "+err.Error(),
			"账号读面也必须显式带 session_id，由板路由到所属 sessiond")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodAccountList,
		apphub.UnitMethodAccountList, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.AccountListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "account.list 回执非法: "+err.Error(),
			"宿主必须回 AccountListResult；凭据不得进入回执")
	}
	return &result, nil
}

func handleAccountSelect(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	params, refusal := decodeAccountRef(frame, contracthub.MethodAccountSelect)
	if refusal != nil {
		return nil, refusal
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodAccountSelect,
		apphub.UnitMethodAccountSelect, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.AccountSelectResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "account.select 回执非法: "+err.Error(),
			"宿主必须回 AccountSelectResult")
	}
	if delta, err := s.commitSettingsDelta(ctx, params.SessionID, dto.SettingsSession, params.SessionID, map[string]any{
		"op": contracthub.MethodAccountSelect, "name": params.Name,
	}); err != nil {
		result.SettingsError = err.Error()
	} else {
		result.SettingsVersion = delta.ToVersion
	}
	return &result, nil
}

func handleAccountBalance(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	params, refusal := decodeAccountRef(frame, contracthub.MethodAccountBalance)
	if refusal != nil {
		return nil, refusal
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodAccountBalance,
		apphub.UnitMethodAccountBalance, params)
	if refusal != nil {
		return nil, refusal
	}
	var result dto.AccountBalance
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "account.balance 回执非法: "+err.Error(),
			"宿主必须回 dto.AccountBalance")
	}
	return &result, nil
}

func decodeAccountRef(frame contracthub.Frame, method string) (contracthub.AccountRefParams, *contracthub.ProtocolError) {
	var params contracthub.AccountRefParams
	if err := frame.DecodeParams(&params); err != nil {
		return params, protocolError(LocalCodeBadFrame, method+" 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","name":"agent-1"}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	params.Name = strings.TrimSpace(params.Name)
	if err := params.Validate(); err != nil {
		return params, protocolError(LocalCodeBadFrame, method+" 参数非法: "+err.Error(),
			"session_id 与 name 都必须显式给出")
	}
	return params, nil
}

func handleWorkspaceRead(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.WorkspaceReadParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "workspace.read 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","op":"envs|tree|count|file|diff|git_log|repos|changes|commit"}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	params.Op = strings.TrimSpace(params.Op)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "workspace.read 参数非法: "+err.Error(),
			"session_id 与合法 op 必填")
	}
	// op=catalog 是**板侧事实**（workspace_index.json 的项目清单 + 会话绑定表），
	// 不需要会话宿主的运行态：板自己答得出时不走 host.invoke（见 workspaceCatalogSource）。
	if params.Op == contracthub.WorkspaceReadOpCatalog {
		if source, ok := s.opts.WorkspaceBinder.(workspaceCatalogSource); ok {
			return answerWorkspaceCatalogLocally(source, params.SessionID)
		}
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodWorkspaceRead,
		apphub.UnitMethodWorkspaceRead, params)
	if refusal != nil {
		return nil, refusal
	}
	var result protocolWorkspaceReadResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "workspace.read 回执非法: "+err.Error(),
			"宿主必须按 op 回 WorkspaceReadResult 的对应字段")
	}
	return &result, nil
}

// protocolWorkspaceReadResult is the decode-side spelling of the one shared
// wire shape. Keeping the alias local makes the transport package read as a
// codec while ownership of the shape stays in contract/hub.
type protocolWorkspaceReadResult = contracthub.WorkspaceReadResult

// workspaceCatalogSource 是「板自己也答得出 workspace.read(op=catalog)」的**可选**
// 窄端口（实现见 boot/hubapp 的 hubWorkspaceBinder.WorkspaceCatalog）。
//
// 为什么必须由板来答：catalog 回执是板侧持久事实（项目清单 + 会话→工作区绑定表），
// 不是宿主进程的运行态；而所有走宿主的路由都要过 host.invoke 的激活闸门
// （host_invoke.go 的 ensureHostForInvoke → Wake），给一个没驻留的会话**唤起一个
// sessiond**。GUI 冷启动首帧的快照（gui/driver_deps.go 的附加读面）读的正是这一份：
// 一旦要求唤醒宿主，「首帧不得拉起空闲 sessiond」（P0-3，gui/README.md）与「首帧
// 必须有工作区分组依据」就成了互斥的两条——首帧只能整屏折进「未关联会话」。
//
// 判据与宿主侧同源（boot/sessiondapp 的 op=catalog 分支）：两边都投影同一份
// store/workspace 的 List()/AllBindings()，这里不重写第二套归属规则。
//
// **可选**（类型断言而不是新增 Options 字段）：没装配 WorkspaceBinder 的板
// （没有 --store-path，也就没有工作区索引可读）继续走原来的宿主路由，行为逐字不变。
type workspaceCatalogSource interface {
	WorkspaceCatalog() ([]protocol.WorkspaceInfo, map[string]string, error)
}

// answerWorkspaceCatalogLocally 用板自己持有的工作区投影回答 catalog，**不触达
// invokeOwner/Wake**（因此不影响任何宿主的驻留态）。
//
// 回执形状与宿主侧逐字段对齐：Workspaces = 项目清单，SessionWorkspaces = 绑定表，
// CurrentWorkspace = 该会话绑定的那个项目（没绑定/绑定指向已删除项目则为 nil）。
// 索引读不出来时显式失败：回一份空目录会把首帧的"还不知道"渲染成"真的没绑工作区"。
func answerWorkspaceCatalogLocally(
	source workspaceCatalogSource,
	sessionID string,
) (*contracthub.WorkspaceReadResult, *contracthub.ProtocolError) {
	workspaces, bindings, err := source.WorkspaceCatalog()
	if err != nil {
		return nil, protocolError(LocalCodeReadFailed, "workspace.read(catalog) 板侧读取失败: "+err.Error(),
			"工作区索引读不出来时不得回空目录：那会把首帧整屏会话折进「未关联会话」")
	}
	result := &contracthub.WorkspaceReadResult{
		Workspaces:        append([]protocol.WorkspaceInfo(nil), workspaces...),
		SessionWorkspaces: make(map[string]string, len(bindings)),
	}
	for id, workspaceID := range bindings {
		if strings.TrimSpace(id) == "" || strings.TrimSpace(workspaceID) == "" {
			continue
		}
		result.SessionWorkspaces[id] = workspaceID
	}
	if currentID := result.SessionWorkspaces[strings.TrimSpace(sessionID)]; currentID != "" {
		for index := range result.Workspaces {
			if result.Workspaces[index].ID == currentID {
				current := result.Workspaces[index]
				result.CurrentWorkspace = &current
				break
			}
		}
	}
	return result, nil
}
