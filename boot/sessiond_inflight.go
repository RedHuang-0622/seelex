package boot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// 本文件是 in-flight 回合标记的落点（供 wi-p2-recover 用）。
//
// 为什么需要它：宿主被 kill -9 时内存里的"正在跑第几轮"随进程消失，
// 恢复方只能看到最后一条 completed——那会把半截输出当成完整回合。标记落盘后，
// 恢复方看到"标记还在 ⇒ 这一轮要么续跑要么标 interrupted"，不用猜。
//
// 落点选 `<dataRoot>/sessiond/inflight/<sessionID>.json`：它是**进程级运行现场**，
// 不是会话内容（会话内容仍在 store 的会话目录里），所以不塞进会话目录。

// InflightDirName 是标记目录名（相对数据根）。
const InflightDirName = "sessiond"

// FileInflightStore 是 InflightStore 的文件实现（原子写：tmp + rename）。
type FileInflightStore struct {
	// DataRoot 是数据根（`<store-path>` 的父目录）。
	DataRoot string
}

// InflightPath 返回某会话的标记路径（恢复方与测试共用同一处算法）。
func InflightPath(dataRoot, sessionID string) string {
	safe := strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		return r
	}, sessionID)
	return filepath.Join(dataRoot, InflightDirName, "inflight", safe+".json")
}

// RecordStart 实现 InflightStore：先落标记，再跑回合。
func (s FileInflightStore) RecordStart(_ context.Context, mark InflightMark) error {
	if strings.TrimSpace(s.DataRoot) == "" {
		return fmt.Errorf("boot: in-flight 标记缺少数据根")
	}
	path := InflightPath(s.DataRoot, mark.SessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	payload, err := json.Marshal(mark)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	return renameInflight(tmp, path)
}

// inflightRetryAttempts / inflightRetryDelay 是 in-flight 标记读写的**重试窗口**。
//
// 为什么需要：Windows 上只要有别人正打开着这个文件，`os.Remove` 与 `os.Rename` 就会直接
// 失败（ERROR_SHARING_VIOLATION / ERROR_LOCK_VIOLATION），而打开它的可能正是恢复方、
// `seelex-status` 这类只读工具，或并发轮询的观测代码。残留一条 in-flight 标记的后果不是
// "少一个文件"：下一次启动会把它当成"上一轮没跑完"，触发一次**假恢复**。
//
// 所以重试不是"让测试好看"，而是保证**读侧的任何一次并发**都不能把标记变成永久垃圾。
const (
	inflightRetryAttempts = 10
	inflightRetryDelay    = 20 * time.Millisecond
)

// inflightBusyErrnos 是"文件被别人占着"在 Windows 上的两个 errno。
//
// 只在这两个值上重试：把权限拒绝、磁盘满也一起重试，会把真问题藏起来——那正是
// "看起来好了"的典型来源。
var inflightBusyErrnos = []syscall.Errno{
	32, // ERROR_SHARING_VIOLATION
	33, // ERROR_LOCK_VIOLATION
}

// isInflightBusy 判断错误是不是"暂时被别人占用"。
func isInflightBusy(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	for _, busy := range inflightBusyErrnos {
		if errno == busy {
			return true
		}
	}
	return false
}

// retryInflight 只在"暂时被占用"上重试，其它错误立刻上抛（不吞）。
func retryInflight(operation func() error) error {
	var err error
	for attempt := 0; attempt < inflightRetryAttempts; attempt++ {
		err = operation()
		if err == nil || !isInflightBusy(err) {
			return err
		}
		time.Sleep(inflightRetryDelay)
	}
	return err
}

// removeInflight 删标记，占用时重试；文件本来就不在也算成功（幂等）。
func removeInflight(path string) error {
	return retryInflight(func() error {
		err := os.Remove(path)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		return err
	})
}

// renameInflight 落标记，占用时重试。
func renameInflight(from, to string) error {
	return retryInflight(func() error { return os.Rename(from, to) })
}

// Clear 实现 InflightStore：回合终止事件落盘后删标记（删不掉不算致命）。
func (s FileInflightStore) Clear(_ context.Context, sessionID, turnID string) error {
	path := InflightPath(s.DataRoot, sessionID)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var mark InflightMark
	if err := json.Unmarshal(data, &mark); err != nil {
		// 标记坏了也删掉：留着一条读不出来的标记只会让恢复方卡住。
		return removeInflight(path)
	}
	if mark.TurnID != "" && turnID != "" && mark.TurnID != turnID {
		// 标记属于另一轮（已经被更新的回合覆盖）：不要删别人的。
		return nil
	}
	return removeInflight(path)
}

// ReadInflight 读某会话的标记（恢复方与测试用；不存在返回 (zero,false,nil)）。
func ReadInflight(dataRoot, sessionID string) (InflightMark, bool, error) {
	data, err := os.ReadFile(InflightPath(dataRoot, sessionID))
	if err != nil {
		if os.IsNotExist(err) {
			return InflightMark{}, false, nil
		}
		return InflightMark{}, false, err
	}
	var mark InflightMark
	if err := json.Unmarshal(data, &mark); err != nil {
		return InflightMark{}, false, err
	}
	return mark, true, nil
}

// NewInflightMark 是标记构造的单一入口（时间戳来源统一）。
func NewInflightMark(sessionID, turnID string, epoch uint64, pid int, startedAt time.Time) InflightMark {
	return InflightMark{
		SessionID: sessionID, TurnID: turnID, Epoch: epoch,
		PID: pid, StartedAt: startedAt.UTC(), At: time.Now().UTC(),
	}
}
