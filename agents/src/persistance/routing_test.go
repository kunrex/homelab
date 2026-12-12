package persistance_test

import (
	"net/http"

	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routes"
	"github.com/kunrex/homelab/agents/src/routing"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

// newIntegrationRouter supplies the same concrete selector and hook as main.
func newIntegrationRouter(store *persistance.DeviceStore, hosts *runtime.HostRegistry, clients *runtime.ClientRegistry, sessions *runtime.SessionRegistry, agents *transports.AgentManager, frontends *transports.ClientManager, token string) http.Handler {
	if frontends == nil {
		frontends = transports.NewClientManager()
	}
	selector := routing.NewClientSelector(store, clients, frontends, &runtime.ClientDestinations{})
	frontends.SetChangeHandler(selector.LifecycleChanged)

	return routes.New(store, hosts, clients, sessions, agents, frontends, selector, token)
}
