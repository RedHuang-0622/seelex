package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"unicode/utf8"
)

// AppendFrame 把一帧编码并追加到 dst（**不带**换行）。
//
// 与旧实现（json.Marshal(Frame)）的 wire 字节逐字一致：字段顺序
// v/id/method/params/result/error，RawMessage 直接复用已编码字节（仅在其含
// 需压缩的空白或需 HTML 转义字符时回退到 json.Marshal 走原路径）。
func AppendFrame(dst []byte, frame Frame) ([]byte, error) {
	if err := validateFrameForEncode(&frame); err != nil {
		return dst, wrapEncodeError(err)
	}
	startLen := len(dst)
	dst = appendFrameStart(dst, frame.V, frame.ID, frame.Method)
	var err error
	if len(frame.Params) > 0 {
		dst = append(dst, `,"params":`...)
		dst, err = appendRawJSON(dst, frame.Params)
		if err != nil {
			return dst[:startLen], wrapEncodeError(fmt.Errorf("hub: encode frame: %w", err))
		}
	}
	if len(frame.Result) > 0 {
		dst = append(dst, `,"result":`...)
		dst, err = appendRawJSON(dst, frame.Result)
		if err != nil {
			return dst[:startLen], wrapEncodeError(fmt.Errorf("hub: encode frame: %w", err))
		}
	}
	if frame.Error != nil {
		dst = append(dst, `,"error":`...)
		dst, err = appendValueJSON(dst, frame.Error)
		if err != nil {
			return dst[:startLen], wrapEncodeError(fmt.Errorf("hub: encode frame: %w", err))
		}
	}
	dst = append(dst, '}')
	if err := checkEncodedSize(startLen, len(dst)); err != nil {
		return dst[:startLen], err
	}
	return dst, nil
}

// AppendRequestFrame 直接编码一条命令帧（params 为 nil 时不写 params 字段），
// 避免先 Marshal 成 RawMessage 再二次编码。
func AppendRequestFrame(dst []byte, id, method string, params any) ([]byte, error) {
	if !IsKnownMethod(method) {
		return dst, wrapEncodeError(&UnknownMethodError{Method: method})
	}
	startLen := len(dst)
	dst = appendFrameStart(dst, ProtoVersion, id, method)
	if params != nil {
		dst = append(dst, `,"params":`...)
		var err error
		dst, err = appendValueJSON(dst, params)
		if err != nil {
			return dst[:startLen], wrapEncodeError(fmt.Errorf("hub: encode params of %q: %w", method, err))
		}
	}
	dst = append(dst, '}')
	if err := checkEncodedSize(startLen, len(dst)); err != nil {
		return dst[:startLen], err
	}
	return dst, nil
}

// AppendResultFrame 直接编码一条成功回执（result 为 nil 时写 "result":null），
// 避免先 Marshal 成 RawMessage 再二次编码。
func AppendResultFrame(dst []byte, id string, result any) ([]byte, error) {
	startLen := len(dst)
	dst = appendFrameStart(dst, ProtoVersion, id, "")
	if result != nil {
		dst = append(dst, `,"result":`...)
		var err error
		dst, err = appendValueJSON(dst, result)
		if err != nil {
			return dst[:startLen], wrapEncodeError(fmt.Errorf("hub: encode result of %q: %w", id, err))
		}
	} else {
		dst = append(dst, `,"result":null`...)
	}
	dst = append(dst, '}')
	if err := checkEncodedSize(startLen, len(dst)); err != nil {
		return dst[:startLen], err
	}
	return dst, nil
}

func checkEncodedSize(startLen, endLen int) error {
	if n := endLen - startLen; n > MaxFrameBytes {
		return &FrameTooLargeError{Bytes: n}
	}
	return nil
}

func appendFrameStart(dst []byte, v int, id, method string) []byte {
	dst = append(dst, `{"v":`...)
	dst = strconv.AppendInt(dst, int64(v), 10)
	if id != "" {
		dst = append(dst, `,"id":`...)
		dst = appendJSONString(dst, id)
	}
	if method != "" {
		dst = append(dst, `,"method":`...)
		dst = appendJSONString(dst, method)
	}
	return dst
}

