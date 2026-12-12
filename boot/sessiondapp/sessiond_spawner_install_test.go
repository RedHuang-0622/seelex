package sessiondapp

import (
	"bytes"
	"os"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/workunit"
)

type fakeSpawnerInstall struct {
	installed workunit.SubsessionSpawner
}

func (f *fakeSpawnerInstall) SetSubsessionSpawner(spawner workunit.SubsessionSpawner) {
	f.installed = spawner
}

func TestSubsessionSubagentAcceptsPlugins(t *testing.T) {
	var out, errOut bytes.Buffer
	app, err := RunSessiond(SessiondOptions{
		Version:    "test",
		Role:       SessiondRoleSubsession,
		Kind:       SessiondKindSubagent,
		ParentUPID: "upid-parent-1",
		RoleName:   "backend-coding",
		Plugins:    []string{"default"},
		Out:        &out,
		ErrOut:     &errOut,
	})
	if err != nil {
		t.Fatalf("RunSessiond(--kind=subagent --plugin=default) failed: %v", err)
	}
	if app.wiring.IsZero() {
		t.Fatalf("expected non-zero wiring for --kind=subagent with --plugin")
	}
	if len(app.wiring.Plugins) != 1 || app.wiring.Plugins[0] != "default" {
		t.Fatalf("got wiring.Plugins = %v, want [default]", app.wiring.Plugins)
	}
}

func TestSpawnerIsMandatory(t *testing.T) {
	t.Setenv(subsessionProcessEnv, "0")
	t.Setenv("SEELEX_SESSIOND_BIN", os.Args[0])
	var out, errOut bytes.Buffer
	app := &SessiondApp{
		opts: SessiondOptions{
			Version: "test",
			// B9：session 角色不再装本地派生器（派活走 session_spawn → hub）。强制
			// 跨进程的判据只对仍装派生器的 subsession 角色成立（B10 整批删除）。
			Role:   SessiondRoleSubsession,
			Out:    &out,
			ErrOut: &errOut,
		},
	}
	install := &fakeSpawnerInstall{}
	spawner := app.attachSubsessionSpawner(install, nil)
	if spawner == nil || install.installed == nil {
		t.Fatalf("expected mandatory SubsessionSpawner even when %s=0; spawner=%v installed=%v err=%q",
			subsessionProcessEnv, spawner, install.installed, errOut.String())
	}
}
