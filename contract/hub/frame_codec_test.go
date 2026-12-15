package hub_test

// frame_codec_test.go —— 帧编解码去重（P0-2）与 FrameWriter 写锁解耦（P2）的判据。
//
// 覆盖：
//   1. golden wire 字节：EncodeFrame / AppendFrame / WriteFrame /
//      WriteRequestFrame / WriteResultFrame 与旧 json.Marshal 字节逐字一致；
//   2. 直接编码（params/result 不经 RawMessage）与旧两条路径语义一致；
//   3. DecodeFrame 快速解析与 encoding/json 语义一致（重复键、null、未知字段、
//      转义键、非法帧、边界大小、错误码/方法校验）；
//   4. 并发写帧：每行原子、单写者内顺序保持、全量可读；
//   5. FrameWriter 在写锁外完成校验/编码（锁被阻塞时非法帧立即失败）；
//   6. 直接写回执不再为每帧产生一份 payload 大小的中间分配。

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

func goldenRequestFrame(t *testing.T) hub.Frame {
	t.Helper()
	f, err := hub.NewRequestFrame("c1", hub.MethodTurnOn, map[string]any{"session_id": "s1"})
	if err != nil {
		t.Fatalf("NewRequestFrame: %v", err)
	}
	return f
}

func goldenResultFrame(t *testing.T) hub.Frame {
	t.Helper()
	f, err := hub.NewResultFrame("c1", map[string]any{"accepted": true, "seq": 12})
	if err != nil {
		t.Fatalf("NewResultFrame: %v", err)
	}
	return f
}

