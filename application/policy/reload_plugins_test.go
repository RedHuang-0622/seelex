package policy_test

import (
	"context"
	"errors"
	"testing"

	policy "github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/application/session/viewstate"
)

// TestReloadPluginsRescansAndRepublishes 钉住刷新键的**应用层判据**：
//  1. 重扫走宿主给的端口（本层不自己读盘）；
//  2. 重扫成功后必须重取并提交一次运行态投影（否则界面看到的还是旧插件清单）；
//  3. 重扫失败必须原样返回、且**不提交**投影（不许把失败画成"刷新过了"）。
func TestReloadPluginsRescansAndRepublishes(t *testing.T) {
	var reloaded, collected, committed int
	app := policy.NewSwitch(policy.SwitchDeps{
		ReloadPlugins: func(context.Context) error {
			reloaded++
			return nil
		},
		CollectProjection: func(context.Context) view_state.RuntimeStateProjection {
			collected++
			return view_state.RuntimeStateProjection{}
		},
		CommitProjection: func(context.Context, view_state.RuntimeStateProjection) {
			committed++
		},
	})
	if err := app.ReloadPlugins(context.Background()); err != nil {
		t.Fatalf("ReloadPlugins: %v", err)
	}
	if reloaded != 1 || collected != 1 || committed != 1 {
		t.Fatalf("reload/collect/commit = %d/%d/%d，want 1/1/1", reloaded, collected, committed)
	}
}

func TestReloadPluginsReportsFailureWithoutRepublishing(t *testing.T) {
	var committed int
	failure := errors.New("plugins_reload: loader is not configured")
	app := policy.NewSwitch(policy.SwitchDeps{
		ReloadPlugins: func(context.Context) error { return failure },
		CollectProjection: func(context.Context) view_state.RuntimeStateProjection {
			t.Fatal("失败时不许再取投影")
			return view_state.RuntimeStateProjection{}
		},
		CommitProjection: func(context.Context, view_state.RuntimeStateProjection) { committed++ },
	})
	err := app.ReloadPlugins(context.Background())
	if !errors.Is(err, failure) {
		t.Fatalf("err = %v，必须包住宿主错误（%v）", err, failure)
	}
	if committed != 0 {
		t.Fatalf("失败时提交了 %d 次投影，want 0", committed)
	}
}

func TestReloadPluginsWithoutPortIsAnHonestError(t *testing.T) {
	app := policy.NewSwitch(policy.SwitchDeps{})
	if err := app.ReloadPlugins(context.Background()); err == nil {
		t.Fatal("宿主没提供重扫端口时必须报错，而不是假装刷新成功")
	}
}
