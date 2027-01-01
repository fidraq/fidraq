package apierr

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/rs/zerolog/log"
	"golang.org/x/text/language"
	"google.golang.org/genproto/googleapis/rpc/errdetails"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const Domain = "fidraq.com"

type kind struct {
	err    error
	code   connect.Code
	reason reason.Reason
}

var kinds = []kind{
	{payments.ErrUnauthenticated, connect.CodeUnauthenticated, reason.Unauthenticated},
	{payments.ErrNotFound, connect.CodeNotFound, reason.NotFound},
	{payments.ErrIdempotencyMismatch, connect.CodeAlreadyExists, reason.IdempotencyKeyReused},
	{payments.ErrRateLimited, connect.CodeResourceExhausted, reason.RateLimited},
	{payments.ErrGateway, connect.CodeUnavailable, reason.GatewayUnavailable},
	{payments.ErrInvalid, connect.CodeInvalidArgument, reason.InvalidRequest},
	{payments.ErrConflict, connect.CodeFailedPrecondition, reason.FailedPrecondition},
	{payments.ErrAlreadyExists, connect.CodeAlreadyExists, reason.AlreadyExists},
	{payments.ErrForbidden, connect.CodePermissionDenied, reason.PermissionDenied},
}

var fallbacks = map[connect.Code]reason.Reason{
	connect.CodeUnauthenticated:    reason.Unauthenticated,
	connect.CodeNotFound:           reason.NotFound,
	connect.CodeAlreadyExists:      reason.IdempotencyKeyReused,
	connect.CodeResourceExhausted:  reason.RateLimited,
	connect.CodeUnavailable:        reason.GatewayUnavailable,
	connect.CodeInvalidArgument:    reason.InvalidRequest,
	connect.CodeFailedPrecondition: reason.FailedPrecondition,
	connect.CodeCanceled:           reason.Canceled,
	connect.CodeDeadlineExceeded:   reason.DeadlineExceeded,
}

func From(ctx context.Context, err error) *connect.Error {
	if database.Away(err) {
		log.Ctx(ctx).Warn().Err(err).Msg("a call failed because the database did not accept a connection")
		return New(ctx, connect.CodeUnavailable, reason.ServiceUnavailable).WithCause(err)
	}
	if database.Full(err) {
		alerts.Raise(ctx, alerts.Alert{Kind: alerts.InternalError, Message: "a call failed because the database has no free connection left", Err: err})
		return New(ctx, connect.CodeUnavailable, reason.ServiceUnavailable).WithCause(err)
	}
	code, why, params := classify(ctx, err)
	if code == connect.CodeUnavailable {
		log.Ctx(ctx).Warn().Err(err).Msg("the payment gateway failed")
	}
	out := New(ctx, code, why, params)
	var problem *payments.Error
	if errors.As(err, &problem) && len(problem.Fields) > 0 {
		out = withViolations(ctx, out, problem.Fields, why, params)
	}
	return out.WithCause(err)
}

func withViolations(ctx context.Context, out *connect.Error, fields []string, why reason.Reason, params reason.Params) *connect.Error {
	locale, message := localized(ctx, why, params)
	description := Localize(i18n.WithLanguage(ctx, language.English), why, params)
	violations := make([]*errdetails.BadRequest_FieldViolation, 0, len(fields))
	for _, field := range fields {
		violations = append(violations, &errdetails.BadRequest_FieldViolation{
			Field:            field,
			Description:      description,
			Reason:           string(why),
			LocalizedMessage: &errdetails.LocalizedMessage{Locale: locale.String(), Message: message},
		})
	}
	detail, err := connectproto.NewErrorDetail(&errdetails.BadRequest{FieldViolations: violations})
	if err != nil {
		return out
	}
	return out.WithDetail(detail)
}

