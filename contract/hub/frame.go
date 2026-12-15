package hub

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// MaxFrameBytes 是一帧（一行 JSON）的上限。64KB 的真实字段（diff、长输出）
// 留了 60 倍余量；超限显式报错，绝不静默截断（截断的 JSON 比没有更坏）。
const MaxFrameBytes = 4 << 20

// 帧编解码的失败判据。
var (
	ErrEmptyFrame      = errors.New("hub: empty frame")
	ErrFrameTooLarge   = errors.New("hub: frame exceeds MaxFrameBytes")
	ErrVersionMismatch = errors.New("hub: frame proto_version mismatch")
	ErrUnknownMethod   = errors.New("hub: unknown method")
	ErrMissingMethod   = errors.New("hub: frame has neither method nor result/error")
	ErrNilParams       = errors.New("hub: params is nil")
)

// Frame 是线协议的一行（实施规格 §3「帧」）：
//
//	{"v":2,"id":"c7","method":"turn.on","params":{...}}
//	{"v":2,"id":"c7","result":{...}}
//	{"v":2,"id":"c7","error":{"code":"LEASE_HELD","message":"...","remedy":"..."}}
//
// 约束：一行一条 JSON；未知字段**忽略**（向前兼容）；未知方法**显式拒绝**。
type Frame struct {
	V      int             `json:"v"`
	ID     string          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *ProtocolError  `json:"error,omitempty"`
}

// IsRequest 判断这是否是一条命令/通知（有 method）。
func (f Frame) IsRequest() bool { return f.Method != "" }

// IsResponse 判断这是否是一条回执（有 error 或 result，且无 method）。
func (f Frame) IsResponse() bool { return f.Method == "" && (f.Error != nil || len(f.Result) > 0) }

// Failed 判断回执是否携带错误。
func (f Frame) Failed() bool { return f.Error != nil }

// DecodeParams 把 params 解到目标结构（同样忽略未知字段）。
func (f Frame) DecodeParams(target any) error {
	if len(bytes.TrimSpace(f.Params)) == 0 {
		return ErrNilParams
	}
	if err := json.Unmarshal(f.Params, target); err != nil {
		return fmt.Errorf("hub: decode params of %q: %w", f.Method, err)
	}
	return nil
}

// DecodeResult 把 result 解到目标结构。
func (f Frame) DecodeResult(target any) error {
	if len(bytes.TrimSpace(f.Result)) == 0 {
		return ErrNilParams
	}
	if err := json.Unmarshal(f.Result, target); err != nil {
		return fmt.Errorf("hub: decode result of %q: %w", f.ID, err)
	}
	return nil
}

// UnknownMethodError 表示收到契约方法表以外的方法名。
//
// 它同时是 Go 侧判据（errors.Is(err, ErrUnknownMethod)）与线上拒绝
// （ProtocolError() 给出的 code = LocalCodeUnknownMethod）。
type UnknownMethodError struct {
	Method string
}

// Error 实现 error。
func (e *UnknownMethodError) Error() string {
	return "hub: unknown method " + e.Method
}

// Unwrap 让 errors.Is(err, ErrUnknownMethod) 成立。
func (e *UnknownMethodError) Unwrap() error { return ErrUnknownMethod }

// ProtocolError 把未知方法转成可回给对端的 error 对象。
func (e *UnknownMethodError) ProtocolError() *ProtocolError {
	return NewUnknownMethodError(e.Method)
}

// IsUnknownMethod 判断错误链上是否是"未知方法"。
func IsUnknownMethod(err error) bool { return errors.Is(err, ErrUnknownMethod) }

func validateFrameForEncode(frame *Frame) error {
	if frame.V == 0 {
		frame.V = ProtoVersion
	}
	if frame.V != ProtoVersion {
		return fmt.Errorf("hub: encode: frame v=%d: %w", frame.V, ErrVersionMismatch)
	}
	if frame.Method == "" && frame.Error == nil && len(frame.Result) == 0 {
		return ErrMissingMethod
	}
	if frame.Method != "" && !IsKnownMethod(frame.Method) {
		return &UnknownMethodError{Method: frame.Method}
	}
	return nil
}

// EncodeFrame 把一帧编成一行 JSON（**不带**换行；换行由 FrameWriter 补）。
func EncodeFrame(frame Frame) ([]byte, error) {
	if err := validateFrameForEncode(&frame); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(frame)
	if err != nil {
		return nil, fmt.Errorf("hub: encode frame: %w", err)
	}
	if len(encoded) > MaxFrameBytes {
		return nil, fmt.Errorf("hub: encode: %d bytes: %w", len(encoded), ErrFrameTooLarge)
	}
	return encoded, nil
}

// DecodeFrame 解析一行 JSON。
//
// 三件事必须同时成立，否则显式报错：
//   - v 必须等于 ProtoVersion（版本不匹配 → ErrVersionMismatch / VERSION_UNSUPPORTED）；
//   - 未知 JSON 字段被忽略（json.Unmarshal 默认行为，向前兼容靠它）；
//   - 有 method 时必须是契约方法表内的名字（否则 UnknownMethodError）。
func DecodeFrame(line []byte) (Frame, error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return Frame{}, ErrEmptyFrame
	}
	if len(trimmed) > MaxFrameBytes {
		return Frame{}, fmt.Errorf("hub: decode: %d bytes: %w", len(trimmed), ErrFrameTooLarge)
	}
	var frame Frame
	if err := json.Unmarshal(trimmed, &frame); err != nil {
		return Frame{}, fmt.Errorf("hub: decode frame: %w", err)
	}
	if frame.V != ProtoVersion {
		return Frame{}, fmt.Errorf("hub: decode: frame v=%d want %d: %w (code %s)",
			frame.V, ProtoVersion, ErrVersionMismatch, ErrCodeVersionUnsupported)
	}
	if frame.Method != "" && !IsKnownMethod(frame.Method) {
		return Frame{}, &UnknownMethodError{Method: frame.Method}
	}
	return frame, nil
}

