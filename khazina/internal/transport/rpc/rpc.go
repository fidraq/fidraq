package rpc

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/fidraq/fidraq/khazina/internal/transport/middleware"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
)

const MaxRequestBytes = 64 << 10

func Mount(r chi.Router, server *connect.Server) {
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(MaxRequestBytes))
	services := map[string]bool{}
	for spec := range server.Specs() {
		if i := strings.LastIndexByte(spec.Procedure, '/'); i > 0 {
			services[spec.Procedure[:i]] = true
		}
	}
	for service := range services {
		r.Mount(service, mux)
	}
}

var environments = map[identitystore.Environment]store.Environment{
	identitystore.EnvironmentTest: store.EnvironmentTest,
	identitystore.EnvironmentLive: store.EnvironmentLive,
}

func PaymentsEnvironment(env identitystore.Environment) (store.Environment, error) {
	return Mapped(environments, env)
}

func IdentityEnvironment(env store.Environment) (identitystore.Environment, error) {
	for theirs, ours := range environments {
		if ours == env {
			return theirs, nil
		}
	}
	return "", fmt.Errorf("no identity environment for %q", env)
}

func Bearer(ctx context.Context) (string, bool) {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return "", false
	}
	token, found := strings.CutPrefix(info.RequestHeader().Get("Authorization"), "Bearer ")
	return token, found && token != ""
}

func SecretKey(ctx context.Context) (string, bool) {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return "", false
	}
	values := info.RequestHeader().Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, credential, _ := strings.Cut(values[0], " ")
	if strings.EqualFold(scheme, "Bearer") {
		return credential, credential != ""
	}
	if !strings.EqualFold(scheme, "Basic") {
		return "", false
	}
	encoded := credential
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	user, password, found := strings.Cut(string(decoded), ":")
	return user, found && user != "" && password == ""
}

func HeaderValues(ctx context.Context, name string) []string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return nil
	}
	return info.RequestHeader().Values(name)
}

func Header(ctx context.Context, name string) string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return ""
	}
	return info.RequestHeader().Get(name)
}

func PeerIP(ctx context.Context) (netip.Addr, error) {
	ip, ok := middleware.ClientIPFrom(ctx)
	if !ok {
		return netip.Addr{}, errUnknownClientIP
	}
	return ip, nil
}

var errUnknownClientIP = errors.New("the client's IP is unknown: the ClientIP middleware did not run on this request or could not read its address")

func Mapped[K, V comparable](m map[K]V, k K) (V, error) {
	v, ok := m[k]
	if !ok {
		var zero V
		return zero, fmt.Errorf("no API value for %T %v", k, k)
	}
	return v, nil
}

func Optional[K, V comparable](m map[K]V, k K) (V, error) {
	var zero K
	if k == zero {
		var none V
		return none, nil
	}
	return Mapped(m, k)
}

func Reverse[K, V comparable](ctx context.Context, m map[K]V, v V, field string) (K, error) {
	for k, candidate := range m {
		if candidate == v {
			return k, nil
		}
	}
	var zero K
	return zero, apierr.New(ctx, connect.CodeInvalidArgument, reason.ValueUnknown, reason.Params{"field": field})
}

func Decode(ctx context.Context, p publicid.Prefix, raw string) (uuid.UUID, error) {
	id, err := publicid.Decode(p, raw)
	if err != nil {
		return uuid.Nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.IDInvalid, reason.Params{"prefix": string(p)}).WithCause(err)
	}
	return id, nil
}

func Timestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}
