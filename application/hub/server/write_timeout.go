package server

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-p3-backpressure 的**连接写超时**面（实施规格 §1 D15 / §4 P3）。
//
// 问题（P1 遗留）：`runPushLoop` 的 `WriteFrame` 在管道缓冲写满时**无上界阻塞**。
// 观察者不读 → 管道 64KB 填满 → 推送循环卡在 WriteFile 里；这时唯一的收尾手段
// 是「关连接」，也就是把「写不出去」当成了「连接坏了」。两种后果都坏：
//   - hub 的推送协程被一个不读的驱动按住在系统调用里（协程与句柄都收不回来，
//     Shutdown 只能靠关句柄兜底）；
//   - 看不出「谁慢、慢到哪一帧、丢了什么」——只能猜。
//
// 现在的口径（本文件）：
//  1. **每一次写系统调用都有上界**（默认 5s）。上界来自句柄自身的能力
//     （`SetWriteDeadline`：Windows 上是 IOCP 定时器 + CancelIoEx，Unix 上是
//     套接字/管道 poll 超时），不是定时器扫描，也不是另起一个协程去超时放弃。
//  2. 超时 = **这一帧没送达**（不是"连接坏了"也一样对待，但先记一笔再断连）：
//     落一条 `PushWriteFailure`（观察者、方法、会话、seq、耗时、上界）+ 一行日志；
//     然后关订阅（观察者表立刻归零）再关连接。
//  3. 断连之后驱动带 `from_cursor` 重注册即可经 `replay` 补齐：丢的是**帧**不是
//     **事件**，事件的权威在 `Fanout` 的重播环与盘上。
//
// 为什么不在写超时后先试着发 `gap(queue_full)`：写超时的定义就是"这条管道已经
// 送不进任何东西"，再写一条 gap 只会再卡一个上界。gap 的语义由重连补齐承担
// （`from_cursor` → `replay`，补不回来时是 `gap(replay_truncated)`），日志与
// 记录负责"不得静默吞掉"。

// DefaultWriteTimeout 是一条连接上一次写操作的上界（实施规格 §4 P3 的默认取值）。
const DefaultWriteTimeout = 5 * time.Second

// writeDeadlineSetter 是「这个写句柄能给写操作定上界」的能力。
//
// 两个平台都满足：Windows 的命名管道句柄由 `os.NewFile` 交给运行时轮询器（overlapped
// 句柄走 IOCP），`*os.File` 因此支持 `SetWriteDeadline`；Unix 的域套接字是
// `net.UnixConn`，本来就有截止时间。没有这个能力的写侧（普通文件、被换掉的
// 假连接）**不假装有上界**：装配时记一行日志，写行为保持原样。
type writeDeadlineSetter interface {
	SetWriteDeadline(t time.Time) error
}

// boundedWriter 给每一次底层 Write 套一个上界（连接写超时的唯一落点）。
//
// 上界是**每次底层写**而不是每帧：一帧可能被 bufio 拆成多次写（大 payload 超过
// 4KB 缓冲时会先刷缓冲再整块写），逐次设界保证任何一次都能被打断；
// 代价是极端碎片化的写总耗时可能超过一个上界——这是有意的取舍，
// 判据要的是"不会永远阻塞"，不是"精确 5s 一刀"。
type boundedWriter struct {
	writer  io.Writer
	timeout time.Duration
	setter  writeDeadlineSetter
	// onUnsupported 只在"句柄声称支持但设界失败"时叫一次（例如句柄刚被关掉）。
	once          sync.Once
	onUnsupported func(error)
}

// newBoundedWriter 包一层写超时；timeout <= 0 或写侧不支持时原样返回。
func newBoundedWriter(w io.Writer, timeout time.Duration, onUnsupported func(error)) io.Writer {
	setter, ok := w.(writeDeadlineSetter)
	if !ok || timeout <= 0 {
		return w
	}
	return &boundedWriter{writer: w, timeout: timeout, setter: setter, onUnsupported: onUnsupported}
}

func (b *boundedWriter) Write(p []byte) (int, error) {
	if err := b.setter.SetWriteDeadline(time.Now().Add(b.timeout)); err != nil {
		// 设不上界：不拦写（拦下来等于把连接判死），但把"这条写没有上界"说出来。
		b.once.Do(func() {
			if b.onUnsupported != nil {
				b.onUnsupported(err)
			}
		})
		return b.writer.Write(p)
	}
	n, err := b.writer.Write(p)
	// 写完清界：上界只对这一次写有效，不能让它变成"连接级"的偶发失败源。
	_ = b.setter.SetWriteDeadline(time.Time{})
	return n, err
}

