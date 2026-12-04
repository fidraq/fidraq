package dashboard

import (
	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"connectrpc.com/validate"
	"github.com/go-chi/chi"
	"github.com/rs/cors"

	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authpbv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacepbv1connect"
)

type Handlers struct {
	Auth            authpbv1connect.AuthServiceHandler
	Workspace       workspacepbv1connect.WorkspaceServiceHandler
	AuthInterceptor connect.Interceptor
}

func Mount(r chi.Router, h Handlers) {
	r.Group(func(r chi.Router) {
		r.Use(cors.AllowAll().Handler)

		options := connect.WithInterceptors(h.AuthInterceptor, validate.NewInterceptor())
		r.Mount(authpbv1connect.NewAuthServiceHandler(h.Auth, options))
		r.Mount(workspacepbv1connect.NewWorkspaceServiceHandler(h.Workspace, options))

		reflector := grpcreflect.NewStaticReflector(
			authpbv1connect.AuthServiceName,
			workspacepbv1connect.WorkspaceServiceName,
		)
		r.Mount(grpcreflect.NewHandlerV1(reflector))
		r.Mount(grpcreflect.NewHandlerV1Alpha(reflector))
	})
}
