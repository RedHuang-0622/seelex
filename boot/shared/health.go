package shared

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// Health 是一个 infra 二进制的自检读数。
//
// 三条口径（见 docs/arch/infra-binaries-and-entries.md §2 铁律 3）：
//   - 只描述**本进程**：不 ping 数据根、不连 hub、不依赖任何外部服务，所以它在
//     "别的部件全挂了"的时候仍然能返回；
//   - Status 是活体征（进程起来了、装配没崩），Ready 是"能接活了吗"——P0 的两个
//     产物 Status=ok 而 Ready=false，脚本据此区分"进程在但功能未接线"；
//   - 缺什么就写进 Notes，不假装成功。
type Health struct {
	Binary       string   `json:"binary"`
	Status       string   `json:"status"`
	Ready        bool     `json:"ready"`
	Version      string   `json:"version"`
	ProtoVersion int      `json:"proto_version"`
	PID          int      `json:"pid"`
	CheckedAt    string   `json:"checked_at"`
	Notes        []string `json:"notes,omitempty"`
}

// NewHealth 采集一次自检读数。notes 只写"还没接线/降级"的原因。
func NewHealth(binary, version string, ready bool, notes ...string) Health {
	status := "ok"
	if !ready {
		status = "degraded"
	}
	return Health{
		Binary:       binary,
		Status:       status,
		Ready:        ready,
		Version:      version,
		ProtoVersion: contracthub.ProtoVersion,
		PID:          os.Getpid(),
		CheckedAt:    time.Now().UTC().Format(time.RFC3339),
		Notes:        notes,
	}
}

// WriteJSON 把自检读数写成 JSON（缩进版，便于人读与脚本各取所需）。
func (h Health) WriteJSON(w io.Writer) error {
	if w == nil {
		w = os.Stdout
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(h)
}

// WriteVersion 打印 `--version` 的两行输出：
//
//	dev
//	proto vN
//
// 四个产物（seelex_tui / seelex_gui / seelex-hub / seelex-sessiond）的 `--version`
// 都走这一个 helper，所以四份输出逐字相同（P0 判据）：第一行是构建版本
// buildinfo.Version，第二行是本进程参与的协议版本。谁再自己拼一份格式，四产物
// 就会重新分裂成"只回答版本"和"连协议一起回答"两类——boot/version_surface_test.go
// 与 scripts/version-surface-check.sh 就是守这件事的两道闸。
//
// 第二行的唯一声明点是 contract/hub.ProtoVersion（D25）。
func WriteVersion(w io.Writer, version string) error {
	if w == nil {
		w = os.Stdout
	}
	_, err := fmt.Fprintf(w, "%s\nproto v%d\n", version, contracthub.ProtoVersion)
	return err
}
