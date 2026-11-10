package localhub

import "errors"

// ErrHubAlreadyRunning 是「本机已经有一个 hub」的显式判据。
//
// 第二个 hub 必须**立刻失败**而不是抢锁等待：它一旦启动就会覆盖
// hub.endpoint.json，把已经连着的驱动指向一根没人听的管道。
var ErrHubAlreadyRunning = errors.New("boot: 本机已有另一个 hub 在运行")

// InstanceLock 是 hub 的单实例锁句柄（平台机制见 lock_windows.go / lock_unix.go）。
type InstanceLock = instanceLock

// AcquireInstanceLock 获取单实例锁；锁被持有时返回 ErrHubAlreadyRunning。
func AcquireInstanceLock(stateDir, installID string) (*InstanceLock, error) {
	return acquireInstanceLock(stateDir, installID)
}