// appendRawJSON 追加一段已经是 JSON 的字节。语法非法显式报错；
// 仅在旧路径 json.Marshal(RawMessage) 会改写字节（压缩空白或 HTML 转义）时
// 才回退到 json.Marshal，保证 wire 字节与旧实现逐字一致。
func appendRawJSON(dst []byte, raw json.RawMessage) ([]byte, error) {
	if !json.Valid(raw) {
		// 与 encoding/json 的错误口径保持同一层语义（调用方再加字段上下文）。
		return dst, errors.New("json: error calling MarshalJSON for type json.RawMessage: invalid JSON")
	}
	if rawNeedsRewrite(raw) {
		out, err := json.Marshal(raw)
		if err != nil {
			return dst, err
		}
		return append(dst, out...), nil
	}
	return append(dst, raw...), nil
}

// rawNeedsRewrite 报告 json.Marshal(RawMessage)（内部走 escapeHTML 的 compact）
// 是否会改变这段字节：字符串外空白会被删掉，< > & 与 U+2028/U+2029 会被转义。
func rawNeedsRewrite(raw []byte) bool {
	inString := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inString {
			if c == '\\' {
				i++ // 跳过转义后的下一个字节；\uXXXX 的剩余 HEX 字节不是特殊字符
				continue
			}
			if c == '"' {
				inString = false
				continue
			}
		} else {
			switch c {
			case '"':
				inString = true
				continue
			case ' ', '\t', '\n', '\r':
				return true
			}
		}
		if c == '<' || c == '>' || c == '&' {
			return true
		}
		if c == 0xE2 && i+2 < len(raw) && raw[i+1] == 0x80 && raw[i+2]&^1 == 0xA8 {
			return true
		}
	}
	return false
}

// appendValueJSON 把一个 Go 值按 json.Marshal 的规则（escapeHTML=true）追加到 dst。
//
// 采用池化的 json.Encoder + 追加式 writer：值直接写进调用方的缓冲，不产生
// 中间 []byte（RawMessage 直接复用原字节，见 appendRawJSON）。
func appendValueJSON(dst []byte, v any) ([]byte, error) {
	switch raw := v.(type) {
	case json.RawMessage:
		if raw == nil {
			return append(dst, "null"...), nil
		}
		return appendRawJSON(dst, raw)
	case *json.RawMessage:
		if raw == nil {
			return append(dst, "null"...), nil
		}
		return appendRawJSON(dst, *raw)
	}
	ve := valueEncoderPool.Get().(*valueEncoder)
	ve.w.dst = dst
	err := ve.enc.Encode(v)
	out := ve.w.dst
	ve.w.dst = nil
	valueEncoderPool.Put(ve)
	if err != nil {
		return dst, err
	}
	// json.Encoder.Encode 固定追加一个换行；帧是不带换行的行体。
	if len(out) > len(dst) && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return out, nil
}

// valueAppendWriter 是 json.Encoder 的追加式 io.Writer：写入直接落到帧缓冲。
type valueAppendWriter struct {
	dst []byte
}

func (w *valueAppendWriter) Write(p []byte) (int, error) {
	w.dst = append(w.dst, p...)
	return len(p), nil
}

type valueEncoder struct {
	w   valueAppendWriter
	enc *json.Encoder
}

var valueEncoderPool = sync.Pool{
	New: func() any {
		ve := &valueEncoder{}
		ve.enc = json.NewEncoder(&ve.w)
		return ve
	},
}

const hexDigits = "0123456789abcdef"

// appendJSONString 按 encoding/json（escapeHTML=true）的规则转义并追加 JSON 字符串。
// 与 json.Marshal(s) 的字节逐字一致。
func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if b >= 0x20 && b != '\\' && b != '"' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				// < 0x20 且非上述短转义；以及 < > &。
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xF])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, `\ufffd`...)
			i += size
			start = i
			continue
		}
		if c == '\u2028' || c == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[c&0xF])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	dst = append(dst, '"')
	return dst
}
