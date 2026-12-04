package payments

import (
	"errors"
	"fmt"

	"github.com/fidraq/fidraq/khazina/internal/store"
)

var (
	ErrInvalid             = errors.New("invalid")
	ErrNotFound            = errors.New("not found")
	ErrConflict            = errors.New("conflict")
	ErrRateLimited         = errors.New("rate limited")
	ErrGateway             = errors.New("gateway unavailable")
	ErrIdempotencyMismatch = errors.New("idempotency key was used for another request")
	ErrUnauthenticated     = errors.New("unauthenticated")

	errImpossibleMove = errors.New("impossible move")
)

type ActiveAttemptError struct {
	Attempt store.PaymentAttempt
}

func (e *ActiveAttemptError) Error() string {
	return fmt.Sprintf("attempt %s is already %s", e.Attempt.ID, e.Attempt.Status)
}

func (e *ActiveAttemptError) Unwrap() error {
	return ErrConflict
}
