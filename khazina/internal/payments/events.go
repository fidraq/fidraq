package payments

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/webhooks"
)

const (
	EventIntentSucceeded  = "payment_intent.succeeded"
	EventIntentFailed     = "payment_intent.payment_failed"
	EventIntentCanceled   = "payment_intent.canceled"
	EventSessionCompleted = "checkout_session.completed"
	EventSessionExpired   = "checkout_session.expired"
	EventSessionCanceled  = "checkout_session.canceled"
	EventsKept            = 30 * 24 * time.Hour
	errNoRendererMessage  = "payments needs an event renderer to write events"
)

var EventTypes = []string{EventIntentSucceeded, EventIntentFailed, EventIntentCanceled, EventSessionCompleted, EventSessionExpired, EventSessionCanceled}

type Event struct {
	ID          uuid.UUID
	Type        string
	AccountID   uuid.UUID
	Environment store.Environment
	CreatedAt   time.Time
	Intent      *PaymentIntent
	Session     *CheckoutSession
}

type EventRenderer interface {
	Render(Event) ([]byte, error)
}

type before struct {
	intent  store.PaymentIntentStatus
	session store.CheckoutSessionStatus
}

func (l *locked) snapshot() before {
	b := before{intent: l.intent.Status}
	if l.session != nil {
		b.session = l.session.Status
	}
	return b
}

func (l *locked) happened(was before) []string {
	var types []string
	for _, c := range l.changed {
		if c.to.Status == failed && c.from.Status != failed {
			types = append(types, EventIntentFailed)
		}
	}
	if l.intent.Status != was.intent {
		switch l.intent.Status {
		case store.PaymentIntentStatusSucceeded:
			types = append(types, EventIntentSucceeded)
		case store.PaymentIntentStatusCanceled:
			types = append(types, EventIntentCanceled)
		}
	}
	if l.session != nil && l.session.Status != was.session {
		switch l.session.Status {
		case store.CheckoutSessionStatusComplete:
			types = append(types, EventSessionCompleted)
		case store.CheckoutSessionStatusExpired:
			types = append(types, EventSessionExpired)
		case store.CheckoutSessionStatusCanceled:
			types = append(types, EventSessionCanceled)
		}
	}
	return types
}

func (c *core) publish(ctx context.Context, l *locked, was before) error {
	types := l.happened(was)
	if len(types) == 0 {
		return nil
	}
	if c.events == nil {
		return errors.New(errNoRendererMessage)
	}
	intent := toIntent(l.intent)
	intent.Payer = payer(l.sessionCustomer(), l.latestCustomer())
	for _, t := range types {
		e := Event{ID: uuid.New(), Type: t, AccountID: l.intent.AccountID, Environment: l.intent.Environment, CreatedAt: l.now}
		if strings.HasPrefix(t, "checkout_session.") {
			s := c.toSession(*l.session, l.intent)
			s.Intent = intent
			s.ClientSecret = ""
			e.Session = &s
		} else {
			e.Intent = &intent
		}
		if err := c.write(ctx, l, e); err != nil {
			return err
		}
	}
	return nil
}

func (l *locked) sessionCustomer() CustomerDetails {
	if l.session == nil {
		return CustomerDetails{}
	}
	return sessionCustomer(*l.session)
}

func (l *locked) latestCustomer() CustomerDetails {
	var latest *store.PaymentAttempt
	for i := range l.attempts {
		if latest == nil || l.attempts[i].CreatedAt.After(latest.CreatedAt) {
			latest = &l.attempts[i]
		}
	}
	if latest == nil {
		return CustomerDetails{}
	}
	return attemptCustomer(*latest)
}

func (c *core) write(ctx context.Context, l *locked, e Event) error {
	data, err := c.events.Render(e)
	if err != nil {
		return fmt.Errorf("render %s: %w", e.Type, err)
	}
	if _, err := l.q.CreateEvent(ctx, store.CreateEventParams{ID: e.ID, AccountID: e.AccountID, Environment: e.Environment, Type: e.Type, Data: data, CreatedAt: e.CreatedAt}); err != nil {
		return fmt.Errorf("write %s: %w", e.Type, err)
	}
	endpoints, err := l.q.ListEndpointsForEvent(ctx, store.ListEndpointsForEventParams{AccountID: e.AccountID, Environment: e.Environment, Type: e.Type})
	if err != nil {
		return fmt.Errorf("find webhook endpoints: %w", err)
	}
	for _, endpoint := range endpoints {
		id, err := l.q.CreateWebhookDelivery(ctx, store.CreateWebhookDeliveryParams{EventID: e.ID, EndpointID: endpoint, AccountID: e.AccountID, Environment: e.Environment, CreatedAt: e.CreatedAt})
		if err != nil {
			return fmt.Errorf("make a webhook delivery: %w", err)
		}
		if err := webhooks.Enqueue(ctx, l.jobs, l.tx, webhooks.DeliverArgs{DeliveryID: id, Attempt: 1}, webhooks.DeliverArgs{}.InsertOpts()); err != nil {
			return err
		}
	}
	return nil
}
