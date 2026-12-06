package server

import (
	"net/http"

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

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		if err := deps.dbPool.Ping(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	dashboard.Mount(r, deps.dashboard)
	paymentsapi.Mount(r, paymentsapi.Services{Intents: deps.payments.Intents, Sessions: deps.payments.Sessions, Links: deps.payments.Links, Domains: deps.payments.Domains}, deps.jwtVerifier)
	checkout.Mount(r, deps.payments.Sessions, deps.payments.Intents, deps.checkoutLimits)
	deps.checkoutPages.Mount(r)

	return r
}
