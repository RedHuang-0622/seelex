package hubwire_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestHubwireDependencyBoundary(t *testing.T) {
	const (
		pkg    = "github.com/RedHuang-0622/seelex/internal/hubwire"
		prefix = "github.com/RedHuang-0622/seelex/"
	)
	out, err := exec.Command("go", "list", "-deps", pkg).CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps %s: %v\n%s", pkg, err, out)
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.HasPrefix(dep, prefix) && dep != pkg {
			t.Fatalf("hubwire 不得依赖 Seelex 其它包，发现 %s", dep)
		}
	}
}
