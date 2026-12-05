package dashboard

import (
	"connectrpc.com/connect/v2"
	"connectrpc.com/grpcreflect/v2"
	"github.com/go-chi/chi/v5"
	"github.com/rs/cors"

	"github.com/fidraq/fidraq/gen/go/fidraq/dashboard/auth/v1/authpbv1connect"
	"github.com/fidraq/fidraq/gen/go/fidraq/dashboard/gateway/v1/gatewaypbv1connect"
	"github.com/fidraq/fidraq/gen/go/fidraq/dashboard/workspace/v1/workspacepbv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type Handlers struct {
	Auth            authpbv1connect.AuthServiceHandler
	Workspace       workspacepbv1connect.WorkspaceServiceHandler
	Gateway         gatewaypbv1connect.GatewayServiceHandler
	AuthInterceptor connect.ServerInterceptor
}

func Mount(r chi.Router, h Handlers) {
	r.Group(func(r chi.Router) {
		r.Use(cors.AllowAll().Handler)

		server := connect.NewServer(h.AuthInterceptor, apierr.Validation())
		authpbv1connect.RegisterAuthServiceHandler(server, h.Auth)
		workspacepbv1connect.RegisterWorkspaceServiceHandler(server, h.Workspace)
		gatewaypbv1connect.RegisterGatewayServiceHandler(server, h.Gateway)
		rpc.Mount(r, server)

		reflection := connect.NewServer()
		grpcreflect.Register(reflection, grpcreflect.WithNamer(grpcreflect.NamerFunc(func() []string {
			return []string{authpbv1connect.AuthServiceName, workspacepbv1connect.WorkspaceServiceName, gatewaypbv1connect.GatewayServiceName}
		})))
		rpc.Mount(r, reflection)
	})
}
