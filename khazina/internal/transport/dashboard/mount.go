package dashboard

import (
	"connectrpc.com/connect/v2"
	"connectrpc.com/grpcreflect/v2"
	"github.com/go-chi/chi/v5"

	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/activity/v1/activityv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1/developerv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1/gatewayv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacev1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type Handlers struct {
	Auth      authv1connect.AuthServiceHandler
	Workspace workspacev1connect.WorkspaceServiceHandler
	Gateway   gatewayv1connect.GatewayServiceHandler
	Requests  gatewayv1connect.GatewayRequestServiceHandler
	Activity  activityv1connect.ActivityServiceHandler
	Developer developerv1connect.ApiKeyServiceHandler
	Webhooks  developerv1connect.WebhookEndpointServiceHandler
	Sessions  connect.ServerInterceptor
}

func Mount(r chi.Router, traced connect.ServerInterceptor, h Handlers, also func(*connect.Server) []string) {
	server := connect.NewServer(traced, h.Sessions, apierr.Validation())
	authv1connect.RegisterAuthServiceHandler(server, h.Auth)
	workspacev1connect.RegisterWorkspaceServiceHandler(server, h.Workspace)
	gatewayv1connect.RegisterGatewayServiceHandler(server, h.Gateway)
	gatewayv1connect.RegisterGatewayRequestServiceHandler(server, h.Requests)
	activityv1connect.RegisterActivityServiceHandler(server, h.Activity)
	developerv1connect.RegisterApiKeyServiceHandler(server, h.Developer)
	developerv1connect.RegisterWebhookEndpointServiceHandler(server, h.Webhooks)
	names := []string{authv1connect.AuthServiceName, workspacev1connect.WorkspaceServiceName, gatewayv1connect.GatewayServiceName, gatewayv1connect.GatewayRequestServiceName, activityv1connect.ActivityServiceName, developerv1connect.ApiKeyServiceName, developerv1connect.WebhookEndpointServiceName}
	names = append(names, also(server)...)
	rpc.Mount(r, server)

	reflection := connect.NewServer()
	grpcreflect.Register(reflection, grpcreflect.WithNamer(grpcreflect.NamerFunc(func() []string { return names })))
	rpc.Mount(r, reflection)
}
