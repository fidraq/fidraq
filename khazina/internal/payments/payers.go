package payments

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
)

func (c *core) withPayers(ctx context.Context, intents []PaymentIntent) error {
	ids := make([]uuid.UUID, 0, len(intents))
	for _, i := range intents {
		ids = append(ids, i.ID)
	}
	sessions, err := c.queries.ListCheckoutSessionsByPaymentIntentIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("list sessions: %w", err)
	}
	attempts, err := c.queries.ListPaymentAttemptsByIntentIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("list attempts: %w", err)
	}
	locked := make(map[uuid.UUID]CustomerDetails, len(sessions))
	for _, s := range sessions {
		locked[s.PaymentIntentID] = sessionCustomer(s)
	}
	entered := make(map[uuid.UUID]CustomerDetails, len(intents))
	for _, a := range attempts {
		entered[a.PaymentIntentID] = attemptCustomer(a)
	}
	for i := range intents {
		intents[i].Payer = payer(locked[intents[i].ID], entered[intents[i].ID])
	}
	return nil
}

func payer(locked, entered CustomerDetails) CustomerDetails {
	out := locked
	if out.Name == "" {
		out.Name = entered.Name
	}
	if out.Phone == "" {
		out.Phone = entered.Phone
	}
	if out.Email == "" {
		out.Email = entered.Email
	}
	return out
}

func sessionCustomer(s store.CheckoutSession) CustomerDetails {
	return CustomerDetails{Name: ptr.Deref(s.CustomerName), Phone: ptr.Deref(s.CustomerPhone), Email: ptr.Deref(s.CustomerEmail)}
}

func attemptCustomer(a store.PaymentAttempt) CustomerDetails {
	return CustomerDetails{Name: ptr.Deref(a.CustomerName), Phone: ptr.Deref(a.CustomerPhone), Email: ptr.Deref(a.CustomerEmail)}
}
