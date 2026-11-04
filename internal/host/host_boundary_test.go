package host_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestHostAdapterPackagesDoNotImportRootHost(t *testing.T) {
	for _, pkg := range []string{
		"./conversationadapter",
		"./executionadapter",
		"./messageadapter",
		"./policyadapter",
		"./sessionadapter",
		"./workspaceadapter",
	} {
		out, err := exec.Command("go", "list", "-deps", pkg).CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pkg, err, out)
		}
		for _, dep := range strings.Split(string(out), "\n") {
			if dep == "github.com/RedHuang-0622/seelex/internal/host" {
				t.Fatalf("%s 反向依赖根 internal/host：消费者适配包不得 import 父门面", pkg)
			}
		}
	}
}
