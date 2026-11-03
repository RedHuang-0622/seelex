package boot

// sessiond_inflight_retry_test.go —— 判据：**别人正开着标记文件**不能让它变成永久垃圾。
//
// 背景（实测）：`test/sessiond_host_test.go` 的时间线用例间歇红，根因是
//
//	[sessiond] in-flight 标记清理失败: remove ...s-p2-timeline.json:
//	The process cannot access the file because it is being used by another process.
//
// 也就是 Windows 的 ERROR_SHARING_VIOLATION：读侧（恢复方 / seelex-status / 观测轮询）
// 只要在该瞬间开着文件，`os.Remove` 就失败。失败后标记会留在原地，于是**下一次启动**
// 会把它当成"上一轮没跑完"，触发一次假恢复——这是产品问题，不是测试抖动。
//
// 所以这里的判据不是"测试变绿"，而是：占用解除后，删除**必须**成功。

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestInflightClearSurvivesConcurrentReader 断言：只要占用是**暂时的**，Clear 就必须成功。
func TestInflightClearSurvivesConcurrentReader(t *testing.T) {
	store := FileInflightStore{DataRoot: t.TempDir()}
	mark := InflightMark{SessionID: "s-retry", TurnID: "turn-1"}
	if err := store.RecordStart(context.Background(), mark); err != nil {
		t.Fatalf("RecordStart: %v", err)
	}

	path := InflightPath(store.DataRoot, mark.SessionID)
	holder, err := os.Open(path) // 模拟"别人正开着它"
	if err != nil {
		t.Fatalf("打开标记失败: %v", err)
	}
	// 100ms 后放掉占用：短于重试窗口（10 × 20ms = 200ms），长于单次尝试。
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = holder.Close()
	}()

	if err := store.Clear(context.Background(), mark.SessionID, mark.TurnID); err != nil {
		t.Fatalf("占用解除后 Clear 必须成功，得到 %v", err)
	}
	if _, exists, readErr := ReadInflight(store.DataRoot, mark.SessionID); readErr != nil {
		t.Fatalf("读标记失败: %v", readErr)
	} else if exists {
		t.Fatal("Clear 之后标记必须不存在")
	}
}

// TestInflightClearIsIdempotent 断言：标记本来就不在时 Clear 不算失败。
func TestInflightClearIsIdempotent(t *testing.T) {
	store := FileInflightStore{DataRoot: t.TempDir()}
	if err := store.Clear(context.Background(), "s-absent", "turn-x"); err != nil {
		t.Fatalf("缺文件时 Clear 必须成功（幂等），得到 %v", err)
	}
}

// TestFileBusyClassification 断言：只有"被占用"才重试，别的错误立刻上抛。
//
// 这一条是防"重试掩盖真问题"：把权限拒绝/磁盘满也当可重试，等于把故障藏 200ms 再报，
// 而更难查。
func TestFileBusyClassification(t *testing.T) {
	if !isFileBusy(syscall.Errno(32)) || !isFileBusy(syscall.Errno(33)) {
		t.Fatal("ERROR_SHARING_VIOLATION / ERROR_LOCK_VIOLATION 必须判为可重试（删除语义）")
	}
	if !isRenameBusy(syscall.Errno(5)) {
		t.Fatal("rename 覆盖被打开的目标返回 ERROR_ACCESS_DENIED，必须判为可重试（实测，见 TestRenameSurvivesConcurrentReader）")
	}
	if isFileBusy(syscall.Errno(5)) {
		t.Fatal("删除语义不该把 ACCESS_DENIED 当占用（避免把权限问题当竞争）")
	}
	if isFileBusy(errors.New("permission denied")) {
		t.Fatal("普通错误不得判为可重试（会掩盖真问题）")
	}
	if isFileBusy(nil) {
		t.Fatal("nil 不是占用")
	}
}

// TestRenameSurvivesConcurrentReader 断言：**有人正读着**目标文件时，原子替换必须最终成功。
//
// 这一条对应真实事故面：`hub.endpoint.json` 的发布就是 rename，而前端靠读它拨号——
// 读者越多越容易撞上共享冲突，失败直接表现成"hub 起来了但前端连不上"。
func TestRenameSurvivesConcurrentReader(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "hub.endpoint.json")
	if err := os.WriteFile(target, []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatalf("预置目标文件失败: %v", err)
	}
	holder, err := os.Open(target) // 模拟"前端正在读"
	if err != nil {
		t.Fatalf("打开目标文件失败: %v", err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = holder.Close()
	}()

	source := filepath.Join(dir, "hub.endpoint.json.tmp")
	if err := os.WriteFile(source, []byte(`{"new":true}`), 0o600); err != nil {
		t.Fatalf("写临时文件失败: %v", err)
	}
	if err := renameWithRetry(source, target); err != nil {
		t.Fatalf("占用解除后重试必须成功，得到 %v", err)
	}
	payload, readErr := os.ReadFile(target)
	if readErr != nil {
		t.Fatalf("读替换后的文件失败: %v", readErr)
	}
	if string(payload) != `{"new":true}` {
		t.Fatalf("替换后内容不符：%s", payload)
	}
}
