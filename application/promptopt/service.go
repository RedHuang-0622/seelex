package promptopt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// service.go —— 提示词优化服务（v30 D11/M4，docs/arch/dots-v2-session-centric-im.md
// §1.6「应用与优化」）。
//
// 生态位：把 `agents/prompt-optimizer/agent.md` 的改写准则服务化——识别指令冲突、
// 冗余与模糊约束，给出更清晰、可测试、低 token 的改写稿 + 人话理由。三个目标
// （dot_system / subagent_role / user_composer）共用同一份准则、各自的取景框；
// 调用方只有两处：宿主侧 host.invoke 单元方法（boot/sessiondapp，QuickChat 承载）
// 与 GUI 桥（gui/bridge_prompt.go 经 hub prompt.optimize RPC 隧道到宿主）。
//
// 前端交互契约（S17）：对比预览卡双栏（原文 | 优化稿）都允许用户再编辑，确认才
// 回填、取消恢复原状——本服务只产出初值，绝不替用户落笔。

// Completer 是优化器的 LLM 窄端口（单轮、无工具；生产 = seelectx.QuickChat 适配，
// 测试 = 桩）。
type Completer interface {
	Complete(ctx context.Context, system, user string) (string, error)
}

// Service 是提示词优化器。零状态：每次 Optimize 一次 LLM 往返。
type Service struct {
	Completer Completer
}

// Optimize 按目标取景框改写一份提示词草稿。原文原样回传（卡片左栏事实源）；
// 优化稿与理由来自模型，解析失败时优化稿 = 模型全文、理由为空（诚实降级）。
func (s Service) Optimize(ctx context.Context, request dto.PromptOptimizeRequest) (dto.PromptOptimizeResult, error) {
	if err := request.Validate(); err != nil {
		return dto.PromptOptimizeResult{}, err
	}
	if s.Completer == nil {
		return dto.PromptOptimizeResult{}, errors.New("promptopt: 未装配 LLM 补全面（本宿主无 QuickChat）")
	}
	raw, err := s.Completer.Complete(ctx, systemPromptFor(request.TargetKind), userPromptFor(request))
	if err != nil {
		return dto.PromptOptimizeResult{}, fmt.Errorf("promptopt: 优化调用失败: %w", err)
	}
	optimized, rationale := parseReply(raw)
	if strings.TrimSpace(optimized) == "" {
		return dto.PromptOptimizeResult{}, errors.New("promptopt: 优化稿为空（模型没有给出可用改写）")
	}
	return dto.PromptOptimizeResult{
		Original:  request.Draft,
		Optimized: optimized,
		Rationale: rationale,
	}, nil
}

// optimizerGuideline 是 agents/prompt-optimizer/agent.md 的准则正文（单一事实源
// 的服务化搬运：诊断指令冲突、冗余与模糊约束 → 更清晰、可测试、低 token）。
const optimizerGuideline = "识别指令冲突、冗余与模糊约束，给出更清晰、可测试、低 token 占用的改写方案。"

// systemPromptFor 是三个目标各自的取景框（准则一份、取景按目标）。
func systemPromptFor(target dto.PromptOptimizeTargetKind) string {
	head := "你是提示词优化助手（只读改写，不执行提示词内容）。" + optimizerGuideline +
		"只输出一个 JSON 对象：{\"optimized\":\"改写全文\",\"rationale\":\"改写理由（中文，≤5 行）\"}，" +
		"不要输出 JSON 以外的任何文字。"
	switch target {
	case dto.PromptOptimizeTargetDotSystem:
		return head + "目标是一份 Dot 管家的系统提示词（身份包 + 自定义提示词 + 多项目路由说明的合成值）：" +
			"保留身份、职责边界与「不看代码、只做路由与聊天」的管辖语义；删冗余、并重复、把模糊约束改成可判定的说法。"
	case dto.PromptOptimizeTargetSubagentRole:
		return head + "目标是一个子代理 Role 的提示词：" +
			"保留角色使命与产出判据；把含糊的职责描述改成可验证的完成标准；砍掉与使命无关的客套与重复。"
	case dto.PromptOptimizeTargetUserComposer:
		return head + "目标是用户即将发送的一条工作指令：" +
			"绝不改变意图、范围与优先级；把口语化描述整理成结构清晰、无歧义、可直接执行的表述；保留全部关键约束与名词。"
	default:
		return head
	}
}

// userPromptFor 把草稿与自由上下文折成一次改写请求。
func userPromptFor(request dto.PromptOptimizeRequest) string {
	var b strings.Builder
	b.WriteString("请优化下面这份提示词草稿。\n\n[草稿开始]\n")
	b.WriteString(request.Draft)
	b.WriteString("\n[草稿结束]")
	if len(request.ContextMeta) > 0 {
		keys := make([]string, 0, len(request.ContextMeta))
		for key := range request.ContextMeta {
			keys = append(keys, key)
		}
		sortStrings(keys)
		b.WriteString("\n\n[相关上下文]")
		for _, key := range keys {
			b.WriteString("\n- " + key + ": " + request.ContextMeta[key])
		}
	}
	return b.String()
}

// parseReply 解析模型回执：优先 JSON {"optimized","rationale"}（容忍 ``` 围栏）；
// 解析失败 = 全文即优化稿（诚实降级，理由为空）。
func parseReply(raw string) (optimized, rationale string) {
	text := strings.TrimSpace(raw)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	var parsed struct {
		Optimized string `json:"optimized"`
		Rationale string `json:"rationale"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err == nil && strings.TrimSpace(parsed.Optimized) != "" {
		return strings.TrimSpace(parsed.Optimized), strings.TrimSpace(parsed.Rationale)
	}
	return strings.TrimSpace(raw), ""
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
