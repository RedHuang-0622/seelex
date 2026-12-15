package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"
)

// DecodeFrame 解析一行 JSON。
//
// 三件事必须同时成立，否则显式报错：
//   - v 必须等于 ProtoVersion（版本不匹配 → ErrVersionMismatch / VERSION_UNSUPPORTED）；
//   - 未知 JSON 字段被忽略（向前兼容靠它）；
//   - 有 method 时必须是契约方法表内的名字（否则 UnknownMethodError）。
//
// 实现只做一次整行 JSON 校验（json.Valid，零分配）+ 一次顶层字段扫描，
// 每个 params/result 只拷贝一次进 Frame（避免反射式 Unmarshal 的二次解析与
// RawMessage.UnmarshalJSON 开销）；语义与 json.Unmarshal 对齐：重复键后者生效，
// null 对字符串/整数字段是 no-op、对 RawMessage/error 指针生效。
func DecodeFrame(line []byte) (Frame, error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return Frame{}, ErrEmptyFrame
	}
	if len(trimmed) > MaxFrameBytes {
		return Frame{}, fmt.Errorf("hub: decode: %d bytes: %w", len(trimmed), ErrFrameTooLarge)
	}
	frame, err := decodeFrameJSON(trimmed)
	if err != nil {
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

var (
	keyV      = []byte("v")
	keyID     = []byte("id")
	keyMethod = []byte("method")
	keyParams = []byte("params")
	keyResult = []byte("result")
	keyError  = []byte("error")
)

func decodeFrameJSON(b []byte) (Frame, error) {
	if !json.Valid(b) {
		// 冷路径：借 encoding/json 给出与旧实现同口径的语法错误，不产生拷贝。
		var raw json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			return Frame{}, err
		}
		return Frame{}, errors.New("invalid JSON")
	}
	if b[0] != '{' {
		var frame Frame
		if err := json.Unmarshal(b, &frame); err != nil {
			return Frame{}, err
		}
		return Frame{}, errors.New("hub: frame must be a JSON object")
	}
	var frame Frame
	i := 1
	for {
		i = skipJSONSpace(b, i)
		if i >= len(b) {
			return Frame{}, errors.New("unexpected end of JSON input")
		}
		if b[i] == '}' {
			return frame, nil
		}
		if b[i] != '"' {
			return Frame{}, errors.New("invalid JSON object")
		}
		keyClose := scanJSONStringEnd(b, i)
		rawKey := b[i+1 : keyClose]
		var key string
		needKeyString := bytes.IndexByte(rawKey, '\\') >= 0 || !utf8.Valid(rawKey)
		if needKeyString {
			if err := json.Unmarshal(b[i:keyClose+1], &key); err != nil {
				return Frame{}, err
			}
		}
		i = skipJSONSpace(b, keyClose+1)
		if i >= len(b) || b[i] != ':' {
			return Frame{}, errors.New("invalid JSON object")
		}
		i = skipJSONSpace(b, i+1)
		valStart := i
		valEnd := scanJSONValueEnd(b, valStart)
		val := b[valStart:valEnd]

		matchKey := func(lit []byte) bool {
			if needKeyString {
				return key == string(lit)
			}
			return bytes.Equal(rawKey, lit)
		}
		switch {
		case matchKey(keyV):
			if !isJSONNull(val) {
				if err := decodeFrameInt(val, &frame.V); err != nil {
					return Frame{}, err
				}
			}
		case matchKey(keyID):
			// 与 encoding/json 对齐：null 解到 string 是 no-op（重复键时保留前值）。
			if !isJSONNull(val) {
				s, err := decodeFrameString(val)
				if err != nil {
					return Frame{}, err
				}
				frame.ID = s
			}
		case matchKey(keyMethod):
			if !isJSONNull(val) {
				s, err := decodeFrameString(val)
				if err != nil {
					return Frame{}, err
				}
				frame.Method = s
			}
		case matchKey(keyParams):
			raw := make(json.RawMessage, len(val))
			copy(raw, val)
			frame.Params = raw
		case matchKey(keyResult):
			raw := make(json.RawMessage, len(val))
			copy(raw, val)
			frame.Result = raw
		case matchKey(keyError):
			if isJSONNull(val) {
				frame.Error = nil
				break
			}
			var protocol ProtocolError
			if err := json.Unmarshal(val, &protocol); err != nil {
				return Frame{}, err
			}
			frame.Error = &protocol
		}
		i = skipJSONSpace(b, valEnd)
		if i >= len(b) {
			return Frame{}, errors.New("unexpected end of JSON input")
		}
		if b[i] == ',' {
			i++
			continue
		}
		if b[i] == '}' {
			return frame, nil
		}
		return Frame{}, errors.New("invalid JSON object")
	}
}

func skipJSONSpace(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

func isJSONNull(val []byte) bool {
	return len(val) == 4 && val[0] == 'n' && val[1] == 'u' && val[2] == 'l' && val[3] == 'l'
}

// scanJSONStringEnd 返回从 start（开引号）开始的 JSON 字符串的闭引号下标。
// 调用前已由 json.Valid 保证语法合法。
func scanJSONStringEnd(b []byte, start int) int {
	for i := start + 1; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(b) - 1
}

// scanJSONValueEnd 返回从 start 开始的 JSON 值结束后的下标（不含）。
func scanJSONValueEnd(b []byte, start int) int {
	switch b[start] {
	case '"':
		return scanJSONStringEnd(b, start) + 1
	case '{', '[':
		depth := 0
		inString := false
		for i := start; i < len(b); i++ {
			c := b[i]
			if inString {
				if c == '\\' {
					i++
				} else if c == '"' {
					inString = false
				}
				continue
			}
			switch c {
			case '"':
				inString = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1
				}
			}
		}
		return len(b)
	default:
		i := start
		for i < len(b) {
			c := b[i]
			if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\n' || c == '\r' {
				break
			}
			i++
		}
		return i
	}
}

func decodeFrameString(val []byte) (string, error) {
	if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
		inner := val[1 : len(val)-1]
		if bytes.IndexByte(inner, '\\') < 0 && utf8.Valid(inner) {
			return string(inner), nil
		}
	}
	var s string
	if err := json.Unmarshal(val, &s); err != nil {
		return "", err
	}
	return s, nil
}

func decodeFrameInt(val []byte, out *int) error {
	if len(val) == 0 {
		return errors.New("invalid number")
	}
	i := 0
	neg := false
	if val[0] == '-' {
		neg = true
		i = 1
	}
	if i >= len(val) {
		return json.Unmarshal(val, out)
	}
	// 快速路径仅处理普通十进制整数；小数/指数/前导零交给 encoding/json 报错。
	if len(val)-i > 1 && val[i] == '0' {
		return json.Unmarshal(val, out)
	}
	var n int64
	for ; i < len(val); i++ {
		c := val[i]
		if c < '0' || c > '9' {
			return json.Unmarshal(val, out)
		}
		d := int64(c - '0')
		if n > (math.MaxInt64-d)/10 {
			return json.Unmarshal(val, out)
		}
		n = n*10 + d
	}
	if neg {
		n = -n
	}
	if n > math.MaxInt || n < math.MinInt {
		return json.Unmarshal(val, out)
	}
	*out = int(n)
	return nil
}