func classify(ctx context.Context, err error) (connect.Code, reason.Reason, reason.Params) {
	var problem *payments.Error
	if errors.As(err, &problem) {
		return codeOf(problem.Kind), problem.Reason, problem.Params
	}
	var active *payments.ActiveAttemptError
	if errors.As(err, &active) {
		return connect.CodeFailedPrecondition, active.Reason(), nil
	}
	var verification *payments.VerificationError
	if errors.As(err, &verification) {
		return codeOf(err), verification.Reason, verification.Params()
	}
	for _, k := range kinds {
		if errors.Is(err, k.err) {
			return k.code, k.reason, nil
		}
	}
	if errors.Is(err, context.Canceled) {
		log.Ctx(ctx).Info().Err(err).Msg("the caller went away before the call finished")
		return connect.CodeCanceled, reason.Canceled, nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		log.Ctx(ctx).Warn().Err(err).Msg("a call ran out of time")
		return connect.CodeDeadlineExceeded, reason.DeadlineExceeded, nil
	}
	alerts.Raise(ctx, alerts.Alert{Kind: alerts.InternalError, Message: "a call failed with an unexpected error", Err: err})
	return connect.CodeInternal, reason.Internal, nil
}

func codeOf(err error) connect.Code {
	for _, k := range kinds {
		if errors.Is(err, k.err) {
			return k.code
		}
	}
	return connect.CodeInternal
}

func New(ctx context.Context, code connect.Code, why reason.Reason, params ...reason.Params) *connect.Error {
	merged := reason.Params{}
	for _, p := range params {
		for k, v := range p {
			merged[k] = v
		}
	}
	developer, err := i18n.Default.Message(language.English, why, merged)
	if err != nil {
		alerts.Raise(ctx, alerts.Alert{Kind: alerts.UntranslatableError, Message: "an error has no message for its parameters", Fields: map[string]string{"reason": string(why)}, Err: err})
		why, merged = fallback(code), reason.Params{}
		developer, _ = i18n.Default.Message(language.English, why, merged)
	}
	tag := i18n.Language(ctx)
	localized, err := i18n.Default.Message(tag, why, merged)
	if err != nil {
		tag, localized = language.English, developer
	}
	out := connect.NewError(code, developer)
	info, err := connectproto.NewErrorDetail(&errdetails.ErrorInfo{Reason: string(why), Domain: Domain, Metadata: merged})
	if err == nil {
		out = out.WithDetail(info)
	}
	message, err := connectproto.NewErrorDetail(&errdetails.LocalizedMessage{Locale: tag.String(), Message: localized})
	if err == nil {
		out = out.WithDetail(message)
	}
	return out
}

func Unexplained(ctx context.Context, code connect.Code) *connect.Error {
	if code == connect.CodeInvalidArgument || code == connect.CodeUnimplemented {
		return New(ctx, code, reason.RequestMalformed)
	}
	return New(ctx, code, fallback(code))
}

func fallback(code connect.Code) reason.Reason {
	if r, ok := fallbacks[code]; ok {
		return r
	}
	return reason.Internal
}

func Localize(ctx context.Context, why reason.Reason, params reason.Params) string {
	_, text := localized(ctx, why, params)
	return text
}

func localized(ctx context.Context, why reason.Reason, params reason.Params) (language.Tag, string) {
	tag := i18n.Language(ctx)
	if text, err := i18n.Default.Message(tag, why, params); err == nil {
		return tag, text
	}
	if text, err := i18n.Default.Message(language.English, why, params); err == nil {
		return language.English, text
	}
	alerts.Raise(ctx, alerts.Alert{Kind: alerts.UntranslatableError, Message: "a stored reason has no message", Fields: map[string]string{"reason": string(why)}})
	return language.English, string(why)
}

func Explain(ctx context.Context, err error) (connect.Code, string) {
	out := From(ctx, err)
	for _, d := range out.Details() {
		detail, derr := connectproto.UnmarshalErrorDetail(d)
		if derr != nil {
			continue
		}
		if m, ok := detail.(*errdetails.LocalizedMessage); ok {
			return out.Code(), m.GetMessage()
		}
	}
	return out.Code(), out.Message()
}
