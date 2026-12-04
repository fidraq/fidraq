package payments

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

type Caller interface{ isCaller() }

type (
	Customer struct{ SessionID uuid.UUID }
	User     struct{ UserID uuid.UUID }
	Visitor  struct{}
)

func (Customer) isCaller() {}
func (User) isCaller()     {}
func (Visitor) isCaller()  {}

type callerKey struct{}

func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

func CallerFrom(ctx context.Context) (Caller, error) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	if !ok || c == nil {
		return nil, fmt.Errorf("%w: no caller in the request context", ErrUnauthenticated)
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

func userFrom(ctx context.Context) (User, error) {
	return callerAs[User](ctx)
}

func customerFrom(ctx context.Context) (Customer, error) {
	return callerAs[Customer](ctx)
}

func visitorFrom(ctx context.Context) (Visitor, error) {
	return callerAs[Visitor](ctx)
}
