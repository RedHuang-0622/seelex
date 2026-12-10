package dotsessiondapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/backend/tool/dotchat"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// sessiond_dot_summon.go —— dot_summon 工具的**管家上行通道**（v30 D4/S08）：
// Dot 管家跨会话操作（传唤其它 Dot）经 tool calling → 独立 hubclient 连接
//（Kind=dot-steward，§0.9 裁决）→ 板 dot.chat.summon → 板按 turn.on 链把开场白
// 投进 a2a 会话唤醒目标 Dot。不直接跨进程写其它会话磁盘。
//
// 上行连接懒建（首次调用才拨号；失败下次调用重试）：会话宿主在 register 前
// 没有板子可连，工具注册在装配期——延迟到首次使用与宿主生命周期自然对齐。

// dotSummonInvoker 是 dot_summon 工具的调用面（可测桩 + 生产上行通道双实现）。
type dotSummonInvoker interface {
	Invoke(ctx context.Context, callerDotID, targetDotID, openingLine string) (string, error)
}

// summonParams 是 dot_summon 的入参。
type summonParams struct {
	TargetDotID string `json:"target_dot_id"`
	OpeningLine string `json:"opening_line"`
}

// stewardBoardLink 是管家 → 板的**懒拨号上行链**（v30 M3 起 dot_summon 与
// dot_task_board / dot_dispatch_workers / dot_cancel_dispatch / dot_resume_worker
// 共用同一条连接：一个管家进程一条上行，失败重拨）。
type stewardBoardLink struct {
	dotID     string
	pipePath  string
	stateDir  string
	sessionID string

	mu     sync.Mutex
	conn   io.Closer
	extra  io.Closer
	writer *contracthub.FrameWriter
	reader *contracthub.FrameReader
	seq    int64
	// callOverride 是包内测试缝（生产恒 nil）：注入后 call 走它，不上真链——
	// 工具层测试据此断言"发了什么 RPC"而不必起一块板子。
	callOverride func(method string, params any) (string, error)
}

// stewardSummonUplink 是 dot_summon 的生产实现（共享上行链 + dot.chat.summon RPC）。
type stewardSummonUplink struct {
	link *stewardBoardLink
}

// Invoke 经管家上行通道调 dot.chat.summon；回执带 a2a 会话投影。
func (u *stewardSummonUplink) Invoke(ctx context.Context, callerDotID, targetDotID, openingLine string) (string, error) {
	params := contracthub.DotChatSummonParams{
		CallerDotID: callerDotID, TargetDotID: targetDotID, OpeningLine: openingLine,
	}
	result, err := u.link.call(ctx, contracthub.MethodDotChatSummon, params)
	if err != nil {
		return "", fmt.Errorf("dot_summon: %w", err)
	}
	return result, nil
}

