package routes

import (
	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/controllers"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// RegisterHost registers trusted-deployment enrollment and authenticated activity reporting.
func RegisterHost(mux chi.Router, store *persistance.DeviceStore, hosts *runtime.HostRegistry) {
	controller := controllers.NewHostController(store, hosts)
	mux.Post("/hosts/register", controller.RegisterHost)
	mux.Post("/hosts/activity", controller.ReportActivity)
}
