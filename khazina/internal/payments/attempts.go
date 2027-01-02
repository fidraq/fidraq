package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const (
	attemptLifetime      = 15 * time.Minute
	maxAttemptsPerIntent = 10
	stuckAfter           = 2 * time.Minute
	noOutcomeFinalAfter  = 10 * time.Minute
	returnedAnswerWait   = 20 * time.Second
	returnedRecheck      = returnedAnswerWait / 2
	recordReturnWithin   = 10 * time.Second
)

type newAttempt struct {
	IntentID       uuid.UUID
	GatewayID      uuid.UUID
	Method         store.PaymentMethodType
	PayerIP        netip.Addr
	PayerUserAgent string
	IdempotencyKey string
	Details        []byte
	Customer       CustomerDetails
	RequestHash    []byte
}

type keyUsedError struct {
	Attempt store.PaymentAttempt
}

func (e *keyUsedError) Error() string {
	return fmt.Sprintf("the idempotency key already made attempt %s", e.Attempt.ID)
}

type call struct {
	start   bool
	attempt store.PaymentAttempt
	adapter gateway.Adapter
	input   gateway.Attempt
}

func (c *core) insertAttempt(ctx context.Context, in newAttempt) (store.PaymentAttempt, error) {
	var inserted store.PaymentAttempt
	err := c.inIntent(ctx, in.IntentID, func(l *locked) error {
		var err error
		inserted, err = l.insert(ctx, in)
		return err
	})
	return inserted, err
}

func (c *core) takeOver(ctx context.Context, otherID uuid.UUID, in newAttempt) (store.PaymentAttempt, error) {
	var inserted store.PaymentAttempt
	err := c.inIntent(ctx, in.IntentID, func(l *locked) error {
		if err := l.unusedKey(in.IdempotencyKey); err != nil {
			return err
		}
		other, err := l.attempt(otherID)
		if err != nil {
			return err
		}
		if isOpen(other.Status) {
			if _, err := l.write(ctx, cancellation(other, store.PaymentAttemptCancellationReasonCustomerCanceled)); err != nil {
				return err
			}
		}
		inserted, err = l.insert(ctx, in)
		return err
	})
	return inserted, err
}

func (l *locked) canInsert() error {
	if intentIsFinal(l.intent.Status) {
		return intentClosed(l.intent.Status)
	}
	if l.session != nil && l.session.Status != store.CheckoutSessionStatusOpen {
		return sessionClosed(l.session.Status)
	}
	if l.session != nil && !l.session.ExpiresAt.After(l.now) {
		return conflict(reason.SessionExpired)
	}
	if len(l.attempts) >= maxAttemptsPerIntent {
		return attemptsExhausted()
	}
	return nil
}

func (l *locked) unusedKey(key string) error {
	for _, a := range l.attempts {
		if a.IdempotencyKey == key {
			return &keyUsedError{Attempt: a}
		}
	}
	return nil
}

func (l *locked) customerFill(given CustomerDetails) (CustomerDetails, error) {
	if l.session == nil {
		return given, nil
	}
	return customerFill(sessionCustomer(*l.session), given)
}

func customerFill(locked, given CustomerDetails) (CustomerDetails, error) {
	var fill CustomerDetails
	var err error
	if fill.Name, err = fillField("customer_details.name", locked.Name, given.Name); err != nil {
		return fill, err
	}
	if fill.Phone, err = fillField("customer_details.phone", locked.Phone, given.Phone); err != nil {
		return fill, err
	}
	if fill.Email, err = fillField("customer_details.email", locked.Email, given.Email); err != nil {
		return fill, err
	}
	return fill, nil
}

func attemptsExhausted() *Error {
	return newError(ErrRateLimited, reason.AttemptsExhausted, reason.Params{"count": strconv.Itoa(maxAttemptsPerIntent)})
}

func fillField(field, locked, given string) (string, error) {
	switch {
	case locked == "":
		return given, nil
	case given != "" && given != locked:
		return "", invalidField(reason.FieldLocked, reason.Params{"field": field}, field)
	}
	return "", nil
}