// NewRequestFrame 构造一条命令帧（params 为 nil 时不写 params 字段）。
func NewRequestFrame(id, method string, params any) (Frame, error) {
	if !IsKnownMethod(method) {
		return Frame{}, &UnknownMethodError{Method: method}
	}
	frame := Frame{V: ProtoVersion, ID: id, Method: method}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return Frame{}, fmt.Errorf("hub: encode params of %q: %w", method, err)
		}
		frame.Params = raw
	}
	return frame, nil
}

// NewResultFrame 构造一条成功回执。
func NewResultFrame(id string, result any) (Frame, error) {
	frame := Frame{V: ProtoVersion, ID: id}
	if result != nil {
		raw, err := json.Marshal(result)
		if err != nil {
			return Frame{}, fmt.Errorf("hub: encode result of %q: %w", id, err)
		}
		frame.Result = raw
	}
	if len(frame.Result) == 0 {
		frame.Result = json.RawMessage("null")
	}
	return frame, nil
}

// NewErrorFrame 构造一条失败回执。
func NewErrorFrame(id string, protocol *ProtocolError) Frame {
	return Frame{V: ProtoVersion, ID: id, Error: protocol}
}

const maxRetainedFrameWriterBufCap = 256 * 1024

// FrameWriter 是 JSONL 写出端：一次一帧、每帧一行、并发安全。
type FrameWriter struct {
	mu     sync.Mutex
	writer *bufio.Writer
	buf    bytes.Buffer
	enc    *json.Encoder
}

// NewFrameWriter 包一层缓冲写（关闭/结束时必须 Flush）。
func NewFrameWriter(w io.Writer) *FrameWriter {
	fw := &FrameWriter{writer: bufio.NewWriter(w)}
	fw.enc = json.NewEncoder(&fw.buf)
	return fw
}

// WriteFrame 编码并写出一帧（含换行），随后立即 Flush——
// 半行留在缓冲区里等于对端永远收不到。
func (w *FrameWriter) WriteFrame(frame Frame) error {
	if err := validateFrameForEncode(&frame); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.enc == nil {
		w.enc = json.NewEncoder(&w.buf)
	}
	w.buf.Reset()
	if err := w.enc.Encode(frame); err != nil {
		return fmt.Errorf("hub: encode frame: %w", err)
	}
	// json.Encoder.Encode appends '\n'; check payload size excluding trailing newline
	// so the limit matches EncodeFrame exactly.
	if jsonLen := w.buf.Len() - 1; jsonLen > MaxFrameBytes {
		if w.buf.Cap() > maxRetainedFrameWriterBufCap {
			w.buf = bytes.Buffer{}
		}
		return fmt.Errorf("hub: encode: %d bytes: %w", jsonLen, ErrFrameTooLarge)
	}
	_, writeErr := w.writer.Write(w.buf.Bytes())
	if w.buf.Cap() > maxRetainedFrameWriterBufCap {
		w.buf = bytes.Buffer{}
	}
	if writeErr != nil {
		return fmt.Errorf("hub: write frame: %w", writeErr)
	}
	if err := w.writer.Flush(); err != nil {
		return fmt.Errorf("hub: flush frame: %w", err)
	}
	return nil
}

// Flush 把缓冲刷到底层写。
func (w *FrameWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writer.Flush()
}

// FrameReader 是 JSONL 读入端：一行一帧，按 MaxFrameBytes 有界。
//
// 不用 bufio.Scanner：它的默认单行上限是 64KB，正好会被"64KB 长字段"顶爆。
type FrameReader struct {
	reader *bufio.Reader
	buffer []byte
}

// NewFrameReader 包一层缓冲读。
func NewFrameReader(r io.Reader) *FrameReader {
	return &FrameReader{reader: bufio.NewReaderSize(r, 64*1024)}
}

// ReadFrame 读下一帧。行尾 EOF 也照常交付最后一帧；完全没有内容才返回 io.EOF。
func (r *FrameReader) ReadFrame() (Frame, error) {
	line, err := r.readLine()
	if err != nil {
		return Frame{}, err
	}
	return DecodeFrame(line)
}

func (r *FrameReader) readLine() ([]byte, error) {
	r.buffer = r.buffer[:0]
	for {
		chunk, err := r.reader.ReadSlice('\n')
		if len(r.buffer)+len(chunk) > MaxFrameBytes {
			return nil, fmt.Errorf("hub: read: frame exceeds MaxFrameBytes: %w", ErrFrameTooLarge)
		}
		r.buffer = append(r.buffer, chunk...)
		switch {
		case err == nil:
			return r.buffer, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			if len(bytes.TrimSpace(r.buffer)) == 0 {
				return nil, io.EOF
			}
			return r.buffer, nil
		default:
			return nil, fmt.Errorf("hub: read frame: %w", err)
		}
	}
}
