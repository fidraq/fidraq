package rpc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"connectrpc.com/vanguard"
	"google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
)

func jsonCodec(c *connectproto.JSONCodec) *connectproto.JSONCodec {
	c.MarshalOptions.EmitUnpopulated = false
	c.MarshalOptions.UseProtoNames = false
	c.UnmarshalOptions.DiscardUnknown = false
	return c
}

func strictCodecs() []connect.Codec {
	return []connect.Codec{connectproto.NewBinaryCodec(), jsonCodec(connectproto.NewJSONCodec())}
}

type dispatchedKey struct{}

func NewServer(interceptors ...connect.ServerInterceptor) *connect.Server {
	mark := func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if ran, ok := ctx.Value(dispatchedKey{}).(*bool); ok {
				*ran = true
			}
			return next(ctx, spec, stream)
		}
	}
	return connect.NewServer(append([]connect.ServerInterceptor{mark}, interceptors...)...)
}

type restCodec struct {
	*vanguard.JSONCodec
}

func (c restCodec) UnmarshalRead(ctx context.Context, src io.Reader, msg any) error {
	data, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return c.JSONCodec.UnmarshalRead(ctx, bytes.NewReader(data), msg)
}

func newRESTCodec(r connectproto.TypeResolver) vanguard.RESTCodec {
	c := vanguard.NewJSONCodec(r)
	jsonCodec(&c.JSONCodec)
	return restCodec{JSONCodec: c}
}

func REST(server *connect.Server, maxBytes int64) (http.Handler, error) {
	mux := http.NewServeMux()
	if err := vanguard.Mount(mux, server, vanguard.WithMaxReadBytes(maxBytes), vanguard.WithCodec(newRESTCodec)); err != nil {
		return nil, fmt.Errorf("serve the API over REST: %w", err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		held := &routeMiss{ResponseWriter: w}
		mux.ServeHTTP(held, r.WithContext(context.WithValue(r.Context(), dispatchedKey{}, &held.dispatched)))
		held.finish(r.Context())
	}), nil
}

type routeMiss struct {
	http.ResponseWriter
	dispatched bool
	status     int
	body       bytes.Buffer
}

func (m *routeMiss) Flush() {
	if m.status != 0 {
		return
	}
	if f, ok := m.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (m *routeMiss) WriteHeader(status int) {
	if !m.dispatched && (status == http.StatusNotFound || status == http.StatusMethodNotAllowed) {
		m.status = status
		return
	}
	m.ResponseWriter.WriteHeader(status)
}

func (m *routeMiss) Write(b []byte) (int, error) {
	if m.status != 0 {
		return m.body.Write(b)
	}
	return m.ResponseWriter.Write(b)
}

func (m *routeMiss) finish(ctx context.Context) {
	if m.status == 0 {
		return
	}
	cerr := apierr.New(ctx, connect.CodeNotFound, reason.NotFound)
	if m.status == http.StatusMethodNotAllowed {
		cerr = apierr.New(ctx, connect.CodeUnimplemented, reason.MethodNotAllowed)
	}
	stat := &status.Status{Code: int32(cerr.Code()), Message: cerr.Message()}
	for _, d := range cerr.Details() {
		stat.Details = append(stat.Details, &anypb.Any{TypeUrl: "type.googleapis.com/" + d.Type, Value: d.Value})
	}
	body, err := protojson.Marshal(stat)
	if err != nil {
		body = m.body.Bytes()
	}
	m.ResponseWriter.Header().Set("Content-Length", strconv.Itoa(len(body)))
	m.ResponseWriter.WriteHeader(m.status)
	_, _ = m.ResponseWriter.Write(body)
}
