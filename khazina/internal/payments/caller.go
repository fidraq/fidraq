package payments

import (
	"context"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

type Caller interface{ isCaller() }

type (
	Customer struct {
		SessionID uuid.UUID
		Origin    string
		Key       CustomerKey
	}
	PublishableKey struct {
		AccountID   uuid.UUID
		Environment store.Environment
	}
	OwnPage struct{}
	User    struct{ UserID uuid.UUID }
	APIKey  struct {
		KeyID       uuid.UUID
		AccountID   uuid.UUID
		Environment store.Environment
	}
	Visitor struct{}
)

type CustomerKey interface{ isCustomerKey() }

func (PublishableKey) isCustomerKey() {}
func (OwnPage) isCustomerKey()        {}

type Merchant interface {
	Caller
	reaches(env store.Environment) bool
}

func (Customer) isCaller() {}
func (User) isCaller()     {}
func (APIKey) isCaller()   {}
func (Visitor) isCaller()  {}

func (User) reaches(store.Environment) bool { return true }

func (k APIKey) reaches(env store.Environment) bool { return env == k.Environment }

type callerKey struct{}

func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

func CallerFrom(ctx context.Context) (Caller, error) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	if !ok || c == nil {
		return nil, newError(ErrUnauthenticated, reason.Unauthenticated)
	}
	return c, nil
}

func callerAs[T Caller](ctx context.Context) (T, error) {
	var zero T
	c, err := CallerFrom(ctx)
	if err != nil {
		return zero, err
	}
	t, ok := c.(T)
	if !ok {
		return zero, ErrNotFound
	}
	return t, nil
}

func merchantFrom(ctx context.Context) (Merchant, error) {
	return callerAs[Merchant](ctx)
}

func customerFrom(ctx context.Context) (Customer, error) {
	return callerAs[Customer](ctx)
}

func visitorFrom(ctx context.Context) (Visitor, error) {
	return callerAs[Visitor](ctx)
}
