package apierr

import (
	"context"
	"errors"
	"io"
	"regexp"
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

type ruleReason struct {
	reason reason.Reason
	params reason.Params
}

var ruleReasons = map[string]ruleReason{
	"required":                  {reason: reason.FieldRequired},
	"string.pattern":            {reason: reason.FieldPattern},
	"string.uuid":               {reason: reason.FieldPattern},
	"string.uuid_empty":         {reason: reason.FieldRequired},
	"enum.defined_only":         {reason: reason.FieldNotInList},
	"enum.in":                   {reason: reason.FieldNotInList},
	"enum.not_in":               {reason: reason.FieldNotInList},
	"bool.const":                {reason: reason.FieldInvalid},
	"repeated.unique":           {reason: reason.FieldDuplicate},
	"repeated.max_items":        {reason: reason.FieldTooMany},
	"start_email_sign_in.email": {reason: reason.EmailInvalid},
	"display_name.required":     {reason: reason.FieldRequired},
	"display_name.too_long":     {reason: reason.TextTooLong, params: reason.Params{"count": "100"}},
	"display_name.one_line":     {reason: reason.TextNotOneLine},
	"metadata.too_many":         {reason: reason.MetadataTooMany},
	"metadata.key":              {reason: reason.MetadataKeyInvalid},
	"metadata.value":            {reason: reason.MetadataValueInvalid},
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
		return unreadable(s.ctx, err)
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

var unknownField = regexp.MustCompile(`^(?:(?:decode request|unmarshal message): proto:[ \x{a0}]\(line \d+:\d+\): unknown field "([^"\\]{1,100})"|decode request: query parameter "([^"\\]{1,100})": unknown field in field path "[^"\\]{1,100}": element "[^"\\]{1,100}" does not correspond to any field of type [A-Za-z0-9_.]+)$`)

func unreadable(ctx context.Context, err error) error {
	var cerr *connect.Error
	if errors.Is(err, io.EOF) || !errors.As(err, &cerr) || described(cerr) {
		return err
	}
	switch cerr.Code() {
	case connect.CodeResourceExhausted:
		return New(ctx, connect.CodeInvalidArgument, reason.RequestTooLarge).WithCause(err)
	case connect.CodeInvalidArgument:
		if m := unknownField.FindStringSubmatch(cerr.Message()); m != nil {
			return New(ctx, connect.CodeInvalidArgument, reason.FieldUnknown, reason.Params{"field": m[1] + m[2]}).WithCause(err)
		}
		return New(ctx, connect.CodeInvalidArgument, reason.RequestMalformed).WithCause(err)
	}
	return From(ctx, err)
}

func described(cerr *connect.Error) bool {
	for _, d := range cerr.Details() {
		if detail, err := connectproto.UnmarshalErrorDetail(d); err == nil {
			if _, ok := detail.(*errdetails.ErrorInfo); ok {
				return true
			}
		}
	}
	return false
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
		known, ok := ruleReasons[rule]
		if !ok {
			alerts.Raise(ctx, alerts.Alert{Kind: alerts.UntranslatableError, Message: "a validation rule has no reason", Fields: map[string]string{"rule": rule}})
			known = ruleReason{reason: reason.FieldInvalid}
		}
		why := known.reason
		params := reason.Params{"field": strings.TrimSpace(field)}
		if why == reason.EmailInvalid {
			params = reason.Params{}
		}
		for k, v := range known.params {
			params[k] = v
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
