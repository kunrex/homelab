package main

import (
	"errors"
	"log"
	"net/http"
	"os"

	"github.com/kunrex/homelab/agents/src/env"
	"github.com/kunrex/homelab/agents/src/interactions"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routes"
	"github.com/kunrex/homelab/agents/src/routing"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	if len(args) != 1 || (args[0] != "setup" && args[0] != "run") {
		return errors.New("usage: agents <setup|run>")
	}
	config, err := env.Load()
	if err != nil {
		return err
	}

	pool, err := persistance.Init(config.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if args[0] == "setup" {
		return persistance.Setup(pool)
	}

	hosts := runtime.NewHostRegistry()
	sessions := runtime.NewSessionRegistry()
	agents := transports.NewAgentManager(sessions)
	defer agents.Close()
	frontends := transports.NewClientManager()
	defer frontends.Close()

	store := persistance.NewDeviceStore(pool)
	clients := runtime.NewClientRegistry()
	destinations := &runtime.ClientDestinations{}
	selector := routing.NewClientSelector(store, clients, frontends, destinations)
	frontends.SetChangeHandler(selector.LifecycleChanged)

	broker := interactions.New(sessions, agents, frontends, destinations)
	views := routing.NewSessionViews(sessions, hosts, destinations, frontends)
	selector.SetObserversAddedHandler(views.Publish)
	agents.SetSessionChangeHandler(views.Publish)

	return http.ListenAndServe(":8080", routes.New(store, hosts, clients, sessions, agents, frontends, selector, config.AdminToken, broker, views))
}