func (l *locked) insert(ctx context.Context, in newAttempt) (store.PaymentAttempt, error) {
	if err := l.unusedKey(in.IdempotencyKey); err != nil {
		return store.PaymentAttempt{}, err
	}
	if err := l.canInsert(); err != nil {
		return store.PaymentAttempt{}, err
	}
	if a := l.active(); a != nil {
		return store.PaymentAttempt{}, &ActiveAttemptError{Attempt: *a}
	}
	fill, err := l.customerFill(in.Customer)
	if err != nil {
		return store.PaymentAttempt{}, err
	}
	g, err := l.q.ShareLockGateway(ctx, in.GatewayID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.PaymentAttempt{}, conflict(reason.GatewayInactive)
	} else if err != nil {
		return store.PaymentAttempt{}, fmt.Errorf("lock gateway: %w", err)
	}
	takes, err := l.q.GatewayTakesCurrency(ctx, store.GatewayTakesCurrencyParams{GatewayID: in.GatewayID, Currency: string(l.intent.Currency)})
	if err != nil {
		return store.PaymentAttempt{}, fmt.Errorf("check the gateway takes %s: %w", l.intent.Currency, err)
	}
	if !takes {
		return store.PaymentAttempt{}, conflict(reason.GatewayInactive)
	}
	expiresAt := l.now.Add(attemptLifetime)
	if l.session != nil && l.session.ExpiresAt.Before(expiresAt) {
		expiresAt = l.session.ExpiresAt
	}
	id := uuid.New()
	a, err := l.q.InsertPaymentAttempt(ctx, store.InsertPaymentAttemptParams{
		ID:                   id,
		AccountID:            l.intent.AccountID,
		Environment:          l.intent.Environment,
		PaymentIntentID:      l.intent.ID,
		GatewayID:            in.GatewayID,
		GatewayReference:     gatewayReference(g.Type, id),
		PaymentMethodType:    in.Method,
		PaymentMethodDetails: in.Details,
		PayerIP:              in.PayerIP,
		PayerUserAgent:       in.PayerUserAgent,
		IdempotencyKey:       in.IdempotencyKey,
		ExpiresAt:            expiresAt,
		CreatedAt:            l.now,
		CustomerName:         orNil(fill.Name),
		CustomerPhone:        orNil(fill.Phone),
		CustomerEmail:        orNil(fill.Email),
		RequestHash:          in.RequestHash,
	})
	if err != nil {
		return store.PaymentAttempt{}, fmt.Errorf("insert attempt: %w", err)
	}
	l.attempts = append(l.attempts, a)
	return a, l.follow(ctx)
}

func (c *core) start(ctx context.Context, attemptID uuid.UUID, in gateway.StartInput) (store.PaymentAttempt, error) {
	var claimed store.PaymentAttempt
	var won bool
	err := c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		claimed = current
		if current.Status != created || current.StartedAt != nil {
			return nil
		}
		var err error
		if !current.ExpiresAt.After(l.now) {
			claimed, err = l.write(ctx, timeUp(current))
			return err
		}
		claimed, err = l.q.MarkPaymentAttemptStarted(ctx, store.MarkPaymentAttemptStartedParams{ID: attemptID, StartedAt: &l.now, UpdatedAt: l.now})
		won = err == nil
		return err
	})
	if err != nil || !won {
		return claimed, err
	}

	cl, err := c.prepareCall(ctx, claimed)
	if err != nil {
		failedAttempt, failErr := c.afterAuthentication(ctx, call{start: true, attempt: claimed}, gateway.Step{}, err)
		return failedAttempt, errors.Join(newError(ErrGateway, reason.GatewayUnavailable).because(err), failErr)
	}
	cl.start = true
	step, err := cl.adapter.Start(tagged(ctx, claimed), cl.input, in)
	return c.afterAuthentication(ctx, cl, step, err)
}

func (c *core) recordReturn(ctx context.Context, attemptID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordReturnWithin)
	defer cancel()
	return c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		p, ok := bankReturn(current, l.now)
		if !ok || !current.ExpiresAt.After(l.now) {
			return nil
		}
		a, err := l.write(ctx, p)
		if err != nil {
			return err
		}
		return l.queue(ctx, CheckAttemptArgs{AttemptID: a.ID, AfterReturn: true}, l.now.Add(returnedRecheck))
	})
}

