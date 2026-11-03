package hubclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是**调试/运维面**的通用命令口（P6 的 wi-p6-headless）：
// `seelex-hub debug rpc --method <name>` 要能对板子发**任意一条契约方法**并把
// 原始回执交出去。
//
// 为什么它属于驱动而不是运维脚本自己写一段拨号：
//   - 拨号、hello 握手、帧约定已经在这里（`Dial`），再写一份就是第二套协议；
//   - 方法名的合法性由 `contract/hub`（NewRequestFrame）判，不在这里再抄一张表。
//
// 边界：它只发一帧、只收一帧，不注册观察者、不做去重——它是"现场验一次线协议"
// 的手电筒，不是长连接的替代品。

// Reply 是一条原始回执。
//
// Result 与 Error 互斥：Error 非空表示板子**明确拒绝**了这条命令（这是协议层面的
// 正常结果，不是传输故障，所以 err 为 nil）；两者都空表示板子回了空回执。
type Reply struct {
	// Method 是这条回执对应的方法名（回执帧里没有 method 字段，靠调用方记得）。
	Method string
	// Result 是回执原文（未解析的 JSON）。
	Result json.RawMessage
	// Error 是板子的协议错误（code / message / remedy）。
	Error *contracthub.ProtocolError
	// Hub 是握手时板子自报的身份，便于把"这份回执是哪块板子给的"写进证据。
	Hub contracthub.HubUPID
}

// Failed 判断这条命令是否被板子拒绝。
func (r Reply) Failed() bool { return r.Error != nil }

// Call 发一条命令并交回原始回执。
//
// 三种出口必须分得开（运维要能据此给退出码）：
//  1. 回执成功 → (Reply{Result}, nil)；
//  2. 板子拒绝（错误帧）→ (Reply{Error}, nil)；
//  3. 传输出错（写不进、等回执超时、连接断了）→ (Reply{}, err)；
//  4. 方法名不在契约方法表内 → `*contracthub.UnknownMethodError`（不拨号也能判）。
func (c *Client) Call(ctx context.Context, method string, params json.RawMessage) (Reply, error) {
	payload := params
	if len(bytes.TrimSpace(payload)) == 0 {
		// 不缺省成 nil：多数方法要求 params 是个对象（`{}`），
		// 而 nil 会让帧里没有 params 字段，被板子判成坏帧。
		payload = json.RawMessage("{}")
	}
	frame, err := c.call(ctx, method, payload)
	if err != nil {
		var protocol *contracthub.ProtocolError
		if errors.As(err, &protocol) {
			return Reply{Method: method, Error: protocol, Hub: c.hub}, nil
		}
		return Reply{Method: method, Hub: c.hub}, err
	}
	return Reply{Method: method, Result: frame.Result, Hub: c.hub}, nil
}

// Describe 把一条被拒的回执折成一行（给 stderr 用）：code + message 都要在，
// remedy 有就带上——运维看到 CODE 之后下一步就是找 remedy。
func (r Reply) Describe() string {
	if r.Error == nil {
		return ""
	}
	line := fmt.Sprintf("%s: %s", r.Error.Code, r.Error.Message)
	if r.Error.Remedy != "" {
		line += "（" + r.Error.Remedy + "）"
	}
	return line
}