// SupportsWriteDeadline 报告这个写侧能不能定写上界（装配期诊断用）。
func SupportsWriteDeadline(w io.Writer) bool {
	_, ok := w.(writeDeadlineSetter)
	return ok
}

// isWriteTimeout 判断写失败是不是**超时**（对端不读），而不是连接坏了。
//
// 两种判据都要：`os.ErrDeadlineExceeded`（Go 的截止时间语义）与 `Timeout() bool`
// （net 风格的临时错误）。**不能**把"连接被关掉/管道断了"算成超时：
// 那是 Shutdown 与断线的正常路径，记成"驱动不读"会诬告驱动。
func isWriteTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) {
		return timeout.Timeout()
	}
	return false
}

// PushWriteFailure 是一次「写帧超时」的实证（对端不读的现场记录）。
//
// 为什么要有这个结构而不是只写日志：判据要的是可核对的数字（谁、哪一帧、等了多久），
// 日志是给人看的，记录是给测试与运维读面看的。两者都不许省。
type PushWriteFailure struct {
	// ObserverID 是被判定为"不读"的观察者。
	ObserverID string
	// Method 是没能送达的那一帧的方法名（event / gap / replay / synced）。
	Method string
	// SessionID / Seq 是那一帧指向的会话与游标（gap 取被丢弃区间的末端）。
	SessionID string
	Seq       uint64
	// Timeout 是本连接配置的写上界，Elapsed 是这一帧实际耗掉的时间。
	Timeout time.Duration
	Elapsed time.Duration
	At      time.Time
}

// recordPushWriteFailure 追加一条写超时记录。
func (s *Server) recordPushWriteFailure(failure PushWriteFailure) {
	if s == nil {
		return
	}
	s.pushFailMu.Lock()
	s.pushFailures = append(s.pushFailures, failure)
	s.pushFailMu.Unlock()
}

// PushWriteFailures 返回写超时记录的副本（测试与运维读面）。
func (s *Server) PushWriteFailures() []PushWriteFailure {
	if s == nil {
		return nil
	}
	s.pushFailMu.Lock()
	defer s.pushFailMu.Unlock()
	out := make([]PushWriteFailure, len(s.pushFailures))
	copy(out, s.pushFailures)
	return out
}

// notePushWriteTimeout 记一笔写超时并打日志——**不得静默吞掉**。
//
// 两条日志分开写：丢的是 gap 帧（本来就只剩这一条"我丢了什么"的消息）与丢的是
// 普通事件，运维要能一眼分开。两条都写清"下一步怎么办"，因为驱动的恢复动作
// （带 from_cursor 重注册）是这里唯一能给的补救。
func (s *Server) notePushWriteTimeout(observerID string, frame apphub.PushFrame, elapsed time.Duration, cause error) {
	sessionID, seq := frameCursor(frame)
	timeout := s.opts.WriteTimeout
	s.recordPushWriteFailure(PushWriteFailure{
		ObserverID: observerID,
		Method:     frame.Method,
		SessionID:  sessionID,
		Seq:        seq,
		Timeout:    timeout,
		Elapsed:    elapsed,
		At:         s.opts.Now().UTC(),
	})
	if frame.Method == contracthub.MethodGap {
		s.logf("push: observer=%s 写 gap 超时（session=%s 丢到 seq=%d，耗时 %s 上界 %s: %v）"+
			"——这条 gap 帧没能送达，该观察者按「不读」断连；驱动带 from_cursor 重注册后由 replay 补齐",
			observerID, sessionID, seq, elapsed.Round(time.Millisecond), timeout, cause)
		return
	}
	s.logf("push: observer=%s 写 %s 超时（session=%s seq=%d，耗时 %s 上界 %s: %v）"+
		"——对端不读，这一帧未送达，按 queue_full 记一笔并断连；驱动带 from_cursor 重注册后由 replay 补齐",
		observerID, frame.Method, sessionID, seq, elapsed.Round(time.Millisecond), timeout, cause)
}

// frameCursor 从推送帧里取出 (session_id, seq) 供记录与日志使用。
//
// 取不到（synced 是整表、不指向单条事件）就留空：记录宁可少一节，
// 也不许填一个猜出来的值。
func frameCursor(frame apphub.PushFrame) (string, uint64) {
	switch params := frame.Params.(type) {
	case apphub.EventParams:
		return params.SessionID, params.Seq
	case apphub.GapParams:
		return params.SessionID, params.ToSeq
	case apphub.ReplayParams:
		return params.SessionID, params.ToSeq
	}
	return "", 0
}
