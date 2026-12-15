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

// encodeError 标记"帧在本地编码阶段就失败"（校验不通过、JSON 不可序列化），
// 区别于写连接失败：这类错误根本还没碰过连接，调用方不得据此判断链。
//
// Error() 原样透出内层错误，保持既有错误文案不变。
type encodeError struct {
	err error
}

func (e *encodeError) Error() string { return e.err.Error() }
func (e *encodeError) Unwrap() error { return e.err }

func wrapEncodeError(err error) error {
	if err == nil {
		return nil
	}
	return &encodeError{err: err}
}

// IsEncodeError 报告错误是否发生在帧的**本地编码阶段**（校验/JSON 序列化），
// 而不是写连接阶段。超限（ErrFrameTooLarge）单独由 errors.Is 判定。
func IsEncodeError(err error) bool {
	var target *encodeError
	return errors.As(err, &target)
}

// FrameTooLargeError 是帧超过 MaxFrameBytes 时的具体错误：携带编码后的
// JSON 字节数（不含换行），供写失败分类日志直接引用，不必把整帧再编一遍。
type FrameTooLargeError struct {
	// Bytes 是编码后 JSON 的字节数（不含行尾换行）。
	Bytes int
}

// Error 与既有的 EncodeFrame 超限文案逐字一致。
func (e *FrameTooLargeError) Error() string {
	return fmt.Sprintf("hub: encode: %d bytes: %v", e.Bytes, ErrFrameTooLarge)
}

// Unwrap 让 errors.Is(err, ErrFrameTooLarge) 成立。
func (e *FrameTooLargeError) Unwrap() error { return ErrFrameTooLarge }

// frameWriteError 给写阶段失败附上线上字节数（含换行），错误文案不变。
type frameWriteError struct {
	bytes int
	err   error
}

func (e *frameWriteError) Error() string { return e.err.Error() }
func (e *frameWriteError) Unwrap() error { return e.err }

// FrameWireBytes 返回一个帧错误携带的线上字节数（含换行）；
// 0 表示该错误不携带帧大小。给写失败分类/日志用，不触发重新编码。
func FrameWireBytes(err error) int {
	var tooLarge *FrameTooLargeError
	if errors.As(err, &tooLarge) {
		return tooLarge.Bytes + 1
	}
	var writeErr *frameWriteError
	if errors.As(err, &writeErr) {
		return writeErr.bytes
	}
	return 0
}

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
	return AppendFrame(nil, frame)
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

// frameBufPool 复用 FrameWriter 的单帧编码缓冲：同步池、归还时带上限
// （超过 maxRetainedFrameWriterBufCap 的缓冲直接丢弃，避免大帧长期驻留内存）。
var frameBufPool = sync.Pool{
	New: func() any {
		return new([]byte)
	},
}

// FrameWriter 是 JSONL 写出端：一次一帧、每帧一行、并发安全。
//
// 编码在写锁**之外**完成（校验/序列化/大小判定都不持有 mu），锁内只做
// write + Flush，缩短大帧编码对同一连接上其它写者的阻塞；帧顺序仍由锁的
// 获取顺序串行化，每帧一次 WriteFrame 写入一条完整行并立即 Flush。
type FrameWriter struct {
	mu     sync.Mutex
	writer *bufio.Writer
}

// NewFrameWriter 包一层缓冲写（关闭/结束时必须 Flush）。
func NewFrameWriter(w io.Writer) *FrameWriter {
	return &FrameWriter{writer: bufio.NewWriter(w)}
}

// WriteFrame 编码并写出一帧（含换行），随后立即 Flush——
// 半行留在缓冲区里等于对端永远收不到。
func (w *FrameWriter) WriteFrame(frame Frame) error {
	return w.writeAppended(func(buf []byte) ([]byte, error) {
		return AppendFrame(buf, frame)
	})
}

// WriteRequestFrame 直接编码并写出一条命令帧（不经 RawMessage 二次编码）。
func (w *FrameWriter) WriteRequestFrame(id, method string, params any) error {
	return w.writeAppended(func(buf []byte) ([]byte, error) {
		return AppendRequestFrame(buf, id, method, params)
	})
}

// WriteResultFrame 直接编码并写出一条成功回执（不经 RawMessage 二次编码）。
func (w *FrameWriter) WriteResultFrame(id string, result any) error {
	return w.writeAppended(func(buf []byte) ([]byte, error) {
		return AppendResultFrame(buf, id, result)
	})
}

func (w *FrameWriter) writeAppended(encode func([]byte) ([]byte, error)) error {
	bufPtr := frameBufPool.Get().(*[]byte)
	line, err := encode((*bufPtr)[:0])
	if err != nil {
		releaseFrameBuf(bufPtr, line)
		return err
	}
	line = append(line, '\n')
	release := func() { releaseFrameBuf(bufPtr, line) }

	w.mu.Lock()
	_, writeErr := w.writer.Write(line)
	if writeErr != nil {
		w.mu.Unlock()
		release()
		return &frameWriteError{bytes: len(line), err: fmt.Errorf("hub: write frame: %w", writeErr)}
	}
	flushErr := w.writer.Flush()
	w.mu.Unlock()
	release()
	if flushErr != nil {
		return &frameWriteError{bytes: len(line), err: fmt.Errorf("hub: flush frame: %w", flushErr)}
	}
	return nil
}

func releaseFrameBuf(bufPtr *[]byte, line []byte) {
	if cap(line) > maxRetainedFrameWriterBufCap {
		*bufPtr = nil
	} else {
		*bufPtr = line[:0]
	}
	frameBufPool.Put(bufPtr)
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
	accumulating := false
	for {
		chunk, err := r.reader.ReadSlice('\n')
		if err == nil {
			if !accumulating {
				if len(chunk) > MaxFrameBytes {
					return nil, fmt.Errorf("hub: read: frame exceeds MaxFrameBytes: %w", ErrFrameTooLarge)
				}
				// 单块整行：直接解码，省掉一次整行拷贝（DecodeFrame 会自行
				// 拷贝出 params/result，返回的 Frame 不持有 bufio 缓冲引用）。
				return chunk, nil
			}
			if len(r.buffer)+len(chunk) > MaxFrameBytes {
				return nil, fmt.Errorf("hub: read: frame exceeds MaxFrameBytes: %w", ErrFrameTooLarge)
			}
			r.buffer = append(r.buffer, chunk...)
			return r.buffer, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(r.buffer)+len(chunk) > MaxFrameBytes {
				return nil, fmt.Errorf("hub: read: frame exceeds MaxFrameBytes: %w", ErrFrameTooLarge)
			}
			r.buffer = append(r.buffer, chunk...)
			accumulating = true
			continue
		}
		if errors.Is(err, io.EOF) {
			if !accumulating {
				if len(chunk) == 0 {
					return nil, io.EOF
				}
				if len(chunk) > MaxFrameBytes {
					return nil, fmt.Errorf("hub: read: frame exceeds MaxFrameBytes: %w", ErrFrameTooLarge)
				}
				if len(bytes.TrimSpace(chunk)) == 0 {
					return nil, io.EOF
				}
				return chunk, nil
			}
			if len(r.buffer)+len(chunk) > MaxFrameBytes {
				return nil, fmt.Errorf("hub: read: frame exceeds MaxFrameBytes: %w", ErrFrameTooLarge)
			}
			r.buffer = append(r.buffer, chunk...)
			if len(bytes.TrimSpace(r.buffer)) == 0 {
				return nil, io.EOF
			}
			return r.buffer, nil
		}
		return nil, fmt.Errorf("hub: read frame: %w", err)
	}
}
