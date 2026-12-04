package server

import (
	"net/http"

	"github.com/go-chi/chi"
	"github.com/go-chi/chi/middleware"

	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	fidraqmiddleware "github.com/fidraq/fidraq/khazina/internal/transport/middleware"
)

func BuildRouter(deps *dependencies) *chi.Mux {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(fidraqmiddleware.ClientIP(deps.trustedProxies))
	r.Use(middleware.Recoverer)
	r.Use(fidraqmiddleware.ZeroLogger)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		if err := deps.dbPool.Ping(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	dashboard.Mount(r, deps.dashboard)

	return r
}
