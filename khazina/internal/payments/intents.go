package payments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

const (
	maxUserAgent      = 1000
	maxAcceptHeader   = 2048
	maxLanguage       = 35
	maxScreenSide     = 100000
	maxColorDepth     = 64
	maxTimeZoneOffset = 14 * 60
	idempotencyIndex  = "payment_attempts_idempotency_key"
)

var (
	idempotencyKey = regexp.MustCompile(`^[!-~]{1,64}$`)
	cardToken      = regexp.MustCompile(`^[!-~]{1,256}$`)
)

type (
	GetPaymentIntentRequest struct {
		ID uuid.UUID
	}
	ListPaymentIntentsRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		Status      *store.PaymentIntentStatus
		ExternalID  string
		Page        Page
	}
	CancelPaymentIntentRequest struct {
		ID uuid.UUID
	}
	CreateAttemptRequest struct {
		IntentID       uuid.UUID
		IdempotencyKey string
		Method         gateway.MethodType
		CardToken      string
		Browser        gateway.Browser
		Customer       CustomerDetails
		TakeOver       *uuid.UUID
		PayerIP        netip.Addr
		PayerUserAgent string
	}
	GetAttemptRequest struct {
		ID uuid.UUID
	}
	ContinueAttemptRequest struct {
		ID uuid.UUID
	}
	CancelAttemptRequest struct {
		ID uuid.UUID
	}
	ListAttemptsRequest struct {
		IntentID uuid.UUID
	}
	ListGatewayRequestsRequest struct {
		IntentID uuid.UUID
		Page     Page
	}
)

type Intents struct {
	c *core
}

func (i *Intents) Get(ctx context.Context, r GetPaymentIntentRequest) (*PaymentIntent, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := i.c.intentFor(ctx, user, r.ID)
	if err != nil {
		return nil, err
	}
	intents := []PaymentIntent{toIntent(row)}
	if err := i.c.withPayers(ctx, intents); err != nil {
		return nil, err
	}
	return &intents[0], nil
}

