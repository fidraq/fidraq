package apierr

import (
	"context"
	"errors"
	"strings"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"golang.org/x/text/language"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/proto"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

var ruleReasons = map[string]reason.Reason{
	"required":                  reason.FieldRequired,
	"string.pattern":            reason.FieldPattern,
	"string.uuid":               reason.FieldPattern,
	"string.uuid_empty":         reason.FieldRequired,
	"enum.defined_only":         reason.FieldNotInList,
	"enum.in":                   reason.FieldNotInList,
	"enum.not_in":               reason.FieldNotInList,
	"bool.const":                reason.FieldInvalid,
	"repeated.unique":           reason.FieldDuplicate,
	"repeated.max_items":        reason.FieldTooMany,
	"start_email_sign_in.email": reason.EmailInvalid,
}

func ruleReason(rule string) (reason.Reason, bool) {
	r, ok := ruleReasons[rule]
	return r, ok
}

func Validation() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			return next(ctx, spec, &validatedStream{ServerStream: stream, ctx: ctx})
		}
	}
}

type validatedStream struct {
	connect.ServerStream
	ctx context.Context
}

func (s *validatedStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	m, ok := msg.(proto.Message)
	if !ok {
		return nil
	}
	err := protovalidate.Validate(m)
	if err == nil {
		return nil
	}
	var invalid *protovalidate.ValidationError
	if !errors.As(err, &invalid) || len(invalid.Violations) == 0 {
		return From(s.ctx, err)
	}
	return badRequest(s.ctx, invalid)
}

func badRequest(ctx context.Context, invalid *protovalidate.ValidationError) *connect.Error {
	request := &errdetails.BadRequest{}
	var first struct {
		reason reason.Reason
		params reason.Params
	}
	for i, v := range invalid.Violations {
		field := protovalidate.FieldPathString(v.Proto.GetField())
		rule := v.Proto.GetRuleId()
		why, known := ruleReason(rule)
		if !known {
			alerts.Raise(ctx, alerts.Alert{Kind: alerts.UntranslatableError, Message: "a validation rule has no reason", Fields: map[string]string{"rule": rule}})
			why = reason.FieldInvalid
		}
		params := reason.Params{"field": strings.TrimSpace(field)}
		if why == reason.EmailInvalid {
			params = reason.Params{}
		}
		if i == 0 {
			first.reason, first.params = why, params
		}
		locale, message := localized(ctx, why, params)
		request.FieldViolations = append(request.FieldViolations, &errdetails.BadRequest_FieldViolation{
			Field:       field,
			Description: Localize(i18n.WithLanguage(ctx, language.English), why, params),
			Reason:      string(why),
			LocalizedMessage: &errdetails.LocalizedMessage{
				Locale:  locale.String(),
				Message: message,
			},
		})
	}
	out := New(ctx, connect.CodeInvalidArgument, first.reason, first.params)
	if detail, err := connectproto.NewErrorDetail(request); err == nil {
		out = out.WithDetail(detail)
	}
	return out.WithCause(invalid)
}
