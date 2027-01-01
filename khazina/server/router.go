package server

import (
	"net/http"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/go-chi/chi/v5"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	"github.com/fidraq/fidraq/khazina/internal/transport/gatewayapi"
	fidraqmiddleware "github.com/fidraq/fidraq/khazina/internal/transport/middleware"
	"github.com/fidraq/fidraq/khazina/internal/transport/paymentsapi"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

const dashboardAPIPath = "/api"

func BuildRouter(deps *dependencies) *chi.Mux {
	r := chi.NewRouter()

	r.Use(fidraqmiddleware.RequestID)
	r.Use(fidraqmiddleware.NoSniff)
	if deps.httpsOnly {
		r.Use(strictTransport)
	}
	r.Use(fidraqmiddleware.ClientIP(deps.trustedProxies))
	r.Use(fidraqmiddleware.ZeroLogger)
	r.Use(fidraqmiddleware.Recover)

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
	on(deps.hosts.API).NotFound(apiAnswer(rpc.NotFound))
	on(deps.hosts.API).MethodNotAllowed(apiAnswer(methodNotAllowed))
	mountCheckout(on(deps.hosts.Checkout), deps)
	mountDashboard(on(deps.hosts.Dashboard), deps)
	if deps.hosts.Checkout != deps.hosts.API && deps.hosts.Checkout != deps.hosts.Dashboard {
		on(deps.hosts.Checkout).NotFound(fidraqmiddleware.Language(http.HandlerFunc(deps.checkoutPages.NotFound)).ServeHTTP)
	}

	if len(routers) == 1 {
		r.Mount("/", routers[deps.hosts.API])
		return r
	}
	r.Mount("/", routers)
	return r
}

func servicesOf(pay *payments.Payments) paymentsapi.Services {
	return paymentsapi.Services{Intents: pay.Intents, Sessions: pay.Sessions, Links: pay.Links, Domains: pay.Domains, Settings: pay.Settings, Events: pay.Events}
}

func mountAPI(r chi.Router, deps *dependencies) {
	r.Group(func(r chi.Router) {
		r.Use(fidraqmiddleware.DataOnly)
		r.Use(fidraqmiddleware.Language)
		r.Use(fidraqmiddleware.RecoverWith(rpc.Internal))
		deps.paymentsAPI.Mount(r)
		r.Handle(gatewayapi.Pattern, deps.gatewayNotices)
	})
}

func mountCheckout(r chi.Router, deps *dependencies) {
	deps.checkoutPages.MountAssets(r)
	r.Group(func(r chi.Router) {
		r.Use(fidraqmiddleware.DataOnly)
		r.Use(fidraqmiddleware.Language)
		checkout.Mount(r, deps.rpcTracing, deps.payments.Sessions, deps.payments.Intents, deps.checkoutLimits)
	})
	r.Group(func(r chi.Router) {
		r.Use(fidraqmiddleware.Language)
		deps.checkoutPages.Mount(r)
	})
}

func mountDashboard(r chi.Router, deps *dependencies) {
	api := chi.NewRouter()
	api.Use(fidraqmiddleware.DataOnly)
	api.Use(fidraqmiddleware.Language)
	dashboard.Mount(api, deps.rpcTracing, deps.dashboard, func(server *connect.Server) []string {
		return paymentsapi.Register(server, servicesOf(deps.payments))
	})
	r.Mount(dashboardAPIPath, http.StripPrefix(dashboardAPIPath, api))
}

func apiAnswer(answer http.HandlerFunc) http.HandlerFunc {
	return fidraqmiddleware.DataOnly(fidraqmiddleware.Language(answer)).ServeHTTP
}

func methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	routes := chi.RouteContext(r.Context())
	path := routes.RoutePath
	if path == "" {
		path = r.URL.Path
	}
	var allowed []string
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if routes.Routes.Match(chi.NewRouteContext(), method, path) {
			allowed = append(allowed, method)
		}
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	rpc.MethodNotAllowed(w, r)
}

type byHost map[string]chi.Router

func (h byHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	next, ok := h[strings.ToLower(r.Host)]
	if !ok {
		apiAnswer(rpc.NotFound)(w, r)
		return
	}
	next.ServeHTTP(w, r)
}

func strictTransport(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		next.ServeHTTP(w, r)
	})
}