func (c *core) resume(ctx context.Context, attemptID uuid.UUID, by resumer) (store.PaymentAttempt, error) {
	var a store.PaymentAttempt
	var waiting, left time.Duration
	err := c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		a = current
		left = current.ExpiresAt.Sub(l.now)
		if wait, ok := deviceCheckWait(current); ok && by == resumedByServer && l.now.Before(current.UpdatedAt.Add(wait)) {
			waiting = current.UpdatedAt.Add(wait).Sub(l.now)
			return nil
		}
		if !isOpen(current.Status) || current.ExpiresAt.After(l.now) {
			return nil
		}
		var err error
		a, err = l.write(ctx, timeUp(current))
		return err
	})
	if err != nil {
		return a, err
	}
	if waiting > 0 {
		return a, stillChecking{left: waiting}
	}
	if a.Status != requiresAction && a.Status != processing {
		return a, nil
	}
	cl, err := c.prepareCall(ctx, a)
	if err != nil {
		return a, err
	}
	asking, done := ctx, func() {}
	if backFromBank(a) {
		asking, done = context.WithTimeout(ctx, left)
	}
	defer done()
	step, err := cl.adapter.Continue(tagged(asking, a), cl.input)
	return c.afterAuthentication(ctx, cl, step, err)
}

func (c *core) afterAuthentication(ctx context.Context, cl call, step gateway.Step, callErr error) (store.PaymentAttempt, error) {
	asked := cl.attempt
	if callErr != nil && !cl.start {
		attemptLog(ctx, asked).Warn().Err(callErr).Msg("no answer from the gateway, the attempt stays open")
		return asked, newError(ErrGateway, reason.GatewayUnavailable).because(callErr)
	}
	a := asked
	var won bool
	err := c.inAttempt(ctx, asked.ID, func(l *locked, current store.PaymentAttempt) error {
		a = current
		logger := attemptLog(ctx, current)
		var p attemptChange
		var paidEarly bool
		var err error
		if callErr == nil {
			p, paidEarly, err = authenticationUpdate(current, step, l.now)
		}
		switch {
		case paidEarly && isOpen(current.Status):
			l.raise(alerts.Alert{Kind: alerts.PaidBeforeCapture, Message: "the gateway reported a payment before capture, left for reconcile", Fields: attemptFields(current), Err: err})
			a, err = l.write(ctx, p)
			return err
		case paidEarly && isEnded(current.Status):
			l.raise(alerts.Alert{Kind: alerts.CaptureAfterEnd, Message: "the gateway reported a payment for an attempt we had already ended", Fields: attemptFields(current), Err: err})
			return nil
		case !isOpen(current.Status):
			logger.Info().Str("status", string(current.Status)).Msg("answer for an attempt that already ended ignored")
			return nil
		case !current.ExpiresAt.After(l.now):
			a, err = l.write(ctx, timeUp(current))
			return err
		case final(p, callErr, err):
		case current.Version != asked.Version:
			logger.Info().Str("status", string(current.Status)).Msg("answer to an older version that settles nothing ignored")
			return nil
		case callErr == nil && err == nil && p.unchanged():
			return nil
		}
		if callErr != nil || err != nil {
			logger.Error().Err(errors.Join(callErr, err)).Msg("authentication failed before any money moved")
			p = processingError(current)
		}
		a, err = l.write(ctx, p)
		won = err == nil && a.Status == capturing
		return err
	})
	if err != nil || !won {
		return a, err
	}
	cl.attempt = a
	cl.input.GatewayData = a.GatewayData
	return c.charge(ctx, cl)
}

func final(p attemptChange, callErr, err error) bool {
	if callErr != nil || err != nil || p.next.Status == p.from.Status {
		return false
	}
	if p.next.Status == failed && ptr.Deref(p.next.FailureCode) == string(gateway.FailureProcessingError) {
		return false
	}
	return p.next.Status == capturing || isEnded(p.next.Status)
}

func authenticationUpdate(current store.PaymentAttempt, step gateway.Step, now time.Time) (attemptChange, bool, error) {
	c, err := stepUpdate(current, step, now)
	if err != nil && step.Status == gateway.StatusSucceeded {
		c = changeOf(current)
		c.next.Status = capturing
		c.next.NextAction = nil
		c.next.CapturingAt = &now
		return c, true, err
	}
	if err != nil {
		return c, false, err
	}
	if c.next.Status == succeeded {
		c.next.Status = capturing
		c.next.CapturingAt = &now
		return c, true, nil
	}
	if c.next.Status != current.Status && !canMove(current.Status, c.next.Status) {
		return c, false, fmt.Errorf("%w: gateway moved attempt %s from %s to %s", errImpossibleMove, current.ID, current.Status, c.next.Status)
	}
	if c.next.Status == capturing && step.Authentication == nil {
		return c, false, fmt.Errorf("gateway made attempt %s ready to charge without saying how it was authenticated", current.ID)
	}
	return c, false, nil
}

