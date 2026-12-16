package persistance_test

import (
	"net/http"

	"github.com/kunrex/homelab/agents/src/interactions"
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
	if agents == nil {
		agents = transports.NewAgentManager(sessions)
	}
	destinations := &runtime.ClientDestinations{}
	broker := interactions.New(sessions, agents, frontends, destinations)
	selector := routing.NewClientSelector(store, clients, frontends, destinations)
	frontends.SetChangeHandler(selector.LifecycleChanged)

	views := routing.NewSessionViews(sessions, hosts, destinations, frontends)
	agents.SetSessionChangeHandler(views.Publish)

	return routes.New(store, hosts, clients, sessions, agents, frontends, selector, token, broker, views)
}
