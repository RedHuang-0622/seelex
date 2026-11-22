package sessiondapp

// permission_legacy_test.go —— 权限 v2 S5：旧配置键的"忽略 + 告警一条"口径。
//
// 告警本身是启动日志（SetupPermissionGate 里 log.Printf）；这里钉住**检出判据**
// 与**合并语义**，避免把"告警"写成只在一台机器上偶发的东西：
//   - 四个旧键任一个非空 → 检出（顺序稳定，便于日志可读）；
//   - 空配置 → 不告警（新用户不该看到迁移噪音）；
//   - MergePermissionConfig 只合并 Mode（旧键即使有值也不进入装配结果）。

import (
	"reflect"
	"testing"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
)

func TestIgnoredLegacyKeys(t *testing.T) {
	cases := []struct {
		name   string
		config toolspermission.PermissionConfig
		want   []string
	}{
		{name: "空配置不告警", config: toolspermission.PermissionConfig{}},
		{
			name: "四个旧键全部检出且顺序稳定",
			config: toolspermission.PermissionConfig{
				Rules:      []toolspermission.PermissionRule{{ToolName: "read_file", Action: toolspermission.ActionAllow}},
				Groups:     []toolspermission.PermissionGroup{{Name: "ro"}},
				Subjects:   map[toolspermission.Subject]toolspermission.SubjectGrant{"emp_x": {}},
				MissingBit: toolspermission.ActionAsk,
			},
			want: []string{"rules", "groups", "subjects", "missing_bit"},
		},
		{
			name:   "只写 mode 不告警",
			config: toolspermission.PermissionConfig{Mode: toolspermission.ModeFullAccess},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := ignoredLegacyKeys(test.config); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("ignoredLegacyKeys = %v, want %v", got, test.want)
			}
		})
	}
}

func TestMergePermissionConfigOnlyTakesMode(t *testing.T) {
	base := toolspermission.PermissionConfig{}
	override := toolspermission.PermissionConfig{
		Mode:       toolspermission.ModeFullAccess,
		Rules:      []toolspermission.PermissionRule{{ToolName: "bash", Action: toolspermission.ActionDeny}},
		Groups:     []toolspermission.PermissionGroup{{Name: "bash"}},
		MissingBit: toolspermission.ActionDeny,
	}
	merged := MergePermissionConfig(base, override)
	if merged.Mode != toolspermission.ModeFullAccess {
		t.Fatalf("Mode = %q, want full_access", merged.Mode)
	}
	if len(merged.Rules) != 0 || len(merged.Groups) != 0 || merged.MissingBit != "" {
		t.Fatalf("旧键不得进入装配结果：%+v", merged)
	}
}
