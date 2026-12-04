package sessiondapp

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

func TestRunSessionAssemblyPluginSwitchCompletes(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join(testutil.RepoRoot(), "plugins"))
	assembly, err := RunSessionAssembly(filepath.Join(t.TempDir(), "sessions"), "sess-plugin-switch", "")
	if err != nil {
		t.Fatal(err)
	}
	defer assembly.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := appassembly.ComponentsFor(assembly.Application).Policy.Switch.SwitchPlugin(ctx, "impeccable"); err != nil {
		t.Fatalf("SwitchPlugin: %v", err)
	}
}
