package registry

// execution_gateway_test.go —— 诚实迁移的验收钉（docs/2026-11-20-tool-sandbox-permission/plan.md
// 完成标准 3/4）：回执如实报实际隔离能力；strict 不可用时 fail closed。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/limit/sandbox"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
)

// 见 execution_intent.go：计划面与执行面同锚是"批准组合 = 执行组合"的前提。

// incapableStrictRunner 是"平台无法提供 strict 要求的能力"的替身
// （Windows v1 restricted provider 的真实形态：特权剥离有、文件/网络边界没有）。
type incapableStrictRunner struct{}

func (incapableStrictRunner) Probe(_ context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	return dto.SandboxCapabilities{
		Provider: "windows_restricted", Isolation: "cwd_gate",
		EnvScrubbed: true, PrivilegesStripped: true,
		Filesystem: false, Network: false,
		Degraded: true, Reason: "windows_restricted v1：文件/网络边界未实施",
	}, nil
}

func (incapableStrictRunner) Start(_ context.Context, _ dto.SandboxSpec, _ dto.SandboxCommand) (SandboxProcess, dto.SandboxCapabilities, error) {
	return nil, dto.SandboxCapabilities{}, nil
}

// TestBashReceiptReportsActualIsolation 钉住：本地 bash 回执必须带 execution 摘要，
// 且 cwd_gate 档如实标 degraded——"UI 说已隔离"与"执行层真隔离"是同一份读数。
func TestBashReceiptReportsActualIsolation(t *testing.T) {
	router := NewRouter(Deps{
		ToolCallTimeout:        time.Minute,
		DisableDockerAutoStart: true,
	})
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{
		SceneID: "x", Role: model.RoleSubAgent, BranchID: "x", WorkspaceID: t.TempDir(),
	})
	output, err := router.scopedBash(ctx, `{"command":"echo honesty-probe"}`)
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		ExitCode  int                  `json:"exit_code"`
		Execution dto.ExecutionSummary `json:"execution"`
	}
	if err := json.Unmarshal([]byte(output), &receipt); err != nil {
		t.Fatalf("回执不是 JSON: %v: %s", err, output)
	}
	if receipt.ExitCode != 0 {
		t.Fatalf("命令应成功，实际 exit=%d", receipt.ExitCode)
	}
	if receipt.Execution.Provider == "" || receipt.Execution.PolicyHash == "" {
		t.Fatalf("执行摘要缺柱子（provider/policy_hash）：%+v", receipt.Execution)
	}
	if receipt.Execution.Isolation != string(dto.SandboxCWDGate) || !receipt.Execution.Degraded {
		t.Fatalf("cwd_gate 档必须如实报 isolation=cwd_gate + degraded=true，实际 %+v", receipt.Execution)
	}
	if receipt.Execution.Reason == "" {
		t.Fatal("退化原因必须说出口")
	}
}

// TestBashStrictFailClosed 钉住：strict 档 + 平台无法提供文件/网络边界 → bash 调用
// 以结构化能力错误拒绝，进程不得启动（完成标准 4）。
func TestBashStrictFailClosed(t *testing.T) {
	// 用**真实 Manager**（平台 provider 全登记）：Windows 的 restricted v1 不实施
	// 文件/网络边界、Linux/macOS 无 bwrap/seatbelt 探测通过时同样缺边界——
	// strict 档在这条链上必须 fail closed（CapabilityError），任何进程都不得启动。
	manager, managerErr := sandbox.NewManager(sandbox.Config{Mode: "strict"},
		sandbox.NewRestricted(), sandbox.NewBwrap(), sandbox.NewSeatbelt())
	if managerErr != nil {
		t.Fatal(managerErr)
	}
	router := NewRouter(Deps{
		ToolCallTimeout:        time.Minute,
		DisableDockerAutoStart: true,
		Sandbox:                NewSandboxRunnerPort(manager),
		SandboxMode:            "strict",
	})
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{
		SceneID: "x", Role: model.RoleSubAgent, BranchID: "x", WorkspaceID: t.TempDir(),
	})
	_, err := router.scopedBash(ctx, `{"command":"echo should-not-run"}`)
	if err == nil {
		t.Fatal("strict + 能力缺失必须拒绝执行")
	}
	var capErr *dto.CapabilityError
	if !asCapabilityError(err, &capErr) {
		t.Fatalf("拒绝必须是结构化 CapabilityError，实际 %T: %v", err, err)
	}
	if len(capErr.Missing) == 0 {
		t.Fatalf("能力错误必须列出缺失能力：%v", err)
	}
}

// TestGatewayUnknownClassDeniedUnderStrict 钉住：未分类工具（unknown）在 strict 档
// 的网关入口直接拒绝（fail closed 的分类判据）。
func TestGatewayUnknownClassDeniedUnderStrict(t *testing.T) {
	gateway := NewExecutionGateway(incapableStrictRunner{}, dto.SandboxStrict)
	_, _, err := gateway.Start(context.Background(), ExecutionRequest{
		Tool: "mcp__unknown__tool", Class: dto.ExecutionClassUnknown,
	})
	if err == nil || !strings.Contains(err.Error(), "strict:unknown-deny") {
		t.Fatalf("unknown 类工具在 strict 下必须拒绝，实际 %v", err)
	}
}

// TestPlannedExecutionFlowsToApprovalCard 钉住 M5：权限判定链把计划执行面写进
// ctx——进程类工具的审批卡能拿到档位与 policy_hash（人批准的是完整组合）。
func TestPlannedExecutionFlowsToApprovalCard(t *testing.T) {
	planned := planForTool("bash", dto.SandboxCWDGate)
	if planned.Class != dto.ExecutionClassProcess {
		t.Fatalf("bash 应解析为 process 类，实际 %s", planned.Class)
	}
	if planned.Summary.PolicyHash == "" || planned.Summary.Isolation != string(dto.SandboxCWDGate) {
		t.Fatalf("计划摘要缺柱子：%+v", planned.Summary)
	}
	line := PlannedExecutionQuestionLine(planned)
	if !strings.Contains(line, "cwd_gate") || !strings.Contains(line, planned.Summary.PolicyHash) {
		t.Fatalf("审批卡执行面行必须带档位与哈希：%s", line)
	}
	// 计划面与执行面的哈希必须同锚（同一 BuildSpec + 同一 PolicyHash 判据）：
	// 计划面（planForTool）与执行网关（gateway.Spec）走同一构造入口。
	manager, err := sandbox.NewManager(sandbox.Config{})
	if err != nil {
		t.Fatal(err)
	}
	gateway := NewExecutionGateway(NewSandboxRunnerPort(manager), dto.SandboxCWDGate)
	execution := gateway.Summary(gateway.Spec(ExecutionRequest{
		Tool: "bash", Class: planned.Class,
	}), mustProbeCaps(t, gateway))
	if execution.PolicyHash != planned.Summary.PolicyHash {
		t.Fatalf("计划面与执行面 policy_hash 不同锚：%s vs %s",
			planned.Summary.PolicyHash, execution.PolicyHash)
	}
}

// mustProbeCaps 取一次探测能力（native 恒可用）。
func mustProbeCaps(t *testing.T, gateway *ExecutionGateway) dto.SandboxCapabilities {
	t.Helper()
	caps, err := gateway.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return caps
}

func asCapabilityError(err error, target **dto.CapabilityError) bool {
	for err != nil {
		if capErr, ok := err.(*dto.CapabilityError); ok {
			*target = capErr
			return true
		}
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapper.Unwrap()
	}
	return false
}
