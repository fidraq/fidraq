package payments

import (
	"errors"
	"fmt"

	"github.com/fidraq/fidraq/khazina/internal/store"
)

var (
	ErrInvalid     = errors.New("invalid")
	ErrNotFound    = errors.New("not found")
	ErrConflict    = errors.New("conflict")
	ErrRateLimited = errors.New("rate limited")
	ErrGateway     = errors.New("gateway unavailable")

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
