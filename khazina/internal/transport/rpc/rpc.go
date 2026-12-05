package rpc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/pkg/jwt"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
)

const maxRequestBytes = 64 << 10

var errNoLogin = errors.New("no valid dashboard login")

func Mount(r chi.Router, server *connect.Server) {
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(maxRequestBytes))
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

func Bearer(ctx context.Context) (string, bool) {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return "", false
	}
	token, found := strings.CutPrefix(info.RequestHeader().Get("Authorization"), "Bearer ")
	return token, found && token != ""
}

func Header(ctx context.Context, name string) string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return ""
	}
	return info.RequestHeader().Get(name)
}

func PeerIP(ctx context.Context) (netip.Addr, error) {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return netip.Addr{}, errors.New("no call info in the context")
	}
	if addrPort, err := netip.ParseAddrPort(info.PeerAddr); err == nil {
		return addrPort.Addr().Unmap(), nil
	}
	addr, err := netip.ParseAddr(info.PeerAddr)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("read the peer address %q: %w", info.PeerAddr, err)
	}
	return addr.Unmap(), nil
}

type Login struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
}

func LoginFrom(ctx context.Context, v *jwt.Verifier) (Login, error) {
	token, ok := Bearer(ctx)
	if !ok {
		return Login{}, errNoLogin
	}
	claims, err := v.Verify(token)
	if err != nil {
		return Login{}, fmt.Errorf("%w: %w", errNoLogin, err)
	}
	if err := claims.MustBeAccess(); err != nil {
		return Login{}, fmt.Errorf("%w: %w", errNoLogin, err)
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return Login{}, fmt.Errorf("%w: subject: %w", errNoLogin, err)
	}
	sessionID, err := uuid.Parse(claims.SessionID)
	if err != nil {
		return Login{}, fmt.Errorf("%w: session id: %w", errNoLogin, err)
	}
	return Login{UserID: userID, SessionID: sessionID}, nil
}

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
