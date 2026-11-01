package boot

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
	ProtoVersion string   `json:"proto_version"`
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

// WriteTo 把自检读数写成 JSON（缩进版，便于人读与脚本各取所需）。
func (h Health) WriteTo(w io.Writer) error {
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
//	proto v1
//
// 第一行与 seelex_tui / seelex_gui 的 `--version`（只打印 buildinfo.Version）逐字
// 相同，因此四个产物的构建版本可以用 head -1 直接比对；第二行是本进程参与的协议
// 版本，四个产物同源于 contract/hub.ProtoVersion（D25），不一致就是构建事故。
func WriteVersion(w io.Writer, version string) error {
	if w == nil {
		w = os.Stdout
	}
	_, err := fmt.Fprintf(w, "%s\nproto %s\n", version, contracthub.ProtoVersion)
	return err
}
