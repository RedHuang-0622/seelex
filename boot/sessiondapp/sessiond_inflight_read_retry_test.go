package sessiondapp

// sessiond_inflight_read_retry_test.go —— 判据：**读侧**撞上"文件正被写侧动"也不能红。
// 背景（实测，空载 `-count=20` 复现）：`test/sessiond_host_test.go:192` 的时间线用例间歇红，
// 报的是**读**标记而不是删标记：
//
//	in-flight 标记失败: open ...\sessiond\inflight\s-p2-timeline.json:
//	The process cannot access the file because it is being used by another process.
//
// 不对称点很清楚：写侧（RecordStart 的 rename / Clear 的 remove）早就走 fs_busy_retry.go 的
// 重试层，读侧（ReadInflight / Clear 里读旧标记）却是裸 os.ReadFile——一次 errno 32/33/5 就直接上抛。
// 所以这里的判据不是"测试变绿"，而是：占用是暂时的，读就必须成功（且拿到的内容完整）。
import (
	"context"
	"os"
	"testing"
	"time"
)

const (
	readRetrySessionID = "s-read-retry"
	readRetryTurnID    = "turn-read-retry"
)

// TestReadInflightSurvivesConcurrentWriter 断言：写侧不停 rename/remove 标记时，读必须一直成功。
// 现场是真的：一个 goroutine 反复 RecordStart(rename) + Clear(remove)，主 goroutine 反复 ReadInflight。
// 修复前每一次 errno 32/33/5 都会让它立刻红；修复后整段窗口内不得出现任何错误。
func TestReadInflightSurvivesConcurrentWriter(t *testing.T) {
	store := FileInflightStore{DataRoot: t.TempDir()}
	ctx := context.Background()
	mark := NewInflightMark(readRetrySessionID, readRetryTurnID, 1, 4242, time.Now())
	if err := store.RecordStart(ctx, mark); err != nil {
		t.Fatalf("RecordStart: %v", err)
	}

	stop := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			// 写侧两条路径都踩一遍：rename 覆盖（RecordStart）+ remove（Clear）。
			if err := store.RecordStart(ctx, mark); err != nil {
				t.Errorf("RecordStart 在占用解除后必须成功：%v", err)
				return
			}
			if err := store.Clear(ctx, readRetrySessionID, readRetryTurnID); err != nil {
				t.Errorf("Clear 在占用解除后必须成功：%v", err)
				return
			}
		}
	}()

	deadline := time.Now().Add(400 * time.Millisecond)
	reads := 0
	for time.Now().Before(deadline) {
		if _, _, err := ReadInflight(store.DataRoot, readRetrySessionID); err != nil {
			close(stop)
			<-writerDone
			t.Fatalf("读侧撞上临时占用时必须重试而不是上抛（第 %d 次读）：%v", reads+1, err)
		}
		reads++
	}
	close(stop)
	<-writerDone
	if reads == 0 {
		t.Fatal("这一条一次都没读，判据没跑起来")
	}
	t.Logf("并发读 %d 次，零错误", reads)
}

// TestReadInflightStillReportsAbsentAndCorrupt 是**不吞真问题**的一面：
// 重试只吸收"暂时被占"：文件不存在仍是 (zero,false,nil)，内容坏掉仍要上抛。
func TestReadInflightStillReportsAbsentAndCorrupt(t *testing.T) {
	dataRoot := t.TempDir()
	if _, exists, err := ReadInflight(dataRoot, "s-never-started"); err != nil || exists {
		t.Fatalf("文件不存在必须返回 (zero,false,nil)，得到 exists=%v err=%v", exists, err)
	}

	store := FileInflightStore{DataRoot: dataRoot}
	mark := InflightMark{SessionID: "s-corrupt", TurnID: "turn-corrupt"}
	if err := store.RecordStart(context.Background(), mark); err != nil {
		t.Fatalf("RecordStart: %v", err)
	}
	if err := os.WriteFile(InflightPath(dataRoot, mark.SessionID), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("写入坏标记失败：%v", err)
	}
	if _, _, err := ReadInflight(dataRoot, mark.SessionID); err == nil {
		t.Fatal("标记内容坏掉时必须上抛，不得当成「没有标记」")
	}
}
