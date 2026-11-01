package test

// store_lease_port_conformance_test.go —— 写权仲裁端口的**消费侧**编译期断言。
//
// 这条断言原先写在 `store/lease_epoch_test.go` 里（wi-p0-lease），
// 违反了 I6 的第二半（底座的测试文件也不许向上 import application/*）——
// 门禁红在 `TestStoreTestFilesImportNothingUpward`。
//
// 迁移口径与 M3-S4 处理 `router_storage_test.go` 时一致：**断言整条挪到消费侧**，
// 不在底座里给"测试可以向上"开口子。方向仍然是 store → application/hub 的
// 实现满足端口，只是判据由站在 application 一侧的包来主张，编译期照样先失败。
import (
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/store"
)

// store 侧实现满足 application/hub 的写权仲裁端口（wi-p0-lease）。
var _ apphub.LeaseArbiter = (*store.LeaseArbiter)(nil)