func (c *core) charge(ctx context.Context, cl call) (store.PaymentAttempt, error) {
	ctx = context.WithoutCancel(ctx)
	step, err := cl.adapter.Capture(tagged(ctx, cl.attempt), cl.input)
	if errors.Is(err, gateway.ErrNotSent) {
		return c.settleWithFailure(ctx, cl.attempt.ID, err)
	}
	if err != nil {
		attemptLog(ctx, cl.attempt).Warn().Err(err).Msg("capture outcome unknown, left for reconcile")
		return cl.attempt, nil
	}
	return c.settle(ctx, cl.attempt.ID, step)
}

func (c *core) reconcile(ctx context.Context, attemptID uuid.UUID) (store.PaymentAttempt, error) {
	a, err := c.load(ctx, attemptID)
	if err != nil {
		return a, err
	}
	if a.Status != capturing {
		return a, nil
	}
	now, err := c.now(ctx)
	if err != nil {
		return a, err
	}
	cl, err := c.prepareCall(ctx, a)
	if err != nil {
		return a, err
	}
	step, err := cl.adapter.Status(tagged(ctx, a), cl.input)
	if noOutcome(err) {
		return c.settleNoOutcome(ctx, attemptID, err)
	}
	if err != nil {
		return a, newError(ErrGateway, reason.GatewayUnavailable).because(err)
	}
	if step.Status == gateway.StatusFailed && now.Sub(*a.CapturingAt) < reconcileAfter {
		attemptLog(ctx, a).Info().Msg("the gateway reads a capture as failed while it may still be running, left for the next reconcile")
		return a, nil
	}
	return c.settle(ctx, attemptID, step)
}

func (c *core) settle(ctx context.Context, attemptID uuid.UUID, step gateway.Step) (store.PaymentAttempt, error) {
	var a store.PaymentAttempt
	err := c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		a = current
		logger := attemptLog(ctx, current)
		p, err := stepUpdate(current, step, l.now)
		if current.Status != capturing {
			if err != nil {
				logger.Warn().Err(err).Msg("unreadable answer for an attempt no longer capturing, ignored")
				return nil
			}
			if p.next.Status == succeeded && isEnded(current.Status) {
				l.raise(alerts.Alert{Kind: alerts.CaptureAfterEnd, Message: "the gateway charged an attempt we had already ended", Fields: attemptFields(current)})
			}
			return nil
		}
		if err != nil {
			logger.Error().Err(err).Msg("unreadable capture answer, left for reconcile")
			return nil
		}
		if p.next.Status == capturing {
			return nil
		}
		if p.next.Status != succeeded && p.next.Status != failed {
			logger.Error().Str("status", string(p.next.Status)).Msg("capture answered with an impossible status, left for reconcile")
			return nil
		}
		a, err = l.write(ctx, p)
		return err
	})
	return a, err
}

func (c *core) settleWithFailure(ctx context.Context, attemptID uuid.UUID, cause error) (store.PaymentAttempt, error) {
	var a store.PaymentAttempt
	err := c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		a = current
		if current.Status != capturing {
			return nil
		}
		attemptLog(ctx, current).Warn().Err(cause).Msg("capture never reached the gateway")
		change := processingError(current)
		change.next.CaptureSentAt = nil
		var err error
		a, err = l.write(ctx, change)
		return err
	})
	return a, err
}

func noOutcome(err error) bool {
	return errors.Is(err, gateway.ErrTransactionNotFound) || errors.Is(err, gateway.ErrOutcomeUnclear)
}

func (c *core) settleNoOutcome(ctx context.Context, attemptID uuid.UUID, cause error) (store.PaymentAttempt, error) {
	var a store.PaymentAttempt
	err := c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		a = current
		if current.Status != capturing || l.now.Sub(*current.CapturingAt) <= noOutcomeFinalAfter {
			return nil
		}
		if current.CaptureSentAt == nil {
			attemptLog(ctx, current).Warn().Err(cause).Msg("the gateway reported a payment we never captured and cannot confirm it now, a person decides")
			return nil
		}
		attemptLog(ctx, current).Warn().Err(cause).Msg("no outcome from the gateway after ten minutes, failing the attempt")
		var err error
		a, err = l.write(ctx, processingError(current))
		return err
	})
	return a, err
}

