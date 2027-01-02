package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

type GatewayResolver interface {
	Adapter(ctx context.Context, g store.Gateway) (gateway.Adapter, error)
	ClientAssets(g store.Gateway) (gateway.ClientAssets, error)
}

type core struct {
	db          *pgxpool.Pool
	queries     *store.Queries
	accounts    Accounts
	jobs        JobQueue
	gateways    GatewayResolver
	checkoutURL string
	secrets     clientSecrets
	events      EventRenderer
}

type locked struct {
	q        *store.Queries
	tx       pgx.Tx
	jobs     JobQueue
	raised   []alerts.Alert
	changed  []statusChange
	now      time.Time
	intent   store.PaymentIntent
	session  *store.CheckoutSession
	attempts []store.PaymentAttempt
}

func (c *core) inTx(ctx context.Context, fn func(q *store.Queries) error) error {
	return c.inTxWith(ctx, func(_ pgx.Tx, q *store.Queries) error { return fn(q) })
}

func (c *core) inTxWith(ctx context.Context, fn func(tx pgx.Tx, q *store.Queries) error) error {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := fn(tx, c.queries.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (c *core) inIntent(ctx context.Context, intentID uuid.UUID, fn func(l *locked) error) error {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)
	q := c.queries.WithTx(tx)

	intent, err := q.LockPaymentIntent(ctx, intentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock intent: %w", err)
	}
	now, err := q.NowAfterLocking(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	trace.SpanFromContext(ctx).SetAttributes(
		attribute.String("fidraq.intent_id", publicid.Encode(publicid.Intent, intent.ID)),
		attribute.String("fidraq.environment", string(intent.Environment)),
	)
	l := &locked{q: q, tx: tx, jobs: c.jobs, now: now, intent: intent}

	session, err := q.LockCheckoutSessionByPaymentIntent(ctx, intentID)
	switch {
	case err == nil:
		l.session = &session
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("lock session: %w", err)
	}

	l.attempts, err = q.LockPaymentAttempts(ctx, intentID)
	if err != nil {
		return fmt.Errorf("lock attempts: %w", err)
	}

	was := l.snapshot()
	if err := fn(l); err != nil {
		return err
	}
	if err := c.publish(ctx, l, was); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	recordChanges(ctx, l.changed, l.now)
	for _, a := range l.raised {
		alerts.Raise(ctx, a)
	}
	return nil
}

func (l *locked) raise(a alerts.Alert) {
	l.raised = append(l.raised, a)
}

func (c *core) inAttempt(ctx context.Context, attemptID uuid.UUID, fn func(l *locked, a store.PaymentAttempt) error) error {
	a, err := c.queries.GetPaymentAttempt(ctx, attemptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("get attempt: %w", err)
	}
	return c.inIntent(ctx, a.PaymentIntentID, func(l *locked) error {
		current, err := l.attempt(attemptID)
		if err != nil {
			return err
		}
		return fn(l, current)
	})
}

func (l *locked) attempt(id uuid.UUID) (store.PaymentAttempt, error) {
	for _, a := range l.attempts {
		if a.ID == id {
			return a, nil
		}
	}
	return store.PaymentAttempt{}, ErrNotFound
}

func (l *locked) active() *store.PaymentAttempt {
	for i := range l.attempts {
		if isActive(l.attempts[i].Status) {
			return &l.attempts[i]
		}
	}
	return nil
}

type attemptChange struct {
	from store.PaymentAttempt
	next store.UpdatePaymentAttemptParams
}

func (c attemptChange) unchanged() bool {
	was, next := changeOf(c.from).next, c.next
	if !sameJSON(was.GatewayData, next.GatewayData) || !sameJSON(was.NextAction, next.NextAction) || !sameJSON(was.PaymentMethodDetails, next.PaymentMethodDetails) {
		return false
	}
	was.GatewayData, was.NextAction, was.PaymentMethodDetails = nil, nil, nil
	next.GatewayData, next.NextAction, next.PaymentMethodDetails = nil, nil, nil
	return reflect.DeepEqual(was, next)
}

func sameJSON(a, b []byte) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func changeOf(a store.PaymentAttempt) attemptChange {
	return attemptChange{from: a, next: store.UpdatePaymentAttemptParams{
		ID:                   a.ID,
		Version:              a.Version,
		Status:               a.Status,
		CancellationReason:   a.CancellationReason,
		GatewayData:          a.GatewayData,
		NextAction:           a.NextAction,
		PaymentMethodDetails: a.PaymentMethodDetails,
		AuthenticationMethod: a.AuthenticationMethod,
		AuthenticationStatus: a.AuthenticationStatus,
		ECI:                  a.ECI,
		LiabilityShift:       a.LiabilityShift,
		FailureCode:          a.FailureCode,
		GatewayFailureCode:   a.GatewayFailureCode,
		CapturingAt:          a.CapturingAt,
		CaptureSentAt:        a.CaptureSentAt,
		ExpiresAt:            a.ExpiresAt,
	}}
}

func (l *locked) write(ctx context.Context, c attemptChange) (store.PaymentAttempt, error) {
	from, err := l.attempt(c.from.ID)
	if err != nil {
		return store.PaymentAttempt{}, err
	}
	p := c.next
	p.UpdatedAt = l.now
	if p.ID != from.ID || p.Version != from.Version || c.from.Version != from.Version {
		return store.PaymentAttempt{}, fmt.Errorf("%w: attempt %s changed from version %d, the row is at %d", errStaleChange, from.ID, c.from.Version, from.Version)
	}
	sameStatus := p.Status == from.Status
	if sameStatus && !isOpen(from.Status) || !sameStatus && !canMove(from.Status, p.Status) {
		return store.PaymentAttempt{}, fmt.Errorf("%w: attempt %s from %s to %s", errImpossibleMove, from.ID, from.Status, p.Status)
	}

	a, err := l.q.UpdatePaymentAttempt(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.PaymentAttempt{}, fmt.Errorf("%w: attempt %s moved past version %d", errStaleChange, from.ID, from.Version)
	}
	if err != nil {
		return store.PaymentAttempt{}, fmt.Errorf("update attempt: %w", err)
	}
	for i := range l.attempts {
		if l.attempts[i].ID == a.ID {
			l.attempts[i] = a
		}
	}
	if err := l.scheduleChecks(ctx, from, a); err != nil {
		return store.PaymentAttempt{}, err
	}
	l.changed = append(l.changed, statusChange{from: from, to: a})
	return a, l.follow(ctx)
}

func (l *locked) scheduleChecks(ctx context.Context, from, to store.PaymentAttempt) error {
	switch {
	case to.Status == capturing && from.Status != capturing:
		return l.queue(ctx, WatchCaptureArgs{AttemptID: to.ID}, l.now.Add(unresolvedAfter))
	case from.Status == capturing && to.Status == failed && to.CaptureSentAt != nil:
		return l.queue(ctx, RecheckCaptureArgs{AttemptID: to.ID}, l.now.Add(firstRecheck))
	}
	if wait, ok := deviceCheckWait(to); ok {
		if _, was := deviceCheckWait(from); !was {
			return l.queue(ctx, CheckAttemptArgs{AttemptID: to.ID}, l.now.Add(wait+deviceCheckGrace))
		}
	}
	return nil
}

func (l *locked) queue(ctx context.Context, args jobArgs, at time.Time) error {
	opts := args.InsertOpts()
	opts.ScheduledAt = at
	if _, err := l.jobs.InsertTx(ctx, l.tx, args, &opts); err != nil {
		return fmt.Errorf("schedule %s: %w", args.Kind(), err)
	}
	return nil
}

func (l *locked) follow(ctx context.Context) error {
	if intentIsFinal(l.intent.Status) {
		return nil
	}
	next := intentFollows(l.attempts)
	if next == l.intent.Status {
		return nil
	}
	if err := l.writeIntent(ctx, func(p *store.UpdatePaymentIntentStatusParams) {
		p.Status = next
		if next == store.PaymentIntentStatusSucceeded {
			p.SucceededAt = &l.now
		}
	}); err != nil {
		return err
	}
	if next == store.PaymentIntentStatusSucceeded && l.session != nil {
		return l.writeSession(ctx, store.CheckoutSessionStatusComplete)
	}
	return nil
}

func (l *locked) writeIntent(ctx context.Context, change func(*store.UpdatePaymentIntentStatusParams)) error {
	p := store.UpdatePaymentIntentStatusParams{
		ID:                 l.intent.ID,
		Status:             l.intent.Status,
		CancellationReason: l.intent.CancellationReason,
		SucceededAt:        l.intent.SucceededAt,
		CanceledAt:         l.intent.CanceledAt,
	}
	change(&p)
	p.ID = l.intent.ID
	p.UpdatedAt = l.now
	intent, err := l.q.UpdatePaymentIntentStatus(ctx, p)
	if err != nil {
		return fmt.Errorf("update intent: %w", err)
	}
	l.intent = intent
	return nil
}

func (l *locked) endIntent(ctx context.Context, reason store.PaymentIntentCancellationReason) error {
	return l.writeIntent(ctx, func(p *store.UpdatePaymentIntentStatusParams) {
		p.Status = store.PaymentIntentStatusCanceled
		p.CancellationReason = &reason
		p.CanceledAt = &l.now
	})
}

func (l *locked) writeSession(ctx context.Context, status store.CheckoutSessionStatus) error {
	p := store.UpdateCheckoutSessionStatusParams{
		ID:          l.session.ID,
		Status:      status,
		CompletedAt: l.session.CompletedAt,
		CanceledAt:  l.session.CanceledAt,
		UpdatedAt:   l.now,
	}
	switch status {
	case store.CheckoutSessionStatusComplete:
		p.CompletedAt = &l.now
	case store.CheckoutSessionStatusCanceled:
		p.CanceledAt = &l.now
	}
	session, err := l.q.UpdateCheckoutSessionStatus(ctx, p)
	if err != nil {
		return fmt.Errorf("update session: %w", err)
	}
	l.session = &session
	return nil
}

func attemptLog(ctx context.Context, a store.PaymentAttempt) *zerolog.Logger {
	logger := log.Ctx(ctx).With().
		Str("attempt_id", a.ID.String()).
		Str("intent_id", a.PaymentIntentID.String()).
		Str("account_id", a.AccountID.String()).
		Str("gateway_id", a.GatewayID.String()).
		Logger()
	return &logger
}
