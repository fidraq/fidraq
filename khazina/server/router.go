package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/fidraq/fidraq/khazina/internal/transport/checkout"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	fidraqmiddleware "github.com/fidraq/fidraq/khazina/internal/transport/middleware"
	"github.com/fidraq/fidraq/khazina/internal/transport/paymentsapi"
)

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

	if deps.apiHost == deps.checkoutHost {
		r.Group(func(r chi.Router) {
			mountAPI(r, deps)
			mountCheckout(r, deps)
		})
		return r
	}

	api, pages := chi.NewRouter(), chi.NewRouter()
	mountAPI(api, deps)
	mountCheckout(pages, deps)
	r.Mount("/", byHost{deps.apiHost: api, deps.checkoutHost: pages})
	return r
}

func mountAPI(r chi.Router, deps *dependencies) {
	dashboard.Mount(r, deps.rpcTracing, deps.dashboard)
	paymentsapi.Mount(r, deps.rpcTracing, paymentsapi.Services{Intents: deps.payments.Intents, Sessions: deps.payments.Sessions, Links: deps.payments.Links, Domains: deps.payments.Domains, Settings: deps.payments.Settings}, deps.jwtVerifier)
}

func mountCheckout(r chi.Router, deps *dependencies) {
	checkout.Mount(r, deps.rpcTracing, deps.payments.Sessions, deps.payments.Intents, deps.checkoutLimits)
	deps.checkoutPages.Mount(r)
}

type byHost map[string]http.Handler

func (h byHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	next, ok := h[strings.ToLower(r.Host)]
	if !ok {
		http.NotFound(w, r)
		return
	}
	next.ServeHTTP(w, r)
}
