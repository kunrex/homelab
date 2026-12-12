package main

import (
	"log"
	"net/http"

	"github.com/kunrex/homelab/agents/src/env"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routes"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	config, err := env.Load()
	if err != nil {
		return err
	}

	pool, err := persistance.Init(config.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	return http.ListenAndServe(":8080", routes.New(persistance.NewDeviceStore(pool), runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), config.AdminToken))
}
