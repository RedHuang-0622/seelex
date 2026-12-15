package errorpresentation

import (
	"context"
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract"
)

// Presented is the stable, user-facing form of a tool failure. It
// intentionally omits provider status codes, request IDs, and raw transport
// payloads. The original error is retained by the caller for recovery and
// diagnostics.
//
// 适用范围：只有工具错误出口（PresentToolError → ToolCall.Error 呈现文本、
// wire 上的 {"error": ...} 合成）走这套改写；runChat 的 chat 报错不再经过
// 本层——chat.Error / 会话 error 行 / EventError 直接是原始 err 正文，便于
// 现场诊断（原始错误只落在视图/事件侧，不会进 provider 上下文：
// task 域 transcriptProtocolUnits 只收 user/assistant/tool）。
type Presented struct {
	module       string
	method       string
	summary      string
	next         string
	unclassified bool
}

func (presentation Presented) String() string {
	return "【模块：" + presentation.module + "｜方法：" + presentation.method + "】\n" +
		presentation.summary + "\n" + presentation.next
}

// IsUnclassified 判定错误是否落到兜底分类（调用方据此决定是否用原始正文）。
func IsUnclassified(err error) bool {
	return Classify(err).unclassified
}

// Classify 把错误分类成用户可见的呈现文本。判据顺序即优先级：
// 结构化 code 优先、字符串匹配回退（与迁移前逐条一致）。
func Classify(err error) Presented {
	message := ""
	if err != nil {
		message = strings.ToLower(err.Error())
	}
	// 会话持久化（slice 8：结构化 code 优先，字符串匹配回退；优先级与旧一致）
	if StructuredCode(err) == contract.ErrorCodePersistenceFailed {
		return persistenceFailurePresentation()
	}
	if strings.Contains(message, "persistence failed and recovery is not guaranteed") || strings.Contains(message, "save atomic session snapshot") {
		return persistenceFailurePresentation()
	}
	if errors.Is(err, context.Canceled) {
		return Presented{
			module: "任务执行", method: "runChat",
			summary: "任务已停止，尚未形成可交付的最终结果。",
			next:    "已保留当前可恢复的进度；如需继续，请重新发送“继续”。",
		}
	}

	switch {
	case contract.IsProviderContextExhaustion(err) || StructuredCode(err) == contract.ErrorCodeContextExceeded:
		return contextExhaustedPresentation()
	case strings.Contains(message, "chat content is empty"):
		return Presented{
			module: "会话安全", method: "prepareProviderHistory",
			summary: "会话记录中存在缺少可发送文本的条目，本次请求未能安全提交。",
			next:    "当前进度已保存；请发送“继续”重试。",
		}
	case errors.Is(err, contract.ErrReActBudgetExceeded) || StructuredCode(err) == contract.ErrorCodeReActBudget ||
		strings.Contains(message, "react execution budget"):
		return reactBudgetPresentation()
	case strings.Contains(message, "result_ref is not available") ||
		strings.Contains(message, "result_ref is required"):
		// read_tool_result 引用问题：不落 unclassified 兜底，给模型/用户
		// 可行动的指引（省略占位中的 result_ref 原样使用）。
		return resultRefUnavailablePresentation()
	case contract.ClassifyProviderFailure(err) == contract.ProviderFailureTimeout:
		return Presented{
			module: "模型传输", method: "ChatStream",
			summary: "模型服务响应超时，本次工具操作的最终状态可能尚未确定。",
			next:    "当前进度已保存；请确认外部副作用后发送“继续”，系统不会自动重放操作。",
		}
	case contract.ClassifyProviderFailure(err) == contract.ProviderFailureServer:
		return Presented{
			module: "模型传输", method: "ChatStream",
			summary: "模型服务暂时不可用，未能完成本次请求。",
			next:    "当前进度已保存；请稍后发送“继续”恢复任务。",
		}
	default:
		// 无字符串匹配时按结构化定位字段（Struct/Function/Step/Path）回退推断。
		if presentation, ok := ClassifyStructured(err); ok {
			return presentation
		}
		return unclassifiedPresentation()
	}
}

// PresentToolError 把工具错误呈现为 provider 可见文本（工具错误唯一出口）。
func PresentToolError(toolName string, err error) string {
	presentation := Classify(err)
	if presentation.module != "代理运行时" {
		return presentation.String()
	}
	if detailed, ok := classifyToolFailure(toolName, err); ok {
		return detailed.String()
	}
	return (Presented{
		module:  "工具执行",
		method:  "handleToolComplete(" + safeToolName(toolName) + ")",
		summary: "该工具未能完成本次操作。",
		next:    "当前进度已保留；请检查任务条件后重试或调整下一步。",
	}).String()
}

