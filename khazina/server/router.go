package server

import (
	"net/http"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"connectrpc.com/validate"
	"github.com/go-chi/chi"
	"github.com/go-chi/chi/middleware"
	"github.com/rs/cors"
	"github.com/rs/zerolog/log"

	fidraqmiddleware "github.com/fidraq/fidraq/khazina/internal/transport/middleware"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authpbv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacepbv1connect"
)

func BuildRouter(deps *dependencies) *chi.Mux {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(fidraqmiddleware.ZeroLogger)

	mountHealthCheck(r, deps)

	r.Group(func(dashRouter chi.Router) {
		dashRouter.Use(cors.AllowAll().Handler)

		mountDashboardRoutes(dashRouter, deps)
		mountReflection(dashRouter)
	})

	return r
}

func mountHealthCheck(r chi.Router, deps *dependencies) {
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		if err := deps.dbPool.Ping(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}

func mountDashboardRoutes(r chi.Router, deps *dependencies) {
	interceptors := []connect.Interceptor{
		deps.authInterceptor,
		validate.NewInterceptor(),
	}

	dashboardAuthPath, dashboardAuthHandler := authpbv1connect.NewAuthServiceHandler(
		deps.dashboardAuthSvc,
		connect.WithInterceptors(interceptors...),
	)
	r.Mount(dashboardAuthPath, dashboardAuthHandler)

	dashboardWorkspacePath, dashboardWorkspaceHandler := workspacepbv1connect.NewWorkspaceServiceHandler(
		deps.dashboardWorkspaceSvc,
		connect.WithInterceptors(interceptors...),
	)
	r.Mount(dashboardWorkspacePath, dashboardWorkspaceHandler)
}

func mountReflection(r chi.Router) {
	reflector := grpcreflect.NewStaticReflector(
		authpbv1connect.AuthServiceName,
		workspacepbv1connect.WorkspaceServiceName,
	)

	v1Path, v1Handler := grpcreflect.NewHandlerV1(reflector)
	r.Mount(v1Path, v1Handler)

	v1AlphaPath, v1AlphaHandler := grpcreflect.NewHandlerV1Alpha(reflector)
	r.Mount(v1AlphaPath, v1AlphaHandler)

	log.Debug().Msg("reflection mounted on " + v1Path + " and " + v1AlphaPath)
}
