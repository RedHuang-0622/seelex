package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/backend/tool/dotchat"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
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

// stewardSummonUplink 是生产实现：懒拨号 + dot.chat.summon RPC。
type stewardSummonUplink struct {
	dotID     string
	pipePath  string
	stateDir  string
	sessionID string

	mu     sync.Mutex
	client *hubclient.Client
}

// Invoke 经管家上行通道调 dot.chat.summon；回执带 a2a 会话投影。
func (u *stewardSummonUplink) Invoke(ctx context.Context, callerDotID, targetDotID, openingLine string) (string, error) {
	client, err := u.dial()
	if err != nil {
		return "", err
	}
	params, err := json.Marshal(contracthub.DotChatSummonParams{
		CallerDotID: callerDotID, TargetDotID: targetDotID, OpeningLine: openingLine,
	})
	if err != nil {
		return "", err
	}
	reply, err := client.Call(ctx, contracthub.MethodDotChatSummon, params)
	if err != nil {
		u.drop()
		return "", fmt.Errorf("dot_summon: 板子不可达: %w", err)
	}
	if reply.Error != nil {
		return "", fmt.Errorf("dot_summon: %s", reply.Error.Error())
	}
	return string(reply.Result), nil
}

// dial 懒建上行连接（成功后缓存；失败/掉线由 Invoke 触发重拨）。
func (u *stewardSummonUplink) dial() (*hubclient.Client, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.client != nil {
		return u.client, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubwire.Dial(ctx, u.pipePath, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("dot_summon: 连板失败（pipe=%s）: %w", u.pipePath, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubwire.SplitDuplex(conn)
	if splitErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("dot_summon: 拆双工失败: %w", splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: hubwire.InstallID(u.stateDir),
		DriverID:  "dot-steward-" + u.sessionID,
		Kind:      "dot-steward",
		Out:       nil,
	})
	if err != nil {
		return nil, fmt.Errorf("dot_summon: 握手失败: %w", err)
	}
	u.client = client
	return client, nil
}

// drop 掉线后丢弃缓存连接（下次 Invoke 重拨）。
func (u *stewardSummonUplink) drop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.client = nil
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