// classifyToolFailure 在保持安全脱敏边界的前提下，把常见本地工具失败分类为
// 可行动的原因码与修复建议，避免模型只看到笼统的“未能完成本次操作”。
func classifyToolFailure(toolName string, err error) (Presented, bool) {
	if err == nil {
		return Presented{}, false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	method := "handleToolComplete(" + safeToolName(toolName) + ")"
	switch {
	case strings.Contains(msg, "不是后台作业面的句柄") ||
		strings.Contains(msg, "does not belong to subagent table") ||
		strings.Contains(msg, "not a background job handle") ||
		strings.Contains(msg, "not a subagent job handle") ||
		strings.Contains(msg, "unknown handle") && isJobManagementTool(safeToolName(toolName)):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 [wrong_job_table]：句柄所属作业表与当前管理工具不匹配。",
			next:    "请确认句柄属于当前作业表：bt-*（bash_bg / read_batch 的后台工具作业）请使用 job_list / job_output / job_kill / job_close。",
		}, true
	case strings.Contains(msg, "old_string not found"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 [anchor_not_found]：目标文件中未找到与 old_string 匹配的文本锚点。",
			next:    "请先用 read_file 按 start_line/end_line 核对目标行上下文与空白字符，再重新调用 edit_file。",
		}, true
	case strings.Contains(msg, "exceeds configured limit") || strings.Contains(msg, "read_file_max_bytes"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 [file_size_limit]：目标文件体积超过 read_file_max_bytes 配置上限。",
			next:    "请使用 read_tool_result 读取已归档的大结果，或先用 grep_search 定位小范围目标文件。",
		}, true
	case strings.Contains(msg, "invalid args") || strings.Contains(msg, "is required") ||
		strings.Contains(msg, "exceeds file length") || strings.Contains(msg, "must be"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 [invalid_arguments]：工具入参校验未通过或行号超出文件范围。",
			next:    "请检查必填字段与行号边界后重新调用该工具。",
		}, true
	case strings.Contains(msg, "超过串行预算") || strings.Contains(msg, "serial budget"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 [serial_budget_rejected]：声明的 timeout 超过串行命令预算，命令未执行。",
			next:    "预期超过 2 分钟的命令改用 bash_bg 派发；先用更窄包/定向测试缩小串行命令耗时。",
		}, true
	case strings.Contains(msg, "sandbox_escape"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 permission_denied[sandbox_escape]：内联解释器或逃逸构造被权限策略禁止。",
			next:    "perl -e/-pi 等内联解释器被策略禁止，优先使用 edit_file/write_file 精确修改；确需脚本时先把脚本写入项目文件后执行并清理。",
		}, true
	case strings.Contains(msg, "outside_roots"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 permission_denied[outside_roots]：目标路径越界，不在绑定项目的可写根内。",
			next:    "请确认目标路径位于绑定项目根目录内；不要读写绑定项目之外的路径。",
		}, true
	case strings.Contains(msg, "always_ask"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 permission_denied[always_ask]：该操作需人工确认，当前拒绝执行。",
			next:    "请先向用户说明操作目的与影响并请求确认；获批后再重试，不要绕过权限门控。",
		}, true
	case strings.Contains(msg, "timeout after") || strings.Contains(msg, "timed out") ||
		strings.Contains(msg, "deadline exceeded"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 [command_timeout]：命令执行超时。",
			next:    "请缩小测试/命令范围，或改用 bash_bg 派发后在后台等待并读取输出。",
		}, true
	case strings.Contains(msg, "exit status") || strings.Contains(msg, "exited with") ||
		strings.Contains(msg, "command failed"):
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: "失败原因 [command_failed]：命令执行非零退出。",
			next:    "请根据输出缩小测试/命令范围，或排查编译与断言错误后重试。",
		}, true
	case strings.Contains(msg, "escapes") || strings.Contains(msg, "outside") ||
		strings.Contains(msg, "permission") || strings.Contains(msg, "denied") ||
		strings.Contains(msg, "not allowed"):
		summary := "失败原因 [access_denied]：路径越界或权限门控拒绝了本次操作。"
		if reason := permissionReasonFromMessage(msg); reason != "" {
			summary = "失败原因 [access_denied:" + reason + "]：权限门控拒绝了本次操作。"
		}
		return Presented{
			module:  "工具执行",
			method:  method,
			summary: summary,
			next:    "请确认目标路径位于绑定项目根目录内且符合当前权限模式。",
		}, true
	default:
		return Presented{}, false
	}
}

// permissionReasonFromMessage 从权限拒绝文案末尾提取稳定原因码（形如
// `... invocation of tool "bash": sandbox_escape`）。只接受小写标识符，避免把
// 自由文本误当原因码；没有可识别原因码时返回空串。
func permissionReasonFromMessage(msg string) string {
	const marker = `": `
	idx := strings.LastIndex(msg, marker)
	if idx < 0 {
		return ""
	}
	candidate := strings.TrimSpace(msg[idx+len(marker):])
	if candidate == "" || len(candidate) > 64 {
		return ""
	}
	for i, r := range candidate {
		switch {
		case r >= 'a' && r <= 'z', r == '_':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return ""
		}
	}
	return candidate
}

func safeToolName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "unknown"
	}
	return name
}

// isJobManagementTool 判定"这个工具是不是作业管理面"。
//
// 为什么用清单而不是前缀匹配：`job_*` 是唯一规范面，清单把能接住
// "拿错表的句柄"错误的动词列全，其它工具失败应落到各自的分类里。
func isJobManagementTool(name string) bool {
	switch name {
	case "job_list", "job_output", "job_kill", "job_close":
		return true
	}
	return false
}