func TestGoldenFrameWireBytes(t *testing.T) {
	cases := []struct {
		name       string
		frame      hub.Frame
		want       string
		appendPath func() ([]byte, error)
	}{
		{
			name:  "request",
			frame: goldenRequestFrame(t),
			want:  `{"v":35,"id":"c1","method":"turn.on","params":{"session_id":"s1"}}`,
			appendPath: func() ([]byte, error) {
				return hub.AppendRequestFrame(nil, "c1", hub.MethodTurnOn, map[string]any{"session_id": "s1"})
			},
		},
		{
			name:  "result",
			frame: goldenResultFrame(t),
			want:  `{"v":35,"id":"c1","result":{"accepted":true,"seq":12}}`,
			appendPath: func() ([]byte, error) {
				return hub.AppendResultFrame(nil, "c1", map[string]any{"accepted": true, "seq": 12})
			},
		},
		{
			name: "html_and_unicode_escaping",
			frame: func() hub.Frame {
				f, err := hub.NewRequestFrame("c2", hub.MethodSessionCreate, map[string]any{"text": "<tag>&你好🚀\u2028"})
				if err != nil {
					t.Fatalf("NewRequestFrame: %v", err)
				}
				return f
			}(),
			want: `{"v":35,"id":"c2","method":"session.create","params":{"text":"\u003ctag\u003e\u0026你好🚀\u2028"}}`,
			appendPath: func() ([]byte, error) {
				return hub.AppendRequestFrame(nil, "c2", hub.MethodSessionCreate, map[string]any{"text": "<tag>&你好🚀\u2028"})
			},
		},
		{
			name:  "error_frame",
			frame: hub.NewErrorFrame("c9", hub.NewProtocolError(hub.ErrCodeQueueFull, "队列已满<&>").WithRemedy("重连后 replay")),
			want:  `{"v":35,"id":"c9","error":{"code":"QUEUE_FULL","message":"队列已满\u003c\u0026\u003e","remedy":"重连后 replay"}}`,
		},
		{
			name: "raw_params_with_whitespace_and_escapes",
			frame: hub.Frame{
				V:      hub.ProtoVersion,
				ID:     `id"quote\slash`,
				Method: hub.MethodTurnOn,
				Params: json.RawMessage(`{ "a" : 1, "b" : "<x>&\u2028" }`),
			},
			want: `{"v":35,"id":"id\"quote\\slash","method":"turn.on","params":{"a":1,"b":"\u003cx\u003e\u0026\u2028"}}`,
		},
		{
			name: "raw_result",
			frame: hub.Frame{
				V:      hub.ProtoVersion,
				ID:     "r1",
				Result: json.RawMessage(`{"z":1}`),
			},
			want: `{"v":35,"id":"r1","result":{"z":1}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hub.EncodeFrame(tc.frame)
			if err != nil {
				t.Fatalf("EncodeFrame: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("EncodeFrame bytes = %q, want %q", got, tc.want)
			}
			appended, err := hub.AppendFrame([]byte("prefix"), tc.frame)
			if err != nil {
				t.Fatalf("AppendFrame: %v", err)
			}
			if string(appended) != "prefix"+tc.want {
				t.Fatalf("AppendFrame bytes = %q, want %q", appended, "prefix"+tc.want)
			}
			if tc.appendPath != nil {
				direct, err := tc.appendPath()
				if err != nil {
					t.Fatalf("direct append path: %v", err)
				}
				if string(direct) != tc.want {
					t.Fatalf("direct append bytes = %q, want %q", direct, tc.want)
				}
			}
			// WriteFrame 写出 golden + 换行。
			var out bytes.Buffer
			w := hub.NewFrameWriter(&out)
			if err := w.WriteFrame(tc.frame); err != nil {
				t.Fatalf("WriteFrame: %v", err)
			}
			if out.String() != tc.want+"\n" {
				t.Fatalf("WriteFrame bytes = %q, want %q", out.String(), tc.want+"\n")
			}
			// 写出的帧必须可解回同一字段。
			back, err := hub.DecodeFrame([]byte(tc.want))
			if err != nil {
				t.Fatalf("DecodeFrame(golden): %v", err)
			}
			if back.V != tc.frame.V || back.ID != tc.frame.ID || back.Method != tc.frame.Method {
				t.Fatalf("decode header = %+v, want %+v", back, tc.frame)
			}
		})
	}
}

func TestDirectFrameEncodingMatchesLegacyPaths(t *testing.T) {
	values := []struct {
		name   string
		result any
	}{
		{"nil", nil},
		{"struct", struct {
			Accepted bool   `json:"accepted"`
			Text     string `json:"text"`
		}{true, "<a>&你好🚀\u2029"}},
		{"map", map[string]any{"b": 2, "a": "<x>", "c": []string{"一", "二"}}},
		{"string", "line\n\t\"\\\x00\x7f"},
		{"number", 12345},
		{"raw_message", json.RawMessage(`{"raw": true}`)},
		{"raw_message_whitespace", json.RawMessage(`{ "raw" : "a<b" }`)},
		{"nil_raw_message", json.RawMessage(nil)},
	}
	for _, tc := range values {
		t.Run("result/"+tc.name, func(t *testing.T) {
			legacyFrame, err := hub.NewResultFrame("id\"<&>", tc.result)
			if err != nil {
				t.Fatalf("NewResultFrame: %v", err)
			}
			want, err := hub.EncodeFrame(legacyFrame)
			if err != nil {
				t.Fatalf("EncodeFrame(legacy): %v", err)
			}
			got, err := hub.AppendResultFrame(nil, "id\"<&>", tc.result)
			if err != nil {
				t.Fatalf("AppendResultFrame: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("direct result = %q, legacy = %q", got, want)
			}
			var out bytes.Buffer
			if err := hub.NewFrameWriter(&out).WriteResultFrame("id\"<&>", tc.result); err != nil {
				t.Fatalf("WriteResultFrame: %v", err)
			}
			if !bytes.Equal(out.Bytes(), append(want, '\n')) {
				t.Fatalf("WriteResultFrame = %q, want %q", out.Bytes(), append(want, '\n'))
			}
		})
	}

	ids := []string{
		"plain",
		`quote"slash\`,
		"ctrl\x00\b\f\n\r\t\x1f",
		"<html>&amp",
		"中文🚀\u2028\u2029",
		"\xff\xfeinvalid-utf8",
		"",
	}
	for _, id := range ids {
		wantFrame := hub.Frame{V: hub.ProtoVersion, ID: id, Method: hub.MethodTurnOn}
		want, err := hub.EncodeFrame(wantFrame)
		if err != nil {
			t.Fatalf("EncodeFrame(id=%q): %v", id, err)
		}
		got, err := hub.AppendRequestFrame(nil, id, hub.MethodTurnOn, nil)
		if err != nil {
			t.Fatalf("AppendRequestFrame(id=%q): %v", id, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("id %q: direct = %q, legacy = %q", id, got, want)
		}
	}
}

func TestDirectAppendEncodeErrors(t *testing.T) {
	if _, err := hub.AppendRequestFrame(nil, "c1", "turn.explode", nil); !hub.IsUnknownMethod(err) || !hub.IsEncodeError(err) {
		t.Fatalf("unknown method err = %v, want IsUnknownMethod + IsEncodeError", err)
	}
	if _, err := hub.AppendRequestFrame(nil, "c1", hub.MethodTurnOn, make(chan int)); !hub.IsEncodeError(err) {
		t.Fatalf("unmarshalable params err = %v, want IsEncodeError", err)
	}
	if _, err := hub.AppendResultFrame(nil, "c1", make(chan int)); !hub.IsEncodeError(err) {
		t.Fatalf("unmarshalable result err = %v, want IsEncodeError", err)
	}
	if _, err := hub.AppendFrame(nil, hub.Frame{V: hub.ProtoVersion, ID: "c1"}); !errors.Is(err, hub.ErrMissingMethod) {
		t.Fatalf("missing method err = %v, want ErrMissingMethod", err)
	}
	oversized := struct {
		Rows string `json:"rows"`
	}{Rows: strings.Repeat("x", hub.MaxFrameBytes+16)}
	_, err := hub.AppendResultFrame(nil, "big", oversized)
	if !errors.Is(err, hub.ErrFrameTooLarge) {
		t.Fatalf("oversized err = %v, want ErrFrameTooLarge", err)
	}
	if n := hub.FrameWireBytes(err); n <= hub.MaxFrameBytes {
		t.Fatalf("FrameWireBytes(oversized) = %d, want > %d", n, hub.MaxFrameBytes)
	}
	if hub.IsEncodeError(err) {
		t.Fatalf("oversized 不应被当成普通编码失败：%v", err)
	}
}

func TestDecodeFrameSemanticsMatchEncodingJSON(t *testing.T) {
	valid := []string{
		`{"v":35,"id":"c1","method":"turn.on","params":{"session_id":"s1"},"future":{"nested":[1,2,{"x":"}"}]}}`,
		`{ "v" : 35 , "id" : "c1" , "method" : "turn.on" , "params" : { "a" : 1 } }`,
		`{"v":35,"id":"c1","id":"c2","method":"turn.on","params":"first","params":"second"}`,
		`{"v":35,"id":null,"method":"turn.on"}`,
		`{"v":35,"id":"c1","id":null,"method":"turn.on"}`,
		`{"\u0076":35,"\u0069d":"escaped","method":"turn.on"}`,
		`{"v":35,"id":"c1","method":"turn.on","params":null}`,
		`{"v":35,"id":"c1","result":{"z":1},"result":null}`,
		`{"v":35,"id":"c1","method":"turn.on","params":"\u4f60\u597d"}`,
	}
	for _, line := range valid {
		var legacy hub.Frame
		if err := json.Unmarshal([]byte(line), &legacy); err != nil {
			t.Fatalf("legacy json.Unmarshal(%q): %v", line, err)
		}
		// 只比较可比较/可判别的字段；params/result 的编码差异不应由解码引入。
		got, err := hub.DecodeFrame([]byte(line))
		if err == nil {
			if got.V != legacy.V || got.ID != legacy.ID || got.Method != legacy.Method {
				t.Fatalf("DecodeFrame(%q) = %+v, legacy = %+v", line, got, legacy)
			}
			if !rawJSONEqual(got.Params, legacy.Params) || !rawJSONEqual(got.Result, legacy.Result) {
				t.Fatalf("DecodeFrame(%q) raw params/result = %q/%q, legacy = %q/%q",
					line, got.Params, got.Result, legacy.Params, legacy.Result)
			}
			if (got.Error == nil) != (legacy.Error == nil) {
				t.Fatalf("DecodeFrame(%q) error presence mismatch", line)
			}
		} else {
			// json.Unmarshal 成功而 DecodeFrame 失败只允许是版本/方法校验层拒绝。
			// 这里所有用例都应是合法帧。
			if legacy.V == hub.ProtoVersion && (legacy.Method == "" || hub.IsKnownMethod(legacy.Method)) {
				t.Fatalf("DecodeFrame(%q) unexpected error: %v", line, err)
			}
		}
	}

	// 重复键 null 的 no-op 语义（encoding/json 对 string/int 的 null 不动前值）。
	got, err := hub.DecodeFrame([]byte(`{"v":35,"id":"c1","id":null,"method":"turn.on"}`))
	if err != nil {
		t.Fatalf("duplicate null id: %v", err)
	}
	if got.ID != "c1" {
		t.Fatalf("duplicate null id => %q, want c1", got.ID)
	}
	got, err = hub.DecodeFrame([]byte(`{"v":35,"id":null,"method":"turn.on"}`))
	if err != nil {
		t.Fatalf("null id: %v", err)
	}
	if got.ID != "" {
		t.Fatalf("null id => %q, want empty", got.ID)
	}

	invalid := []string{
		`{not-json`,
		`{"v":35,"id":"c1","method":"turn.on"} trailing`,
		`[]`,
		`"string"`,
		`{"v":"35","id":"c1","method":"turn.on"}`,
		`{"v":35.0,"id":"c1","method":"turn.on"}`,
		`{"v":99999999999999999999999999,"id":"c1","method":"turn.on"}`,
		`{"v":35,"id":42,"method":"turn.on"}`,
		`{"v":35,"id":"c1","method":"turn.on","error":"nope"}`,
	}
	for _, line := range invalid {
		var legacy hub.Frame
		legacyErr := json.Unmarshal([]byte(line), &legacy)
		_, gotErr := hub.DecodeFrame([]byte(line))
		if legacyErr == nil {
			t.Fatalf("test input %q unexpectedly valid for encoding/json", line)
		}
		if gotErr == nil {
			t.Fatalf("DecodeFrame(%q) accepted invalid frame", line)
		}
	}

	// 版本/未知方法/空帧/超限的既有判据不变。
	if _, err := hub.DecodeFrame([]byte(`{"v":1,"id":"c1","method":"hello"}`)); !errors.Is(err, hub.ErrVersionMismatch) {
		t.Fatalf("version mismatch err = %v", err)
	}
	if _, err := hub.DecodeFrame([]byte(`{"v":35,"id":"c1","method":"turn.explode"}`)); !hub.IsUnknownMethod(err) {
		t.Fatalf("unknown method err = %v", err)
	}
	if _, err := hub.DecodeFrame([]byte(" \n ")); !errors.Is(err, hub.ErrEmptyFrame) {
		t.Fatalf("empty frame err = %v", err)
	}
	tooBig := []byte(`{"v":35,"id":"c1","method":"turn.on","params":"` + strings.Repeat("y", hub.MaxFrameBytes) + `"}`)
	if _, err := hub.DecodeFrame(tooBig); !errors.Is(err, hub.ErrFrameTooLarge) {
		t.Fatalf("oversized decode err = %v", err)
	}
}

func rawJSONEqual(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	ca, errA := compactJSON(a)
	cb, errB := compactJSON(b)
	if errA != nil || errB != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(ca, cb)
}

func compactJSON(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func TestFrameReaderSingleChunkAndBoundaries(t *testing.T) {
	// 多帧粘连 + 最后一帧无换行（EOF 也交付）。
	input := `{"v":35,"id":"a","method":"turn.on","params":{"session_id":"s1"}}` + "\n\n" +
		`{"v":35,"id":"b","result":{"ok":true}}`
	reader := hub.NewFrameReader(strings.NewReader(input))
	first, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("read first: %v", err)
	}
	if first.ID != "a" {
		t.Fatalf("first id = %q", first.ID)
	}
	if _, err := reader.ReadFrame(); !errors.Is(err, hub.ErrEmptyFrame) {
		t.Fatalf("blank line err = %v, want ErrEmptyFrame", err)
	}
	second, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("read second: %v", err)
	}
	if second.ID != "b" || string(second.Result) != `{"ok":true}` {
		t.Fatalf("second = %+v", second)
	}
	if _, err := reader.ReadFrame(); !errors.Is(err, io.EOF) {
		t.Fatalf("after last frame err = %v, want io.EOF", err)
	}

	// 超过 64KB 缓冲的帧（跨块拼接路径）。
	payload := struct {
		Text string `json:"text"`
	}{Text: strings.Repeat("z", 100*1024)}
	var stream bytes.Buffer
	w := hub.NewFrameWriter(&stream)
	if err := w.WriteRequestFrame("big", hub.MethodSessionCreate, payload); err != nil {
		t.Fatalf("write big: %v", err)
	}
	// 无换行的尾帧也必须交付。
	frame, err := hub.NewFrameReader(bytes.NewReader(stream.Bytes()[:stream.Len()-1])).ReadFrame()
	if err != nil {
		t.Fatalf("read big without newline: %v", err)
	}
	var decoded struct {
		Text string `json:"text"`
	}
	if err := frame.DecodeParams(&decoded); err != nil || decoded.Text != payload.Text {
		t.Fatalf("big frame decode mismatch: err=%v len=%d", err, len(decoded.Text))
	}

	// 超过 MaxFrameBytes 的读取显式报错。
	over := `{"v":35,"id":"x","method":"turn.on","params":"` + strings.Repeat("q", hub.MaxFrameBytes) + `"}` + "\n"
	if _, err := hub.NewFrameReader(strings.NewReader(over)).ReadFrame(); !errors.Is(err, hub.ErrFrameTooLarge) {
		t.Fatalf("oversized read err = %v, want ErrFrameTooLarge", err)
	}
}

func TestFrameWriterConcurrentOrderingAndAtomicLines(t *testing.T) {
	var stream bytes.Buffer
	w := hub.NewFrameWriter(&stream)
	const writers = 8
	const perWriter = 40
	var wg sync.WaitGroup
	errs := make(chan error, writers*perWriter)
	start := make(chan struct{})
	for g := 0; g < writers; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			for k := 0; k < perWriter; k++ {
				id := fmt.Sprintf("g%d-%d", g, k)
				var err error
				if k%2 == 0 {
					err = w.WriteRequestFrame(id, hub.MethodTurnOn, map[string]any{
						"session_id": id, "text": strings.Repeat("p", 128),
					})
				} else {
					err = w.WriteResultFrame(id, map[string]any{"seq": k, "text": strings.Repeat("r", 128)})
				}
				if err != nil {
					errs <- fmt.Errorf("%s: %w", id, err)
					return
				}
			}
		}(g)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(stream.String(), "\n"), "\n")
	if len(lines) != writers*perWriter {
		t.Fatalf("lines = %d, want %d", len(lines), writers*perWriter)
	}
	for _, line := range lines {
		var probe map[string]any
		if err := json.Unmarshal([]byte(line), &probe); err != nil {
			t.Fatalf("line is not complete JSON: %v\n%s", err, line)
		}
	}
	reader := hub.NewFrameReader(bytes.NewReader(stream.Bytes()))
	last := map[int]int{}
	for i := 0; i < writers*perWriter; i++ {
		frame, err := reader.ReadFrame()
		if err != nil {
			t.Fatalf("read frame %d: %v", i, err)
		}
		var g, k int
		if _, err := fmt.Sscanf(frame.ID, "g%d-%d", &g, &k); err != nil {
			t.Fatalf("frame id %q: %v", frame.ID, err)
		}
		if prev, ok := last[g]; ok && k != prev+1 {
			t.Fatalf("writer %d out of order: prev=%d got=%d", g, prev, k)
		}
		last[g] = k
	}
}

