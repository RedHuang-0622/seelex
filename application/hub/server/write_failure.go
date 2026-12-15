package server

// write_failure.go —— 板侧「写一帧失败」的**唯一分类点**（W1 C）。
//
// 为什么必须分类：一条连接上有四种互不相同的失败，恢复动作完全不同——
//
//	peer_closed      对端不在了（Win32 ERROR_NO_DATA / 管道被拆）：驱动要重拨；
//	write_timeout    对端还在但不读（5s 写超时）：驱动要从 from_cursor 补；
//	frame_too_large  这一帧自己超过 4MiB：是回执形状/契约问题（设计裁决），
//	                 不是连接坏了——把它记成断开会把"该改契约"拖成"排障"；
//	encode_failed    本进程编不出这一帧（json 失败）：本进程 bug，上报。
//
// 这四类以前混成一句 `write reply <method>: <err>`：没有类别、没有字节数，
// 看到的人无法判断"是不是对端先拆的"。分类只在这里做一份，serveConn 与
// 推送循环都调用它，不许在第二个地方再写一遍 if/else。

import (
	"encoding/json"
	"errors"
	"strconv"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// writeFailureClass 是写失败的现场类别（词表只在本文件维护）。
type writeFailureClass string

const (
	// writeFailurePeerClosed：对端读端已经不在了（不是我们不写）。
	writeFailurePeerClosed writeFailureClass = "peer_closed"
	// writeFailureTimeout：对端还活着但不读，写到上界被内核打断。
	writeFailureTimeout writeFailureClass = "write_timeout"
	// writeFailureFrameTooLarge：这一帧超过 MaxFrameBytes，根本没机会上线。
	writeFailureFrameTooLarge writeFailureClass = "frame_too_large"
	// writeFailureEncode：帧本身编不出来（本进程 bug）。
	writeFailureEncode writeFailureClass = "encode_failed"
)

// writeFailure 是一次写失败的可判定读数。
type writeFailure struct {
	Class writeFailureClass
	// Bytes 是这一帧的**线上字节数**（含换行）；帧超限/编码失败时是
	// 实际算出来的长度（0 = 连长度都算不出来）。
	Bytes int
	// Limit 只在 frame_too_large 时有意义（contract/hub.MaxFrameBytes）。
	Limit int
	// Cause 是原始错误或编码错误，原样保留给日志（不吞细节）。
	Cause error
}

// classifyWriteFailure 回答"这次失败是什么"，只做一次判定。
//
// 判据顺序刻意先编码后写：WriteFrame 先 EncodeFrame 再写。若这一帧根本编不出来
// （超限/JSON 失败），cause 里的连接错误只是"没轮到写"，不是现场事实。
func classifyWriteFailure(frame contracthub.Frame, cause error) writeFailure {
	encoded, encodeErr := contracthub.EncodeFrame(frame)
	if encodeErr != nil {
		if errors.Is(encodeErr, contracthub.ErrFrameTooLarge) {
			return writeFailure{
				Class: writeFailureFrameTooLarge,
				Bytes: rawFrameBytes(frame),
				Limit: contracthub.MaxFrameBytes,
				Cause: encodeErr,
			}
		}
		return writeFailure{Class: writeFailureEncode, Cause: encodeErr}
	}
	failure := writeFailure{Bytes: len(encoded) + 1, Cause: cause}
	if isWriteTimeout(cause) {
		failure.Class = writeFailureTimeout
		return failure
	}
	failure.Class = writeFailurePeerClosed
	return failure
}

// rawFrameBytes 量出"如果不设上限，这一帧会有多少字节"：帧超限时必须能说出
// 实际数字（否则日志只写"超限"等于没说超了多少）。
//
// 与 EncodeFrame 同口径补上缺省版本号，再量 JSON 长度 + 换行。
func rawFrameBytes(frame contracthub.Frame) int {
	if frame.V == 0 {
		frame.V = contracthub.ProtoVersion
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return 0
	}
	return len(raw) + 1
}

// classifyWriteFailureCause 直接从错误判定类别：用于**直接编码写路径**
// （WriteResultFrame 等，失败时没有已构造的 Frame）。字节数由错误携带
// （FrameWireBytes），不把整帧重新编码一遍。
func classifyWriteFailureCause(cause error) writeFailure {
	wireBytes := contracthub.FrameWireBytes(cause)
	if errors.Is(cause, contracthub.ErrFrameTooLarge) {
		return writeFailure{
			Class: writeFailureFrameTooLarge,
			Bytes: wireBytes,
			Limit: contracthub.MaxFrameBytes,
			Cause: cause,
		}
	}
	if contracthub.IsEncodeError(cause) {
		return writeFailure{Class: writeFailureEncode, Bytes: wireBytes, Cause: cause}
	}
	failure := writeFailure{Bytes: wireBytes, Cause: cause}
	if isWriteTimeout(cause) {
		failure.Class = writeFailureTimeout
		return failure
	}
	failure.Class = writeFailurePeerClosed
	return failure
}

// logWriteFailure 落一行可判定的写失败日志（字段固定，便于 grep/巡检）。
//
// where 说明是哪条路径（reply / push），method 是**请求**的方法名（回执帧自身
// 没有 method），bytes 是线上字节数。
func (s *Server) logWriteFailure(where, method string, frame contracthub.Frame, cause error) writeFailure {
	return s.logWriteFailureFields(where, method, classifyWriteFailure(frame, cause))
}

// logWriteFailureCause 是直接编码写路径的日志入口（分类见 classifyWriteFailureCause）。
func (s *Server) logWriteFailureCause(where, method string, cause error) writeFailure {
	return s.logWriteFailureFields(where, method, classifyWriteFailureCause(cause))
}

func (s *Server) logWriteFailureFields(where, method string, failure writeFailure) writeFailure {
	if s == nil {
		return failure
	}
	limit := ""
	if failure.Limit > 0 {
		limit = " limit=" + strconv.Itoa(failure.Limit)
	}
	if method == "" {
		method = "-"
	}
	s.logf("write %s failed: class=%s method=%s bytes=%d%s cause=%v",
		where, failure.Class, method, failure.Bytes, limit, failure.Cause)
	return failure
}
