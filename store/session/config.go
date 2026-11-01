package session

// config.go — 打开会话存储的输入形状（`Config` + `Normalize`）。
//
// 落点（P6 `wi-p6-store-root-shrink`）：原本在根包 `store/sessionstore.go`。
// 它是"会话存储怎么开"的输入，不含任何存储引擎内部（没有引擎字段、没有锁），
// 因此随写权边界（`WriteScope`）一起归位会话域包；根包的 `store.Open` 收这个类型，
// 组合根（`boot/*`）与索引重建（`store/scan`）也直接用它求落点，不必再 import 根包。

import (
	"path/filepath"
	"strings"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// Config 是打开会话存储所需的全部输入：落点 + §11 参数覆盖。
// 没有「后端选择」字段——jsonl + json 是唯一形态，落点之外无第二份判据。
type Config struct {
	Path string `json:"path,omitempty"`
	// SessionStorage 是 §11 存储运行参数覆盖（零值 = 用默认/limits 层）。
	SessionStorage storeroot.Settings `json:"session_storage,omitempty"`
	// WriteScope 是本进程的写权边界（D11，见 writescope.go）：nil = 全权
	// （hub / 单进程主程序）；非 nil = 只许写它承载的那一个会话。不进配置文件的
	// JSON——它是进程身份，不是可持久化参数（写进配置就会变成"谁都能自称 hub"）。
	WriteScope *WriteScope `json:"-"`
}

// Normalize 补齐默认落点并解析/校验参数覆盖链（默认值 ← limits ← 本配置）。
//
// 唯一的落点口径：`<defaultPath>/sessions-json`。任何第二处拼接（索引重建、
// epoch 行、事件库）都必须走这里，否则就会造出一个"看起来对"的第二个数据根。
func (config Config) Normalize(defaultPath string) (Config, error) {
	if strings.TrimSpace(config.Path) == "" {
		config.Path = filepath.Join(defaultPath, "sessions-json")
	}
	// 覆盖链的最后一层：默认值 ← limits（由 NewRouter 注入）← 本配置。
	config.SessionStorage = storeroot.ResolveSettings(config.SessionStorage)
	if err := storeroot.ValidateSettings(config.SessionStorage); err != nil {
		return Config{}, err
	}
	return config, nil
}