type blockingFrameWriter struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *blockingFrameWriter) Write(p []byte) (int, error) {
	first := false
	w.once.Do(func() {
		first = true
		close(w.entered)
	})
	if first {
		<-w.release
	}
	return len(p), nil
}

// TestWriteFrameEncodesOutsideWriteLock 钉住 P2：校验/编码在写锁之外完成。
// 底层写阻塞持有写锁时，一帧本地编码就会失败的 WriteFrame 必须立即返回错误，
// 而不是排在写锁后面等第一个写结束。
func TestWriteFrameEncodesOutsideWriteLock(t *testing.T) {
	blocking := &blockingFrameWriter{entered: make(chan struct{}), release: make(chan struct{})}
	w := hub.NewFrameWriter(blocking)
	first := hub.Frame{V: hub.ProtoVersion, ID: "c1", Method: hub.MethodTurnOn, Params: json.RawMessage(`{"session_id":"s1"}`)}
	done := make(chan error, 1)
	go func() { done <- w.WriteFrame(first) }()
	select {
	case <-blocking.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first write never reached underlying writer")
	}
	t.Cleanup(func() {
		select {
		case <-blocking.release:
		default:
			close(blocking.release)
		}
		<-done
	})

	invalid := hub.Frame{V: hub.ProtoVersion, ID: "bad", Result: json.RawMessage("{not-json")}
	errCh := make(chan error, 1)
	go func() { errCh <- w.WriteFrame(invalid) }()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("invalid frame accepted")
		}
		if !hub.IsEncodeError(err) {
			t.Fatalf("err = %v, want IsEncodeError", err)
		}
	case <-time.After(500 * time.Millisecond):
		close(blocking.release)
		<-done
		t.Fatal("WriteFrame blocked on write lock before encoding frame")
	}
}

