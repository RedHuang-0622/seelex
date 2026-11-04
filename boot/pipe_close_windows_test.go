//go:build windows

package boot

// pipe_close_windows_test.go —— "关一条板连接不许等对端说话"的机器判据。
//
// 现场（整包 `go test ./test/ -count=1` 挂到 9 分 56 秒，goroutine 转储为证）：
// 宿主 drain 走完 deregister 之后立刻 Close，而读循环恰好在这一刻重新挂上下一次
// ReadFrame。`internal/poll.FD.Close` 的取消落空 → 它等一个永远不会结束的 ReadFile
// → 板侧也在同一连接上等它的下一帧 → 三方互等。
//
// 这条用例把那个"刚刚好"变成可重复的：每轮都是"读刚发起就关"，抖动 0~200µs
// 改变两者的先后。判据只认一件事：closePipeConn 必须回来，不许挂住。
// （修复前实测 150 轮里 27~38 轮挂住；修复后 0 轮——见 pipe_close_windows.go 的注释。）

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
)

// closePipeConnBudget 是单轮允许的关闭耗时上限。
//
// 它比产品里的 pipeCloseBudget（2s）紧得多：正常情况下关闭是一次系统调用（微秒级），
// 这里只放行"重试取消把落空补上"的那几毫秒，挂在 ReadFile 上的那种（秒级到永久）
// 一定会越线。
const closePipeConnBudget = 500 * time.Millisecond

func TestClosePipeConnDoesNotWaitForASilentPeer(t *testing.T) {
	const rounds = 30
	for round := 0; round < rounds; round++ {
		pipePath := fmt.Sprintf(`\\.\pipe\seelex-test-close-%d-%d-%d`,
			os.Getpid(), round, time.Now().UnixNano())
		listener, err := hubsrv.Listen(pipePath)
		if err != nil {
			t.Fatalf("第 %d 轮：Listen(%s): %v", round, pipePath, err)
		}

		// 板侧：接上之后**只读不说话**（空闲板的形状）。
		boardDone := make(chan struct{})
		go func() {
			defer close(boardDone)
			accepted, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			_, _ = contracthub.NewFrameReader(accepted).ReadFrame()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		conn, dialErr := hubwire.Dial(ctx, pipePath, 5*time.Second)
		cancel()
		if dialErr != nil {
			_ = listener.Close()
			t.Fatalf("第 %d 轮：Dial(%s): %v", round, pipePath, dialErr)
		}
		handle := hubwire.PipeHandleOf(conn)
		if handle == 0 {
			_ = conn.Close()
			_ = listener.Close()
			t.Fatalf("第 %d 轮：拿不到管道句柄，判据无从证起", round)
		}
		readSide, _, writeExtra, splitErr := hubwire.SplitDuplex(conn)
		if splitErr != nil {
			_ = conn.Close()
			_ = listener.Close()
			t.Fatalf("第 %d 轮：SplitDuplex: %v", round, splitErr)
		}

		// 宿主侧：读刚挂上去就关（drain 之后那一刻的复刻）。
		go func() { _, _ = contracthub.NewFrameReader(readSide).ReadFrame() }()
		time.Sleep(time.Duration(rand.Intn(200)) * time.Microsecond)

		start := time.Now()
		if writeExtra != nil {
			_ = writeExtra.Close()
		}
		hubwire.CloseConnection(conn, handle, t.Logf)
		elapsed := time.Since(start)
		_ = listener.Close()
		if elapsed > closePipeConnBudget {
			t.Fatalf("第 %d 轮：关闭耗时 %s（上限 %s）——"+
				"取消落空时 Close 在等一个永远不会结束的 ReadFile，整包会因此挂住",
				round, elapsed, closePipeConnBudget)
		}
		<-boardDone
	}
}
