package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

// role_invocations_test.go —— 调用面裁剪与 NotProvided 语义（E5）。
//
// 用**合成表**验证机制本身（真实三张表在 M1 都声明全集，不裁任何方法）：
// 表里没登记的方法被调用时必须显式失败，不许静默成功。

func TestApplyRoleInvokeTableKeepsProvidedMethods(t *testing.T) {
	handlers := map[string]InvokeHandler{
		"a.method": func(context.Context, json.RawMessage) (any, error) { return "ok", nil },
	}
	table := shared.RoleAssembly{Methods: []string{"a.method"}}
	out := applyRoleInvokeTable(handlers, table)
	got, err := out["a.method"](context.Background(), nil)
	if err != nil || got != "ok" {
		t.Fatalf("表里登记的方法必须原样可用：got=%v err=%v", got, err)
	}
	if len(out) != len(handlers) {
		t.Fatalf("裁剪只许替换 handler，不许增删方法键：want %d got %d", len(handlers), len(out))
	}
}

func TestTrimmedInvocationFailsExplicitly(t *testing.T) {
	handlers := map[string]InvokeHandler{
		"kept.method":    func(context.Context, json.RawMessage) (any, error) { return "ok", nil },
		"trimmed.method": func(context.Context, json.RawMessage) (any, error) { return "不该被调用", nil },
	}
	table := shared.RoleAssembly{Methods: []string{"kept.method"}}
	out := applyRoleInvokeTable(handlers, table)
	if _, err := out["trimmed.method"](context.Background(), json.RawMessage("{}")); err == nil {
		t.Fatalf("被裁方法必须显式失败，不许静默成功")
	} else if !errors.Is(err, ErrCapabilityNotProvided) {
		t.Fatalf("被裁方法的错误必须可判据（ErrCapabilityNotProvided）：%v", err)
	}
	if _, err := out["kept.method"](context.Background(), nil); err != nil {
		t.Fatalf("登记的方法不该受影响：%v", err)
	}
}

func TestApplyRoleInvokeTableKeepsNilRegistry(t *testing.T) {
	if out := applyRoleInvokeTable(nil, shared.RoleAssembly{Methods: []string{"a.method"}}); out != nil {
		t.Fatalf("nil 注册表必须保持 nil（宿主按 METHOD_NOT_IMPLEMENTED 报）：got %v", out)
	}
}
