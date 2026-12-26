package payments

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

var (
	ErrInvalid             = errors.New("invalid")
	ErrNotFound            = errors.New("not found")
	ErrConflict            = errors.New("conflict")
	ErrRateLimited         = errors.New("rate limited")
	ErrGateway             = errors.New("gateway unavailable")
	ErrIdempotencyMismatch = errors.New("idempotency key was used for another request")
	ErrUnauthenticated     = errors.New("unauthenticated")
	ErrAlreadyExists       = errors.New("already exists")
	ErrForbidden           = errors.New("forbidden")

	errImpossibleMove = errors.New("impossible move")
	errStaleChange    = errors.New("attempt change built from a stale row")
)

type Error struct {
	Kind   error
	Reason reason.Reason
	Params reason.Params
	Fields []string
	Cause  error
}

func newError(kind error, r reason.Reason, params ...reason.Params) *Error {
	e := &Error{Kind: kind, Reason: r, Params: reason.Params{}}
	for _, p := range params {
		maps.Copy(e.Params, p)
	}
	return e
}

func invalid(r reason.Reason, params ...reason.Params) *Error {
	return newError(ErrInvalid, r, params...)
}

func invalidField(r reason.Reason, params reason.Params, fields ...string) *Error {
	e := newError(ErrInvalid, r, params)
	e.Fields = fields
	return e
}

func onField(err error, field string) error {
	var problem *Error
	if errors.As(err, &problem) {
		problem.Fields = []string{field}
	}
	return err
}

func conflict(r reason.Reason, params ...reason.Params) *Error {
	return newError(ErrConflict, r, params...)
}

func (e *Error) because(cause error) *Error {
	e.Cause = cause
	return e
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Kind.Error())
	b.WriteString(": ")
	b.WriteString(string(e.Reason))
	for _, k := range slices.Sorted(maps.Keys(e.Params)) {
		fmt.Fprintf(&b, " %s=%q", k, e.Params[k])
	}
	if e.Cause != nil {
		b.WriteString(": ")
		b.WriteString(e.Cause.Error())
	}
	return b.String()
}

func (e *Error) Unwrap() []error {
	if e.Cause == nil {
		return []error{e.Kind}
	}
	return []error{e.Kind, e.Cause}
}

type ActiveAttemptError struct {
	Attempt store.PaymentAttempt
}

func (e *ActiveAttemptError) Error() string {
	return fmt.Sprintf("attempt %s is already %s", publicid.Encode(publicid.Attempt, e.Attempt.ID), e.Attempt.Status)
}

func (e *ActiveAttemptError) Unwrap() error {
	return ErrConflict
}

func (e *ActiveAttemptError) Reason() reason.Reason {
	if e.Attempt.Status == store.PaymentAttemptStatusCapturing {
		return reason.PaymentProcessing
	}
	return reason.AttemptInProgress
}

func (e *ActiveAttemptError) Checkout() (*CheckoutAttempt, error) {
	return checkoutAttempt(toAttempt(e.Attempt))
}
