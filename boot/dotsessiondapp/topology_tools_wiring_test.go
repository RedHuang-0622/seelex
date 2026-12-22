package dotsessiondapp

import (
	"context"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestDotTopologyToolsSurviveStewardWhitelist(t *testing.T) {
	registered := map[string]bool{}
	stubReg := dotToolRegisterFunc(func(name, _ string, _ map[string]interface{}, _ func(context.Context, string) (string, error)) {
		registered[name] = true
	})
	tr := apphub.NewTopologyRouter(apphub.TopologyRouterOptions{})
	lr := apphub.NewTopologyLogReader(tr.CanRead, nil)
	registerDotTopologyTools(stubReg, tr, lr, func(context.Context) dto.TopologyNode {
		return dto.TopologyNode{ID: "s-dot-1", Kind: dto.NodeDot}
	})

	wl := sessiondapp.DotStewardToolWhitelist()
	for _, name := range []string{"domain_swarm", "topology_send", "topology_broadcast", "read_topology_log"} {
		if !registered[name] {
			t.Fatalf("dot topology tool %q not registered", name)
		}
		if _, ok := wl[name]; !ok {
			t.Fatalf("dot topology tool %q stripped by steward whitelist", name)
		}
	}
}

type dotToolRegisterFunc func(name, description string, inputSchema map[string]interface{}, handler func(context.Context, string) (string, error))

func (f dotToolRegisterFunc) RegisterTool(name, description string, inputSchema map[string]interface{}, handler func(context.Context, string) (string, error)) {
	f(name, description, inputSchema, handler)
}
