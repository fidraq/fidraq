package server

import (
	"net/http"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/fidraq/fidraq/khazina/internal/transport/checkout"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	"github.com/fidraq/fidraq/khazina/internal/transport/gatewayapi"
	fidraqmiddleware "github.com/fidraq/fidraq/khazina/internal/transport/middleware"
	"github.com/fidraq/fidraq/khazina/internal/transport/paymentsapi"
)

const dashboardAPIPath = "/api"

func BuildRouter(deps *dependencies) *chi.Mux {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(fidraqmiddleware.ClientIP(deps.trustedProxies))
	r.Use(middleware.Recoverer)
	r.Use(fidraqmiddleware.ZeroLogger)
	r.Use(fidraqmiddleware.Language)
	r.Use(withAlerts(deps.alerts))

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		if err := deps.dbPool.Ping(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	routers := byHost{}
	on := func(host string) chi.Router {
		if existing, ok := routers[host]; ok {
			return existing
		}
		router := chi.NewRouter()
		routers[host] = router
		return router
	}
	mountAPI(on(deps.hosts.API), deps)
	mountCheckout(on(deps.hosts.Checkout), deps)
	mountDashboard(on(deps.hosts.Dashboard), deps)

	if len(routers) == 1 {
		r.Mount("/", routers[deps.hosts.API])
		return r
	}
	r.Mount("/", routers)
	return r
}

func paymentServices(deps *dependencies) paymentsapi.Services {
	return paymentsapi.Services{Intents: deps.payments.Intents, Sessions: deps.payments.Sessions, Links: deps.payments.Links, Domains: deps.payments.Domains, Settings: deps.payments.Settings, Events: deps.payments.Events}
}

func mountAPI(r chi.Router, deps *dependencies) {
	paymentsapi.Mount(r, deps.rpcTracing, paymentServices(deps), paymentsapi.Keys(deps.apiKeys, deps.keyLimits))
	r.Mount(gatewayapi.Prefix, deps.gatewayNotices)
}

func mountCheckout(r chi.Router, deps *dependencies) {
	checkout.Mount(r, deps.rpcTracing, deps.payments.Sessions, deps.payments.Intents, deps.checkoutLimits)
	deps.checkoutPages.Mount(r)
}

func mountDashboard(r chi.Router, deps *dependencies) {
	api := chi.NewRouter()
	dashboard.Mount(api, deps.rpcTracing, deps.dashboard, func(server *connect.Server) []string {
		return paymentsapi.Register(server, paymentServices(deps))
	})
	r.Mount(dashboardAPIPath, http.StripPrefix(dashboardAPIPath, api))
}

type byHost map[string]chi.Router

func (h byHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	next, ok := h[strings.ToLower(r.Host)]
	if !ok {
		http.NotFound(w, r)
		return
	}
	next.ServeHTTP(w, r)
}