func (i *Intents) List(ctx context.Context, r ListPaymentIntentsRequest) ([]PaymentIntent, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return nil, err
	}
	size, err := r.Page.size()
	if err != nil {
		return nil, err
	}
	status := store.NullPaymentIntentStatus{}
	if r.Status != nil {
		if !r.Status.Valid() {
			return nil, fmt.Errorf("%w: unknown status %q", ErrInvalid, *r.Status)
		}
		status = store.NullPaymentIntentStatus{PaymentIntentStatus: *r.Status, Valid: true}
	}
	externalID, err := validText("the external id", r.ExternalID, maxExternalID)
	if err != nil {
		return nil, err
	}
	beforeAt, beforeID := r.Page.before()
	rows, err := i.c.queries.ListPaymentIntentsForUser(ctx, store.ListPaymentIntentsForUserParams{
		AccountID:       r.AccountID,
		Environment:     r.Environment,
		UserID:          user.UserID,
		Status:          status,
		ExternalID:      orNil(externalID),
		BeforeCreatedAt: beforeAt,
		BeforeID:        beforeID,
		PageSize:        size,
	})
	if err != nil {
		return nil, fmt.Errorf("list intents: %w", err)
	}
	out := make([]PaymentIntent, 0, len(rows))
	for _, row := range rows {
		out = append(out, toIntent(row))
	}
	if err := i.c.withPayers(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (i *Intents) Cancel(ctx context.Context, r CancelPaymentIntentRequest) (*PaymentIntent, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := i.c.intentFor(ctx, user, r.ID)
	if err != nil {
		return nil, err
	}
	if err := i.c.cancelIntent(ctx, row.ID); err != nil {
		return nil, err
	}
	return i.Get(ctx, GetPaymentIntentRequest(r))
}

func (i *Intents) CreateAttempt(ctx context.Context, r CreateAttemptRequest) (*CheckoutAttempt, error) {
	customer, err := customerFrom(ctx)
	if err != nil {
		return nil, err
	}
	intent, err := i.c.intentFor(ctx, customer, r.IntentID)
	if err != nil {
		return nil, err
	}
	r, err = r.validate()
	if err != nil {
		return nil, err
	}
	hash, err := r.hash()
	if err != nil {
		return nil, err
	}
	if earlier, err := i.c.byIdempotencyKey(ctx, intent, r.IdempotencyKey, hash); !errors.Is(err, ErrNotFound) {
		return checkoutAttempt(earlier, err)
	}
	row, err := i.c.sessionFor(ctx, customer, customer.SessionID)
	if err != nil {
		return nil, err
	}
	session, err := i.c.current(ctx, row)
	if err != nil {
		return nil, err
	}
	if err := payable(session); err != nil {
		return nil, err
	}
	if _, err := customerFill(session.Customer, r.Customer); err != nil {
		return nil, err
	}
	if err := i.c.worthInspecting(ctx, intent.ID, r.TakeOver); err != nil {
		return nil, err
	}
	g, err := i.c.payableGateway(ctx, intent.AccountID, intent.Environment, intent.Currency)
	if err != nil {
		return nil, err
	}
	details, err := i.c.inspect(ctx, g, intent, r.CardToken)
	if err != nil {
		return nil, err
	}
	in := newAttempt{
		IntentID:       intent.ID,
		GatewayID:      g.ID,
		Method:         store.PaymentMethodType(r.Method),
		PayerIP:        r.PayerIP,
		PayerUserAgent: r.PayerUserAgent,
		IdempotencyKey: r.IdempotencyKey,
		Details:        details,
		Customer:       r.Customer,
		RequestHash:    hash,
	}
	var inserted store.PaymentAttempt
	if r.TakeOver != nil {
		inserted, err = i.c.takeOver(ctx, *r.TakeOver, in)
	} else {
		inserted, err = i.c.insertAttempt(ctx, in)
	}
	var used *keyUsedError
	if errors.As(err, &used) {
		return checkoutAttempt(sameRequest(used.Attempt, intent, r.IdempotencyKey, hash))
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == idempotencyIndex {
		return checkoutAttempt(i.c.byIdempotencyKey(ctx, intent, r.IdempotencyKey, hash))
	}
	if err != nil {
		return nil, err
	}
	started, err := i.c.start(ctx, inserted.ID, gateway.StartInput{
		Token:     r.CardToken,
		ReturnURL: i.c.returnURL(customer.SessionID, inserted.ID),
		Browser:   r.Browser,
	})
	if err != nil {
		return nil, err
	}
	return checkoutAttempt(toAttempt(started))
}

func checkoutAttempt(a *Attempt, err error) (*CheckoutAttempt, error) {
	if err != nil {
		return nil, err
	}
	return a.forCheckout(), nil
}

func (r CreateAttemptRequest) hash() ([]byte, error) {
	raw, err := json.Marshal(struct {
		Method   gateway.MethodType
		Token    string
		TakeOver *uuid.UUID
		Customer CustomerDetails
	}{r.Method, r.CardToken, r.TakeOver, r.Customer})
	if err != nil {
		return nil, fmt.Errorf("fingerprint the request: %w", err)
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}

func (r CreateAttemptRequest) validate() (CreateAttemptRequest, error) {
	b := r.Browser
	switch {
	case !idempotencyKey.MatchString(r.IdempotencyKey):
		return r, fmt.Errorf("%w: the idempotency key must be 1 to 64 printable ASCII characters without spaces", ErrInvalid)
	case r.Method != gateway.MethodCard:
		return r, fmt.Errorf("%w: payment method %q is not offered", ErrInvalid, r.Method)
	case !cardToken.MatchString(r.CardToken):
		return r, fmt.Errorf("%w: a card payment needs the card form's token", ErrInvalid)
	case !r.PayerIP.IsValid():
		return r, fmt.Errorf("%w: the payer's IP address is unknown", ErrInvalid)
	case b.ScreenWidth < 0 || b.ScreenWidth > maxScreenSide || b.ScreenHeight < 0 || b.ScreenHeight > maxScreenSide:
		return r, fmt.Errorf("%w: the screen size must be 0 to %d pixels a side", ErrInvalid, maxScreenSide)
	case b.ColorDepth < 0 || b.ColorDepth > maxColorDepth:
		return r, fmt.Errorf("%w: the color depth must be 0 to %d bits", ErrInvalid, maxColorDepth)
	case b.TimeZoneOffset < -maxTimeZoneOffset || b.TimeZoneOffset > maxTimeZoneOffset:
		return r, fmt.Errorf("%w: the time zone offset must be within %d minutes", ErrInvalid, maxTimeZoneOffset)
	}
	var err error
	if r.PayerUserAgent, err = validText("the user agent", r.PayerUserAgent, maxUserAgent); err != nil {
		return r, err
	}
	if r.Browser.AcceptHeader, err = validText("the accept header", b.AcceptHeader, maxAcceptHeader); err != nil {
		return r, err
	}
	if r.Browser.Language, err = validText("the browser language", b.Language, maxLanguage); err != nil {
		return r, err
	}
	if r.Customer, err = r.Customer.clean(); err != nil {
		return r, err
	}
	return r, nil
}

func (c *core) worthInspecting(ctx context.Context, intentID uuid.UUID, takeOver *uuid.UUID) error {
	attempts, err := c.queries.ListPaymentAttempts(ctx, intentID)
	if err != nil {
		return fmt.Errorf("list attempts: %w", err)
	}
	if len(attempts) >= maxAttemptsPerIntent {
		return fmt.Errorf("%w: intent %s has used all %d attempts", ErrRateLimited, intentID, maxAttemptsPerIntent)
	}
	if takeOver != nil {
		return nil
	}
	active, err := c.activeRow(ctx, intentID)
	if err != nil || active == nil {
		return err
	}
	return &ActiveAttemptError{Attempt: *active}
}

func (c *core) byIdempotencyKey(ctx context.Context, intent store.PaymentIntent, key string, hash []byte) (*Attempt, error) {
	row, err := c.queries.GetPaymentAttemptByIdempotencyKey(ctx, store.GetPaymentAttemptByIdempotencyKeyParams{
		AccountID:      intent.AccountID,
		Environment:    intent.Environment,
		IdempotencyKey: key,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get attempt by idempotency key: %w", err)
	}
	return sameRequest(row, intent, key, hash)
}

func sameRequest(row store.PaymentAttempt, intent store.PaymentIntent, key string, hash []byte) (*Attempt, error) {
	if row.PaymentIntentID != intent.ID || !bytes.Equal(row.RequestHash, hash) {
		return nil, fmt.Errorf("%w: key %q", ErrIdempotencyMismatch, key)
	}
	return toAttempt(row)
}

func (c *core) inspect(ctx context.Context, g store.Gateway, intent store.PaymentIntent, token string) ([]byte, error) {
	adapter, err := c.gateways.Adapter(ctx, g)
	if err != nil {
		return nil, fmt.Errorf("resolve gateway %s: %w", g.ID, err)
	}
	details, err := adapter.Inspect(gateway.WithTags(ctx, gateway.Tags{
		AccountID:   intent.AccountID,
		Environment: gateway.Environment(intent.Environment),
		GatewayID:   g.ID,
		IntentID:    &intent.ID,
	}), gateway.Intent{ID: intent.ID, AmountMinor: intent.AmountMinor, Currency: intent.Currency}, token)
	if errors.Is(err, gateway.ErrInvalidToken) {
		return nil, fmt.Errorf("%w: the card form's token was refused: %w", ErrInvalid, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: check the card: %w", ErrGateway, err)
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return nil, fmt.Errorf("encode payment method details: %w", err)
	}
	return raw, nil
}

func (c *core) returnURL(sessionID, attemptID uuid.UUID) string {
	return c.checkoutURL + "/c/" + publicid.Encode(publicid.Session, sessionID) + "/attempts/" + publicid.Encode(publicid.Attempt, attemptID) + "/return"
}

func (i *Intents) GetAttempt(ctx context.Context, r GetAttemptRequest) (*CheckoutAttempt, error) {
	customer, err := customerFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := i.c.attemptFor(ctx, customer, r.ID)
	if err != nil {
		return nil, err
	}
	row, err = i.c.currentAttempt(ctx, row)
	if err != nil {
		return nil, err
	}
	return checkoutAttempt(toAttempt(row))
}

func (i *Intents) ContinueAttempt(ctx context.Context, r ContinueAttemptRequest) (*CheckoutAttempt, error) {
	customer, err := customerFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := i.c.attemptFor(ctx, customer, r.ID)
	if err != nil {
		return nil, err
	}
	row, err = i.c.resume(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	return checkoutAttempt(toAttempt(row))
}

func (i *Intents) CancelAttempt(ctx context.Context, r CancelAttemptRequest) (*CheckoutAttempt, error) {
	customer, err := customerFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := i.c.attemptFor(ctx, customer, r.ID)
	if err != nil {
		return nil, err
	}
	row, err = i.c.cancelAttempt(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	return checkoutAttempt(toAttempt(row))
}

func (i *Intents) ListAttempts(ctx context.Context, r ListAttemptsRequest) ([]Attempt, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	intent, err := i.c.intentFor(ctx, user, r.IntentID)
	if err != nil {
		return nil, err
	}
	rows, err := i.c.queries.ListPaymentAttempts(ctx, intent.ID)
	if err != nil {
		return nil, fmt.Errorf("list attempts: %w", err)
	}
	out := make([]Attempt, 0, len(rows))
	for _, row := range rows {
		a, err := toAttempt(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, nil
}

func (i *Intents) ListGatewayRequests(ctx context.Context, r ListGatewayRequestsRequest) ([]GatewayRequest, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	intent, err := i.c.intentFor(ctx, user, r.IntentID)
	if err != nil {
		return nil, err
	}
	size, err := r.Page.size()
	if err != nil {
		return nil, err
	}
	beforeAt, beforeID := r.Page.before()
	rows, err := i.c.queries.ListGatewayRequestsForPaymentIntent(ctx, store.ListGatewayRequestsForPaymentIntentParams{
		PaymentIntentID: &intent.ID,
		BeforeStartedAt: beforeAt,
		BeforeID:        beforeID,
		PageSize:        size,
	})
	if err != nil {
		return nil, fmt.Errorf("list gateway requests: %w", err)
	}
	out := make([]GatewayRequest, 0, len(rows))
	for _, row := range rows {
		out = append(out, toGatewayRequest(row))
	}
	return out, nil
}
