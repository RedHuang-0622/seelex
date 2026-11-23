package registry

// receipt.go —— 工具回执的 JSON 渲染（唯一一处）。
//
// 本地工具回执是既有契约（会话历史、GUI 渲染、用例都依赖它的键）；这里只负责把
// map 渲染成字符串，不增删键。

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// receiptJSON 把回执渲染成字符串。
func receiptJSON(tool string, fields map[string]any) (string, error) {
	encoded, err := json.Marshal(fields)
	if err != nil {
		return "", fmt.Errorf("%s: 渲染回执失败: %w", tool, err)
	}
	return string(encoded), nil
}

// bashLocalReceipt 是 bash 的**本地**回执：历史三键（stdout / stderr / exit_code）
// 不动，补上**实际沙箱能力**一格（execution）。
//
// execution（2026-11-20 沙箱改造 M4）：provider/isolation/network_policy/env_scrubbed/
// degraded/policy_hash——"UI 说已隔离"与"执行层真隔离"从此是同一份读数（plan.md
// 诚实迁移）。cwd_gate 档它会如实标 degraded + 原因，不再把"cwd 对了"说成"隔离了"。
func bashLocalReceipt(_ context.Context, result scopedBashResult, execution dto.ExecutionSummary) (string, error) {
	return receiptJSON("bash", map[string]any{
		"stdout": result.Stdout, "stderr": result.Stderr, "exit_code": result.ExitCode,
		"execution": execution,
	})
}
