//go:build gui

package supervisorapp

// gui_residency_policy_test.go —— W3 判据：`guiResidency` 的分流要按**错误类别**，
// 不是按"拨号成没成"。
//
// 两类事的处置完全不同（C10）：
//
//	甲 没有板（mono 形态）→ 正常，返回 nil，只在日志里说一句人话；
//	乙 有板但不可用（被抢占 / 协议不符 / 会话未注册）→ **关键失败**，返回 error，
//	   调用方据此拒绝启动并点名原因。
//
// 这条判据以前不存在：`guiResidency` 把两类都打成 stderr 然后返回 nil，于是"板在但不可用"
// 会被静默降级成 mono —— 界面继续跑，可它显示的一切都不是板上那个会话的。

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

func fakeDial(err error) dialDriverFunc {
	return func(context.Context, DriverDialOptions) (*hubclient.Client, error) {
		return nil, err
	}
}

func TestGUIResidencyTreatsMissingBoardAsNormal(t *testing.T) {
	cases := map[string]error{
		"没有 endpoint": ErrHubNotReady,
		"没有 hub 二进制":  ErrNoHubBinary,
		"拨号连不上":       errors.New("dial tcp: refused"),
	}
	for name, dialErr := range cases {
		var warn strings.Builder
		residency, closeResidency, err := guiResidency(fakeDial(dialErr), &warn)
		if err != nil {
			t.Fatalf("%s：mono 形态不该判关键失败，得到 %v", name, err)
		}
		if residency != nil || closeResidency != nil {
			t.Fatalf("%s：没有板时应返回空 residency", name)
		}
		if !strings.Contains(warn.String(), "没有可用的板") {
			t.Fatalf("%s：应当留下一句人话，实际日志 %q", name, warn.String())
		}
	}
}

func TestGUIResidencyRefusesStartupWhenBoardIsUnusable(t *testing.T) {
	cases := map[string]error{
		"板被抢占":   ErrHubContended,
		"协议版本不符": ErrHubIncompatible,
		"会话没注册":  ErrHostNotRegistered,
	}
	for name, dialErr := range cases {
		var warn strings.Builder
		residency, closeResidency, err := guiResidency(fakeDial(dialErr), &warn)
		if err == nil {
			t.Fatalf("%s：有板但不可用必须判关键失败（W3）", name)
		}
		if residency != nil || closeResidency != nil {
			t.Fatalf("%s：失败时不该交出 residency", name)
		}
		if !errors.Is(err, dialErr) {
			t.Fatalf("%s：错误链必须保留原始原因，得到 %v", name, err)
		}
	}
}

func TestGUIResidencyHandsOverResidency(t *testing.T) {
	client := &hubclient.Client{}
	dial := func(context.Context, DriverDialOptions) (*hubclient.Client, error) {
		return client, nil
	}
	residency, closeResidency, err := guiResidency(dial, io.Discard)
	if err != nil {
		t.Fatalf("成功拨号不该报错：%v", err)
	}
	if residency == nil || closeResidency == nil {
		t.Fatal("成功拨号必须交出 residency 与关闭函数")
	}
	// 故意不调 closeResidency()：零值 `hubclient.Client` 的 Link.Close 是 nil，
	// 调它只会测到"零值 client 不能关"，与这条判据无关。真正的关闭路径由
	// hubclient 自己的用例覆盖。
}