// TestDirectResultWriteAllocationBudget 验证直接编码路径不再为每帧复制一份
// payload 大小的 RawMessage：旧路径 NewResultFrame 先 json.Marshal(result)
// 分配 ≥ len(payload)，WriteFrame 再编码一次；新路径直接写入池化帧缓冲。
func TestDirectResultWriteAllocationBudget(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("race 插桩会改变分配量，分配预算判据只在非 race 构建运行")
	}
	payload := struct {
		Rows string `json:"rows"`
	}{Rows: strings.Repeat("x", 64*1024)}
	w := hub.NewFrameWriter(io.Discard)
	for i := 0; i < 16; i++ {
		if err := w.WriteResultFrame("c1", payload); err != nil {
			t.Fatalf("warmup: %v", err)
		}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	const calls = 100
	for i := 0; i < calls; i++ {
		if err := w.WriteResultFrame("c1", payload); err != nil {
			t.Fatalf("WriteResultFrame: %v", err)
		}
	}
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	// 旧路径仅 NewResultFrame 的 json.Marshal 就会分配 >= calls*len(payload)；
	// 新路径的帧缓冲/编码器均复用，给 payload 总量 1/4 的宽松上界防 GC 抖动。
	legacyMinimum := uint64(calls) * uint64(len(payload.Rows))
	if allocated >= legacyMinimum/4 {
		t.Fatalf("direct WriteResultFrame allocated %d bytes for %d calls; legacy minimum %d (budget %d)",
			allocated, calls, legacyMinimum, legacyMinimum/4)
	}
}

