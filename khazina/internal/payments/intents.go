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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/idempotency"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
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
	cardToken = regexp.MustCompile(`^[!-~]{1,256}$`)
)

type (
	GetPaymentIntentRequest struct {
		ID uuid.UUID
	}
	ListPaymentIntentsRequest struct {
		AccountID      uuid.UUID
		Environment    store.Environment
		Statuses       []store.PaymentIntentStatus
		ExternalID     string
		PayerEmail     string
		Amount         string
		Currency       string
		NeedsAttention bool
		Page           Page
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
	RecordReturnRequest struct {
		ID uuid.UUID
	}
	CancelAttemptRequest struct {
		ID uuid.UUID
	}
	ListAttemptsRequest struct {
		IntentID uuid.UUID
		Page     Page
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
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := i.c.intentFor(ctx, merchant, r.ID, identity.ViewPayments)
	if err != nil {
		return nil, err
	}
	rows, err := i.c.withDueIntentsExpired(ctx, []store.PaymentIntent{row})
	if err != nil {
		return nil, err
	}
	intents := []PaymentIntent{toIntent(rows[0])}
	if err := i.c.withPayers(ctx, intents); err != nil {
		return nil, err
	}
	return &intents[0], nil
}

func (i *Intents) List(ctx context.Context, r ListPaymentIntentsRequest) (List[PaymentIntent], error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return List[PaymentIntent]{}, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return List[PaymentIntent]{}, err
	}
	size, err := r.Page.size()
	if err != nil {
		return List[PaymentIntent]{}, err
	}
	statuses := make([]string, 0, len(r.Statuses))
	for _, status := range r.Statuses {
		if !status.Valid() {
			return List[PaymentIntent]{}, invalid(reason.StatusUnknown, reason.Params{"status": string(status)})
		}
		statuses = append(statuses, string(status))
	}
	externalID, err := validText("external_id", r.ExternalID, maxExternalID)
	if err != nil {
		return List[PaymentIntent]{}, err
	}
	filters, err := i.c.intentFilters(ctx, r)
	if err != nil {
		return List[PaymentIntent]{}, err
	}
	beforeAt, beforeID := r.Page.before()
	scope, err := i.c.scope(ctx, merchant, r.Environment)
	if err != nil {
		return List[PaymentIntent]{}, err
	}
	rows, err := i.c.queries.ListPaymentIntentsInScope(ctx, store.ListPaymentIntentsInScopeParams{
		AccountID:       r.AccountID,
		Environment:     r.Environment,
		AccountIDs:      scope.AccountIDs(identity.ViewPayments),
		Statuses:        statuses,
		ExternalID:      orNil(externalID),
		Currency:        filters.currency,
		AmountMinor:     filters.amount,
		PayerEmail:      filters.email,
		AttentionSince:  filters.attention.since,
		StuckBefore:     filters.attention.stuckBefore,
		AttentionNow:    filters.attention.now,
		BeforeCreatedAt: beforeAt,
		BeforeID:        beforeID,
		PageSize:        size + 1,
	})
	if err != nil {
		return List[PaymentIntent]{}, fmt.Errorf("list intents: %w", err)
	}
	if rows, err = i.c.withDueIntentsExpired(ctx, rows); err != nil {
		return List[PaymentIntent]{}, err
	}
	out := make([]PaymentIntent, 0, len(rows))
	for _, row := range rows {
		out = append(out, toIntent(row))
	}
	list := listOf(out, size, func(p PaymentIntent) Cursor { return Cursor{At: p.CreatedAt, ID: p.ID} })
	if len(r.Statuses) > 0 {
		list.Items = slices.DeleteFunc(list.Items, func(p PaymentIntent) bool { return !slices.Contains(r.Statuses, p.Status) })
	}
	if r.NeedsAttention {
		list.Items = slices.DeleteFunc(list.Items, func(p PaymentIntent) bool {
			return p.Status != store.PaymentIntentStatusRequiresPaymentMethod && p.Status != store.PaymentIntentStatusProcessing
		})
	}
	if err := i.c.withPayers(ctx, list.Items); err != nil {
		return List[PaymentIntent]{}, err
	}
	return list, nil
}

func (i *Intents) Cancel(ctx context.Context, r CancelPaymentIntentRequest) (*PaymentIntent, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := i.c.intentFor(ctx, merchant, r.ID, identity.ManagePayments)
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
	row, intent, err := i.c.customerIntent(ctx, customer, r.IntentID)
	if err != nil {
		return nil, err
	}
	r, err = r.validate(intent.Currency)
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
	if err := session.Fields.Form().check(payer(session.Customer, r.Customer)); err != nil {
		return nil, err
	}
	if err := i.c.worthInspecting(ctx, intent.ID, r.TakeOver); err != nil {
		return nil, err
	}
	g, err := i.c.routedGateway(ctx, intent.AccountID, intent.Environment, intent.Currency)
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
		return checkoutAttempt(sameRequest(used.Attempt, intent, hash))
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

func (r CreateAttemptRequest) validate(currency money.Currency) (CreateAttemptRequest, error) {
	b := r.Browser
	parsed, ok := idempotency.Key(r.IdempotencyKey)
	key := parsed.String()
	switch {
	case !ok:
		return r, invalid(reason.IdempotencyKeyInvalid)
	case r.Method != gateway.MethodCard:
		return r, invalid(reason.PaymentMethodNotOffered, reason.Params{"method": string(r.Method)})
	case !cardToken.MatchString(r.CardToken):
		return r, invalid(reason.CardTokenRequired)
	case !r.PayerIP.IsValid():
		return r, invalid(reason.PayerIPUnknown)
	case b.ScreenWidth < 0 || b.ScreenWidth > maxScreenSide || b.ScreenHeight < 0 || b.ScreenHeight > maxScreenSide:
		return r, invalid(reason.ScreenSizeOutOfRange, reason.Params{"max": strconv.Itoa(maxScreenSide)})
	case b.ColorDepth < 0 || b.ColorDepth > maxColorDepth:
		return r, invalid(reason.ColorDepthOutOfRange, reason.Params{"max": strconv.Itoa(maxColorDepth)})
	case b.TimeZoneOffset < -maxTimeZoneOffset || b.TimeZoneOffset > maxTimeZoneOffset:
		return r, invalid(reason.TimeZoneOffsetOutOfRange, reason.Params{"max": strconv.Itoa(maxTimeZoneOffset)})
	}
	var err error
	if r.PayerUserAgent, err = oneLine("user_agent", r.PayerUserAgent, maxUserAgent); err != nil {
		return r, err
	}
	if r.Browser.AcceptHeader, err = validText("browser.accept_header", b.AcceptHeader, maxAcceptHeader); err != nil {
		return r, err
	}
	if r.Browser.Language, err = validText("browser.language_code", b.Language, maxLanguage); err != nil {
		return r, err
	}
	if r.Customer, err = r.Customer.clean(currency); err != nil {
		return r, err
	}
	r.IdempotencyKey = key
	return r, nil
}

func (c *core) worthInspecting(ctx context.Context, intentID uuid.UUID, takeOver *uuid.UUID) error {
	attempts, err := c.queries.ListPaymentAttempts(ctx, intentID)
	if err != nil {
		return fmt.Errorf("list attempts: %w", err)
	}
	if len(attempts) >= maxAttemptsPerIntent {
		return attemptsExhausted()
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
	return sameRequest(row, intent, hash)
}

func sameRequest(row store.PaymentAttempt, intent store.PaymentIntent, hash []byte) (*Attempt, error) {
	if row.PaymentIntentID != intent.ID || !bytes.Equal(row.RequestHash, hash) {
		return nil, newError(ErrIdempotencyMismatch, reason.IdempotencyKeyReused)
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
		return nil, invalid(reason.CardTokenRefused).because(err)
	}
	if err != nil {
		return nil, newError(ErrGateway, reason.GatewayUnavailable).because(err)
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
	row, err := i.c.customerAttempt(ctx, customer, r.ID)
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
	row, err := i.c.customerAttempt(ctx, customer, r.ID)
	if err != nil {
		return nil, err
	}
	row, err = i.c.resume(ctx, row.ID, resumedByCustomer)
	if err != nil {
		return nil, err
	}
	return checkoutAttempt(toAttempt(row))
}

func (i *Intents) RecordReturn(ctx context.Context, r RecordReturnRequest) error {
	customer, err := customerFrom(ctx)
	if err != nil {
		return err
	}
	row, err := i.c.customerAttempt(ctx, customer, r.ID)
	if err != nil {
		return err
	}
	return i.c.recordReturn(ctx, row.ID)
}

func (i *Intents) CancelAttempt(ctx context.Context, r CancelAttemptRequest) (*CheckoutAttempt, error) {
	customer, err := customerFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := i.c.customerAttempt(ctx, customer, r.ID)
	if err != nil {
		return nil, err
	}
	row, err = i.c.cancelAttempt(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	return checkoutAttempt(toAttempt(row))
}

func (i *Intents) ListAttempts(ctx context.Context, r ListAttemptsRequest) (List[Attempt], error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return List[Attempt]{}, err
	}
	intent, err := i.c.intentFor(ctx, merchant, r.IntentID, identity.ViewPayments)
	if err != nil {
		return List[Attempt]{}, err
	}
	size, err := r.Page.size()
	if err != nil {
		return List[Attempt]{}, err
	}
	beforeAt, beforeID := r.Page.before()
	rows, err := i.c.queries.ListPaymentAttemptsPage(ctx, store.ListPaymentAttemptsPageParams{
		PaymentIntentID: intent.ID,
		BeforeCreatedAt: beforeAt,
		BeforeID:        beforeID,
		PageSize:        size + 1,
	})
	if err != nil {
		return List[Attempt]{}, fmt.Errorf("list attempts: %w", err)
	}
	out := make([]Attempt, 0, len(rows))
	for _, row := range rows {
		a, err := toAttempt(row)
		if err != nil {
			return List[Attempt]{}, err
		}
		out = append(out, *a)
	}
	return listOf(out, size, func(a Attempt) Cursor { return Cursor{At: a.CreatedAt, ID: a.ID} }), nil
}

func (i *Intents) ListGatewayRequests(ctx context.Context, r ListGatewayRequestsRequest) (List[GatewayRequest], error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return List[GatewayRequest]{}, err
	}
	intent, err := i.c.intentFor(ctx, merchant, r.IntentID, identity.ViewGatewayRequests)
	if err != nil {
		return List[GatewayRequest]{}, err
	}
	size, err := r.Page.size()
	if err != nil {
		return List[GatewayRequest]{}, err
	}
	beforeAt, beforeID := r.Page.before()
	rows, err := i.c.queries.ListGatewayRequestsForPaymentIntent(ctx, store.ListGatewayRequestsForPaymentIntentParams{
		PaymentIntentID: &intent.ID,
		BeforeStartedAt: beforeAt,
		BeforeID:        beforeID,
		PageSize:        size + 1,
	})
	if err != nil {
		return List[GatewayRequest]{}, fmt.Errorf("list gateway requests: %w", err)
	}
	out := make([]GatewayRequest, 0, len(rows))
	for _, row := range rows {
		out = append(out, toGatewayRequest(row))
	}
	return listOf(out, size, func(g GatewayRequest) Cursor { return Cursor{At: g.StartedAt, ID: g.ID} }), nil
}

type intentFilters struct {
	currency  *string
	amount    *int64
	email     *string
	attention optionalBounds
}

type optionalBounds struct {
	since       *time.Time
	stuckBefore *time.Time
	now         *time.Time
}

func (c *core) intentFilters(ctx context.Context, r ListPaymentIntentsRequest) (intentFilters, error) {
	var out intentFilters
	email, err := validText("customer_email", strings.TrimSpace(r.PayerEmail), maxCustomerEmail)
	if err != nil {
		return out, err
	}
	out.email = orNil(email)
	switch {
	case r.Amount != "" && r.Currency == "":
		return out, invalid(reason.FieldRequired, reason.Params{"field": "currency_code"})
	case r.Amount != "":
		amount, currency, err := Money{Amount: r.Amount, Currency: r.Currency}.parse()
		if err != nil {
			return out, err
		}
		minor := int64(amount)
		code := string(currency)
		out.amount, out.currency = &minor, &code
	case r.Currency != "":
		currency := money.Currency(r.Currency)
		if err := currency.Validate(); err != nil {
			return out, invalid(reason.CurrencyUnknown, reason.Params{"currency": r.Currency}).because(err)
		}
		code := string(currency)
		out.currency = &code
	}
	if r.NeedsAttention {
		now, err := c.now(ctx)
		if err != nil {
			return out, err
		}
		b := attentionBoundsAt(now)
		out.attention = optionalBounds{since: &b.since, stuckBefore: &b.stuckBefore, now: &b.now}
	}
	return out, nil
}