// call 经上行链调一个板方法（直接走 hubwire + contract/hub 帧协议，不依赖 driver/hubclient；
// 失败掉线即丢缓存连接，下次重拨）。
func (l *stewardBoardLink) call(ctx context.Context, method string, params any) (string, error) {
	if l.callOverride != nil {
		return l.callOverride(method, params)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.dialLocked(ctx); err != nil {
		return "", err
	}
	l.seq++
	reqID := fmt.Sprintf("steward-%d", l.seq)
	frame, err := contracthub.NewRequestFrame(reqID, method, params)
	if err != nil {
		return "", err
	}
	if err := l.writer.WriteFrame(frame); err != nil {
		l.dropLocked()
		return "", fmt.Errorf("板子不可达: %w", err)
	}
	for {
		reply, readErr := l.reader.ReadFrame()
		if readErr != nil {
			l.dropLocked()
			return "", fmt.Errorf("板子不可达: %w", readErr)
		}
		// 跳过推送通知帧，只消费与 reqID 匹配的回执帧。
		if reply.ID != reqID {
			continue
		}
		if reply.Error != nil {
			return "", fmt.Errorf("%s", reply.Error.Error())
		}
		return string(reply.Result), nil
	}
}

// dialLocked 懒建上行连接并完成 hello 握手（调用方持 l.mu）。
func (l *stewardBoardLink) dialLocked(ctx context.Context) error {
	if l.writer != nil && l.reader != nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := hubwire.Dial(dialCtx, l.pipePath, 10*time.Second)
	if err != nil {
		return fmt.Errorf("连板失败（pipe=%s）: %w", l.pipePath, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubwire.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		return fmt.Errorf("拆双工失败: %w", splitErr)
	}
	writer := contracthub.NewFrameWriter(writeSide)
	reader := contracthub.NewFrameReader(readSide)
	helloFrame, err := contracthub.NewRequestFrame("steward-hello", contracthub.MethodHello, map[string]any{
		"install_id": hubwire.InstallID(l.stateDir),
		"driver_id":  "dot-steward-" + l.sessionID,
		"kind":       "dot-steward",
	})
	if err != nil {
		if writeExtra != nil {
			_ = writeExtra.Close()
		}
		_ = conn.Close()
		return fmt.Errorf("握手帧构造失败: %w", err)
	}
	if err := writer.WriteFrame(helloFrame); err != nil {
		if writeExtra != nil {
			_ = writeExtra.Close()
		}
		_ = conn.Close()
		return fmt.Errorf("握手发送失败: %w", err)
	}
	helloReply, err := reader.ReadFrame()
	if err != nil {
		if writeExtra != nil {
			_ = writeExtra.Close()
		}
		_ = conn.Close()
		return fmt.Errorf("握手读取失败: %w", err)
	}
	if helloReply.Error != nil {
		if writeExtra != nil {
			_ = writeExtra.Close()
		}
		_ = conn.Close()
		return fmt.Errorf("握手失败: %s", helloReply.Error.Error())
	}
	l.conn = conn
	l.extra = writeExtra
	l.writer = writer
	l.reader = reader
	return nil
}

// dropLocked 掉线后关闭并丢弃缓存连接（调用方持 l.mu）。
func (l *stewardBoardLink) dropLocked() {
	if l.extra != nil {
		_ = l.extra.Close()
		l.extra = nil
	}
	if l.conn != nil {
		_ = l.conn.Close()
		l.conn = nil
	}
	l.writer = nil
	l.reader = nil
}

// registerDotSummonTool 注册 dot_summon（Dot 传唤；S08）。
// invoker 为 nil（上行通道不可用）时工具仍注册但显式失败——诚实报错优于缺工具。
func registerDotSummonTool(runtime dotToolRegister, invoker dotSummonInvoker) {
	runtime.RegisterTool(
		"dot_summon",
		"传唤另一个 Dot 发起跨 Dot 协作会话（dot_a2a）：经板子建档（同对 Dot 确定性复用"+
			"同一条会话）并把你的开场白作为对方的第一回合投递。对方的应答留在该会话里，"+
			"用 dot_chat_grep / dot_chat_inspect 读回。跨会话协作一律经板子路由，不直接写对方会话。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"target_dot_id": map[string]interface{}{"type": "string", "description": "要传唤的 Dot（公共职责名录 DotRoster 里点名的对象）"},
				"opening_line":  map[string]interface{}{"type": "string", "description": "开场白（对方收到的第一条消息；把要咨询的问题说清楚）"},
			},
			"required": []string{"target_dot_id", "opening_line"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotchat.DotIDFromCtxForTools(ctx)
			if err != nil {
				return "", err
			}
			var input summonParams
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_summon 参数解析失败: %w", err)
			}
			target := strings.TrimSpace(input.TargetDotID)
			opening := strings.TrimSpace(input.OpeningLine)
			if target == "" || opening == "" {
				return "", fmt.Errorf("dot_summon 需要 target_dot_id 与 opening_line")
			}
			if target == dotID {
				return "", fmt.Errorf("dot_summon 不能传唤自己")
			}
			if invoker == nil {
				return "", fmt.Errorf("dot_summon: 上行通道未装配（本进程无板子可连）")
			}
			return invoker.Invoke(ctx, dotID, target, opening)
		})
}