// ---------------------------------------------------------------------------
// A/B 基准：在同一进程内交替跑旧路径（RawMessage 两次编码/json.Unmarshal）
// 与新路径，避免跨进程负载波动影响对比结论。
// ---------------------------------------------------------------------------

func BenchmarkResultWriteLegacy(b *testing.B) { benchResultWriteLegacy(b) }
func BenchmarkResultWriteDirect(b *testing.B) { benchResultWriteDirect(b) }
func BenchmarkFrameRawLegacy(b *testing.B)    { benchFrameRawLegacy(b) }
func BenchmarkFrameRawDirect(b *testing.B)    { benchFrameRawDirect(b) }
func BenchmarkDecodeLargeLegacy(b *testing.B) { benchDecodeLargeLegacy(b) }
func BenchmarkDecodeLargeFast(b *testing.B)   { benchDecodeLargeFast(b) }
func BenchmarkReadSmallLegacy(b *testing.B)   { benchReadSmallLegacy(b) }
func BenchmarkReadSmallDirect(b *testing.B)   { benchReadSmallDirect(b) }

func benchResultPayload() any {
	return map[string]any{"rows": strings.Repeat("x", 64*1024)}
}

func benchResultWriteLegacy(b *testing.B) {
	payload := benchResultPayload()
	var out bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		frame, err := hub.NewResultFrame("c1", payload)
		if err != nil {
			b.Fatal(err)
		}
		line, err := json.Marshal(frame)
		if err != nil {
			b.Fatal(err)
		}
		out.Reset()
		out.Write(line)
		out.WriteByte('\n')
	}
}

