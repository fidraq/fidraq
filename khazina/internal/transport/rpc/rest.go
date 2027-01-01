package rpc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"connectrpc.com/vanguard"
	"google.golang.org/genproto/googleapis/rpc/code"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

const KeyChallenge = `Bearer realm="Fidraq API"`

func jsonCodec(c *connectproto.JSONCodec) *connectproto.JSONCodec {
	c.MarshalOptions.EmitUnpopulated = false
	c.MarshalOptions.UseProtoNames = false
	c.UnmarshalOptions.DiscardUnknown = false
	return c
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

var errNotAnAnswer = errors.New("an error can only be written to an answer made by rpc.REST, which knows the HTTP status it goes out with")

func (c restCodec) MarshalWrite(ctx context.Context, dst io.Writer, msg any) error {
	failure, ok := msg.(*status.Status)
	if !ok {
		return c.JSONCodec.MarshalWrite(ctx, dst, msg)
	}
	to, ok := dst.(*answer)
	if !ok {
		return errNotAnAnswer
	}
	body, err := errorBody(to.status, explained(ctx, failure))
	if err != nil {
		return err
	}
	_, err = to.Write(body)
	return err
}

func explained(ctx context.Context, failure *status.Status) *status.Status {
	for _, d := range failure.GetDetails() {
		if d.MessageIs(&errdetails.ErrorInfo{}) {
			return failure
		}
	}
	return statusOf(apierr.Unexplained(ctx, connect.Code(failure.GetCode())))
}

func newRESTCodec(r connectproto.TypeResolver) vanguard.RESTCodec {
	c := vanguard.NewJSONCodec(r)
	jsonCodec(&c.JSONCodec)
	return restCodec{JSONCodec: c}
}

func errorBody(httpStatus int, failure *status.Status) ([]byte, error) {
	return protojson.Marshal(&paymentspbv1.ErrorResponse{Error: &paymentspbv1.Error{
		Code:    int32(httpStatus),
		Message: failure.GetMessage(),
		Status:  code.Code(failure.GetCode()),
		Details: failure.GetDetails(),
	}})
}

func statusOf(cerr *connect.Error) *status.Status {
	out := &status.Status{Code: int32(cerr.Code()), Message: cerr.Message()}
	for _, d := range cerr.Details() {
		out.Details = append(out.Details, &anypb.Any{TypeUrl: "type.googleapis.com/" + d.Type, Value: d.Value})
	}
	return out
}

func WriteError(w http.ResponseWriter, httpStatus int, cerr *connect.Error) {
	body, err := errorBody(httpStatus, statusOf(cerr))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(httpStatus)
	_, _ = w.Write(body)
}

func NotFound(w http.ResponseWriter, r *http.Request) {
	WriteError(w, http.StatusNotFound, apierr.New(r.Context(), connect.CodeNotFound, reason.NotFound))
}

func MethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	WriteError(w, http.StatusMethodNotAllowed, apierr.New(r.Context(), connect.CodeUnimplemented, reason.MethodNotAllowed))
}

func Internal(w http.ResponseWriter, r *http.Request) {
	WriteError(w, http.StatusInternalServerError, apierr.New(r.Context(), connect.CodeInternal, reason.Internal))
}

type soleHandler struct {
	handler http.Handler
}

func (s *soleHandler) Handle(_ string, handler http.Handler) {
	s.handler = handler
}

func REST(server *connect.Server, maxBytes int64, challenge string) (http.Handler, error) {
	var routes soleHandler
	if err := vanguard.Mount(&routes, server, vanguard.WithMaxReadBytes(maxBytes), vanguard.WithCodec(newRESTCodec)); err != nil {
		return nil, fmt.Errorf("serve the API over REST: %w", err)
	}
	if routes.handler == nil {
		return nil, errors.New("serve the API over REST: Vanguard registered no handler")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		held := &answer{ResponseWriter: w, challenge: challenge}
		routes.handler.ServeHTTP(held, r.WithContext(context.WithValue(r.Context(), dispatchedKey{}, &held.dispatched)))
		held.finish(r)
	}), nil
}

type answer struct {
	http.ResponseWriter
	challenge  string
	dispatched bool
	status     int
	missed     bool
}

func (a *answer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (a *answer) Flush() {
	if a.missed {
		return
	}
	if f, ok := a.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (a *answer) WriteHeader(status int) {
	a.status = status
	if !a.dispatched && (status == http.StatusNotFound || status == http.StatusMethodNotAllowed) {
		a.missed = true
		return
	}
	if status == http.StatusUnauthorized && a.challenge != "" {
		a.ResponseWriter.Header().Set("WWW-Authenticate", a.challenge)
	}
	a.ResponseWriter.WriteHeader(status)
}

func (a *answer) Write(b []byte) (int, error) {
	if a.missed {
		return len(b), nil
	}
	return a.ResponseWriter.Write(b)
}

func (a *answer) finish(r *http.Request) {
	if !a.missed {
		return
	}
	if a.status == http.StatusMethodNotAllowed {
		MethodNotAllowed(a.ResponseWriter, r)
		return
	}
	NotFound(a.ResponseWriter, r)
}