func (c *core) load(ctx context.Context, attemptID uuid.UUID) (store.PaymentAttempt, error) {
	a, err := c.queries.GetPaymentAttempt(ctx, attemptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, fmt.Errorf("get attempt: %w", err)
	}
	return a, nil
}

func (c *core) prepareCall(ctx context.Context, a store.PaymentAttempt) (call, error) {
	intent, err := c.queries.GetPaymentIntent(ctx, a.PaymentIntentID)
	if err != nil {
		return call{}, fmt.Errorf("get intent: %w", err)
	}
	g, err := c.queries.GetGateway(ctx, a.GatewayID)
	if err != nil {
		return call{}, fmt.Errorf("get gateway: %w", err)
	}
	adapter, err := c.gateways.Adapter(ctx, g)
	if err != nil {
		return call{}, fmt.Errorf("resolve gateway %s: %w", g.ID, err)
	}
	sessions, err := c.queries.ListCheckoutSessionsByPaymentIntentIDs(ctx, []uuid.UUID{a.PaymentIntentID})
	if err != nil {
		return call{}, fmt.Errorf("list sessions: %w", err)
	}
	var locked CustomerDetails
	if len(sessions) > 0 {
		locked = sessionCustomer(sessions[0])
	}
	who := payer(locked, attemptCustomer(a))
	return call{
		attempt: a,
		adapter: adapter,
		input: gateway.Attempt{
			ID:             a.ID,
			IntentID:       a.PaymentIntentID,
			AmountMinor:    intent.AmountMinor,
			Currency:       intent.Currency,
			Reference:      ptr.Deref(intent.ExternalID),
			GatewayData:    a.GatewayData,
			PayerIP:        a.PayerIP,
			PayerUserAgent: a.PayerUserAgent,
			Payer:          gateway.Payer{Name: who.Name, Email: who.Email, Phone: who.Phone},
		},
	}, nil
}

func attemptFields(a store.PaymentAttempt) map[string]string {
	return map[string]string{
		"attempt_id":  publicid.Encode(publicid.Attempt, a.ID),
		"intent_id":   publicid.Encode(publicid.Intent, a.PaymentIntentID),
		"gateway_id":  publicid.Encode(publicid.Gateway, a.GatewayID),
		"account_id":  a.AccountID.String(),
		"environment": string(a.Environment),
		"status":      string(a.Status),
	}
}

func tagged(ctx context.Context, a store.PaymentAttempt) context.Context {
	fields := attemptFields(a)
	trace.SpanFromContext(ctx).SetAttributes(
		attribute.String("fidraq.attempt_id", fields["attempt_id"]),
		attribute.String("fidraq.intent_id", fields["intent_id"]),
		attribute.String("fidraq.gateway_id", fields["gateway_id"]),
		attribute.String("fidraq.environment", fields["environment"]),
	)
	ctx = alerts.WithFields(ctx, fields)
	return gateway.WithTags(ctx, gateway.Tags{
		AccountID:   a.AccountID,
		Environment: gateway.Environment(a.Environment),
		GatewayID:   a.GatewayID,
		IntentID:    &a.PaymentIntentID,
		AttemptID:   &a.ID,
	})
}

func gatewayReference(t store.GatewayType, attemptID uuid.UUID) *string {
	if t == store.GatewayTypeMpgs {
		return ptr.To(mpgs.OrderID(attemptID))
	}
	return nil
}

type resumer int

const (
	resumedByServer resumer = iota
	resumedByCustomer
)

const deviceCheckGrace = 5 * time.Second

type stillChecking struct {
	left time.Duration
}

func (s stillChecking) Error() string {
	return fmt.Sprintf("the customer's device check has %s left", s.left)
}

func deviceCheckWait(a store.PaymentAttempt) (time.Duration, bool) {
	if a.Status != requiresAction || len(a.NextAction) == 0 {
		return 0, false
	}
	var n gateway.NextAction
	if err := json.Unmarshal(a.NextAction, &n); err != nil || n.DeviceCheck == nil {
		return 0, false
	}
	return n.DeviceCheck.WaitLimit, true
}