func benchResultWriteDirect(b *testing.B) {
	payload := benchResultPayload()
	w := hub.NewFrameWriter(io.Discard)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := w.WriteResultFrame("c1", payload); err != nil {
			b.Fatal(err)
		}
	}
}

func benchRawFrame() hub.Frame {
	return hub.Frame{
		V:      hub.ProtoVersion,
		ID:     "c1",
		Result: json.RawMessage(`{"rows":"` + strings.Repeat("x", 64*1024) + `"}`),
	}
}

func benchFrameRawLegacy(b *testing.B) {
	frame := benchRawFrame()
	var out bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		line, err := json.Marshal(frame)
		if err != nil {
			b.Fatal(err)
		}
		out.Reset()
		out.Write(line)
		out.WriteByte('\n')
	}
}

func benchFrameRawDirect(b *testing.B) {
	frame := benchRawFrame()
	w := hub.NewFrameWriter(io.Discard)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := w.WriteFrame(frame); err != nil {
			b.Fatal(err)
		}
	}
}

func benchDecodeLine() []byte {
	return []byte(`{"v":35,"id":"c1","method":"turn.on","params":{"rows":"` +
		strings.Repeat("x", 64*1024) + `"}}`)
}

func benchDecodeLargeLegacy(b *testing.B) {
	line := benchDecodeLine()
	b.SetBytes(int64(len(line)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > hub.MaxFrameBytes {
			b.Fatal("too large")
		}
		var frame hub.Frame
		if err := json.Unmarshal(trimmed, &frame); err != nil {
			b.Fatal(err)
		}
		if frame.V != hub.ProtoVersion || frame.Method == "" {
			b.Fatal("bad frame")
		}
	}
}

func benchDecodeLargeFast(b *testing.B) {
	line := benchDecodeLine()
	b.SetBytes(int64(len(line)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := hub.DecodeFrame(line); err != nil {
			b.Fatal(err)
		}
	}
}

func benchSmallStream() []byte {
	var buf bytes.Buffer
	w := hub.NewFrameWriter(&buf)
	_ = w.WriteRequestFrame("c1", hub.MethodTurnOn, map[string]any{
		"session_id": "sess-0123456789", "client_msg_id": "m-1",
		"input": map[string]any{"text": strings.Repeat("hello ", 32)},
	})
	return buf.Bytes()
}

const benchSmallFrames = 64

func benchReadSmallLegacy(b *testing.B) {
	one := benchSmallStream()
	stream := bytes.Repeat(one, benchSmallFrames)
	b.SetBytes(int64(len(one)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		br := bufio.NewReaderSize(bytes.NewReader(stream), 64*1024)
		for k := 0; k < benchSmallFrames; k++ {
			line, err := legacyReadLine(br)
			if err != nil {
				b.Fatal(err)
			}
			var frame hub.Frame
			if err := json.Unmarshal(bytes.TrimSpace(line), &frame); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func benchReadSmallDirect(b *testing.B) {
	one := benchSmallStream()
	stream := bytes.Repeat(one, benchSmallFrames)
	b.SetBytes(int64(len(one)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := hub.NewFrameReader(bytes.NewReader(stream))
		for k := 0; k < benchSmallFrames; k++ {
			if _, err := r.ReadFrame(); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// 旧 readLine 行为的最小参考实现（仅用于 A/B 基准，不进生产路径）。
func legacyReadLine(r interface {
	ReadSlice(byte) ([]byte, error)
}) ([]byte, error) {
	var buffer []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(buffer)+len(chunk) > hub.MaxFrameBytes {
			return nil, hub.ErrFrameTooLarge
		}
		buffer = append(buffer, chunk...)
		switch {
		case err == nil:
			return buffer, nil
		case err == io.EOF:
			return buffer, nil
		default:
			return nil, err
		}
	}
}
