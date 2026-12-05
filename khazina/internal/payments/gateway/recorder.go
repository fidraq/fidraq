package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
)

const (
	logTimeout       = 2 * time.Second
	maxResponseBytes = 1 << 20
	redacted         = "[redacted]"
)

var (
	ErrNotSent           = errors.New("gateway request never left: nothing reached the gateway")
	ErrUntagged          = errors.New("gateway request without valid tags")
	ErrResponseTooLarge  = fmt.Errorf("gateway response larger than %d bytes", maxResponseBytes)
	defaultAllowedHeader = []string{"Content-Type", "Content-Length", "Date", "Retry-After"}
)

type Environment string

const (
	EnvironmentSandbox    Environment = "sandbox"
	EnvironmentProduction Environment = "production"
)

type Tags struct {
	AccountID   uuid.UUID
	Environment Environment
	GatewayID   uuid.UUID
	IntentID    *uuid.UUID
	AttemptID   *uuid.UUID
}

func (t Tags) Validate() error {
	if t.AccountID == uuid.Nil || t.GatewayID == uuid.Nil {
		return errors.New("tags need an account and a gateway")
	}
	if t.Environment != EnvironmentSandbox && t.Environment != EnvironmentProduction {
		return fmt.Errorf("tags have unknown environment %q", t.Environment)
	}
	if t.AttemptID != nil && t.IntentID == nil {
		return errors.New("tags have an attempt without its intent")
	}
	return nil
}

type tagsKey struct{}

func WithTags(ctx context.Context, tags Tags) context.Context {
	return context.WithValue(ctx, tagsKey{}, tags)
}

type LoggedRequest struct {
	Tags    Tags
	Method  string
	URL     string
	Headers string
	Body    *string
}

type LoggedResponse struct {
	HTTPStatus *int
	Headers    *string
	Body       *string
	Error      *string
}

type RequestLog interface {
	Start(ctx context.Context, r LoggedRequest) (uuid.UUID, error)
	Finish(ctx context.Context, id uuid.UUID, r LoggedResponse) error
}

type Redaction struct {
	AllowedHeaders []string
	AllowedQuery   []string
	RequestBody    func([]byte) []byte
	ResponseBody   func([]byte) []byte
}

type ClientOption func(*recorder)

func WithLogTimeout(d time.Duration) ClientOption {
	return func(r *recorder) { r.logTimeout = d }
}

func NewHTTPClient(requestLog RequestLog, redaction Redaction, timeout time.Duration, next http.RoundTripper, options ...ClientOption) *http.Client {
	allowed := slices.Clone(defaultAllowedHeader)
	for _, name := range redaction.AllowedHeaders {
		allowed = append(allowed, http.CanonicalHeaderKey(name))
	}
	rec := &recorder{
		timeout:      timeout,
		logTimeout:   logTimeout,
		next:         next,
		log:          requestLog,
		allowed:      allowed,
		allowedQuery: redaction.AllowedQuery,
		redactSent:   redaction.RequestBody,
		redactAnswer: redaction.ResponseBody,
	}
	for _, option := range options {
		option(rec)
	}
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: rec,
	}
}

type recorder struct {
	timeout      time.Duration
	logTimeout   time.Duration
	next         http.RoundTripper
	log          RequestLog
	allowed      []string
	allowedQuery []string
	redactSent   func([]byte) []byte
	redactAnswer func([]byte) []byte
}

func (rec *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	tags, ok := req.Context().Value(tagsKey{}).(Tags)
	if !ok || tags.Validate() != nil {
		closeBody(req)
		return nil, fmt.Errorf("%w: %w", ErrNotSent, ErrUntagged)
	}

	body, err := readBody(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotSent, err)
	}

	id, logged := rec.start(req, tags, body)

	callCtx, cancel := context.WithTimeout(req.Context(), rec.timeout)
	defer cancel()
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	out := req.Clone(httptrace.WithClientTrace(callCtx, trace))
	out.Body = bodyReader(body)
	out.GetBody = func() (io.ReadCloser, error) { return bodyReader(body), nil }

	resp, err := rec.next.RoundTrip(out)
	if err != nil {
		if !connected.Load() {
			err = fmt.Errorf("%w: %w", ErrNotSent, err)
		}
		rec.finish(req.Context(), logged, id, LoggedResponse{Error: ptr.To(err.Error())})
		return nil, err
	}

	respBody, err := readResponse(resp)
	loggedBody := respBody
	if rec.redactAnswer != nil {
		loggedBody = rec.redactAnswer(bytes.Clone(respBody))
	}
	answer := LoggedResponse{
		HTTPStatus: &resp.StatusCode,
		Headers:    ptr.To(rec.headers(resp.Header)),
		Body:       ptr.To(string(loggedBody)),
	}
	if err != nil {
		answer.Error = ptr.To(err.Error())
		rec.finish(req.Context(), logged, id, answer)
		return nil, err
	}
	rec.finish(req.Context(), logged, id, answer)
	resp.Body = io.NopCloser(bytes.NewReader(respBody))
	return resp, nil
}

func (rec *recorder) start(req *http.Request, tags Tags, body []byte) (uuid.UUID, bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), rec.logTimeout)
	defer cancel()

	logged := LoggedRequest{
		Tags:    tags,
		Method:  req.Method,
		URL:     rec.url(req.URL),
		Headers: rec.headers(req.Header),
	}
	if body != nil {
		if rec.redactSent != nil {
			body = rec.redactSent(bytes.Clone(body))
		}
		logged.Body = ptr.To(string(body))
	}

	id, err := rec.log.Start(ctx, logged)
	if err != nil {
		log.Ctx(req.Context()).Error().Err(err).Str("url", logged.URL).Msg("gateway request not logged")
		return uuid.Nil, false
	}
	return id, true
}

func (rec *recorder) finish(ctx context.Context, logged bool, id uuid.UUID, r LoggedResponse) {
	if !logged {
		return
	}
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rec.logTimeout)
	defer cancel()

	if err := rec.log.Finish(logCtx, id, r); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("gateway_request_id", id.String()).Msg("gateway response not logged")
	}
}

func (rec *recorder) headers(h http.Header) string {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	for _, name := range names {
		value := redacted
		if slices.Contains(rec.allowed, name) {
			value = strings.Join(h.Values(name), ", ")
		}
		fmt.Fprintf(&b, "%s: %s\n", name, value)
	}
	return b.String()
}

func (rec *recorder) url(u *url.URL) string {
	clean := *u
	clean.User = nil
	query := clean.Query()
	for name, values := range query {
		if slices.Contains(rec.allowedQuery, name) {
			continue
		}
		for i := range values {
			values[i] = redacted
		}
	}
	clean.RawQuery = query.Encode()
	return clean.String()
}

func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	defer closeBody(req)
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, fmt.Errorf("read gateway request body: %w", err)
	}
	return body, nil
}

func bodyReader(body []byte) io.ReadCloser {
	if body == nil {
		return http.NoBody
	}
	return io.NopCloser(bytes.NewReader(body))
}

func readResponse(resp *http.Response) ([]byte, error) {
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return body, fmt.Errorf("read gateway response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return body[:maxResponseBytes], ErrResponseTooLarge
	}
	return body, nil
}

func closeBody(req *http.Request) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
}
