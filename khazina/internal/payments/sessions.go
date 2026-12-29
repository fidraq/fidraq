package payments

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/metadata"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

type (
	CreateCheckoutSessionRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		Money       Money
		Description string
		ExternalID  string
		Customer    CustomerDetails
		ExpiresIn   time.Duration
		UIMode      store.CheckoutUiMode
		ReturnURL   string
		Metadata    map[string]string
		Key         string
		Fields      CustomerFields
	}
	GetCheckoutSessionRequest struct {
		ID uuid.UUID
	}
	ViewCheckoutSessionRequest struct {
		ID uuid.UUID
	}
	PrepareMethodRequest struct {
		SessionID uuid.UUID
		Method    gateway.MethodType
	}
	CancelCheckoutSessionRequest struct {
		ID uuid.UUID
	}
	ListCheckoutSessionsRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		LinkID      *uuid.UUID
		IntentID    *uuid.UUID
		Page        Page
	}
)

type Sessions struct {
	c *core
}

func (s *Sessions) Create(ctx context.Context, r CreateCheckoutSessionRequest) (*CheckoutSession, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.c.requireAccount(ctx, merchant, r.AccountID, r.Environment, identity.ManagePayments); err != nil {
		return nil, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return nil, err
	}
	in, err := r.clean()
	if err != nil {
		return nil, err
	}
	hash, err := in.fingerprint()
	if err != nil {
		return nil, err
	}
	key, err := newIdempotent(r.Key, opCreateSession, hash)
	if err != nil {
		return nil, err
	}
	now, err := s.c.now(ctx)
	if err != nil {
		return nil, err
	}
	if key != nil {
		if earlier, err := s.byKey(ctx, r.AccountID, r.Environment, *key, now); !errors.Is(err, ErrNotFound) {
			return earlier, err
		}
	}
	if _, err := s.c.routedGateway(ctx, r.AccountID, r.Environment, in.Currency); err != nil {
		return nil, err
	}
	var session CheckoutSession
	err = s.c.inTx(ctx, func(q *store.Queries) error {
		var err error
		session, err = s.c.createCheckout(ctx, q, newCheckout{
			AccountID:   r.AccountID,
			Environment: r.Environment,
			Amount:      in.Amount,
			Currency:    in.Currency,
			Description: in.Description,
			ExternalID:  in.ExternalID,
			Customer:    in.Customer,
			ExpiresAt:   now.Add(in.Lifetime),
			Now:         now,
			UIMode:      in.UIMode,
			ReturnURL:   in.ReturnURL,
			Metadata:    in.Metadata,
			Fields:      in.Fields,
		})
		if err != nil || key == nil {
			return err
		}
		return s.c.claim(ctx, q, r.AccountID, r.Environment, *key, session.ID, now)
	})
	if key != nil && keyTaken(err) {
		return s.byKey(ctx, r.AccountID, r.Environment, *key, now)
	}
	if err != nil {
		return nil, err
	}
	session.Intent.Payer = session.Customer
	return &session, nil
}

type sessionInput struct {
	Amount      money.MinorAmount
	Currency    money.Currency
	Description string
	ExternalID  string
	Customer    CustomerDetails
	Lifetime    time.Duration
	UIMode      store.CheckoutUiMode
	ReturnURL   *string
	Metadata    metadata.Metadata
	Fields      CustomerFields
}

func (in sessionInput) fingerprint() ([]byte, error) {
	return fingerprint(struct {
		Amount        money.MinorAmount    `json:"amount"`
		Currency      money.Currency       `json:"currency"`
		Description   string               `json:"description,omitempty"`
		ExternalID    string               `json:"external_id,omitempty"`
		CustomerName  string               `json:"customer_name,omitempty"`
		CustomerPhone string               `json:"customer_phone,omitempty"`
		CustomerEmail string               `json:"customer_email,omitempty"`
		Lifetime      time.Duration        `json:"lifetime"`
		UIMode        store.CheckoutUiMode `json:"ui_mode"`
		ReturnURL     *string              `json:"return_url,omitempty"`
		Metadata      metadata.Metadata    `json:"metadata,omitempty"`
		Fields        CustomerFields       `json:"customer_fields,omitzero"`
	}{in.Amount, in.Currency, in.Description, in.ExternalID, in.Customer.Name, in.Customer.Phone, in.Customer.Email, in.Lifetime, in.UIMode, in.ReturnURL, in.Metadata, in.Fields})
}

func (r CreateCheckoutSessionRequest) clean() (sessionInput, error) {
	var in sessionInput
	var err error
	if in.Amount, in.Currency, err = r.Money.exact(); err != nil {
		return in, err
	}
	if in.Description, err = validLines("description", r.Description, maxDescription); err != nil {
		return in, err
	}
	if in.ExternalID, err = validText("external_id", r.ExternalID, maxExternalID); err != nil {
		return in, err
	}
	if in.Customer, err = r.Customer.clean(in.Currency); err != nil {
		return in, err
	}
	if in.Fields, err = r.Fields.clean(); err != nil {
		return in, err
	}
	if in.UIMode, in.ReturnURL, err = validUIMode(r.UIMode, r.ReturnURL); err != nil {
		return in, err
	}
	in.Lifetime = r.ExpiresIn
	if in.Lifetime == 0 {
		in.Lifetime = sessionLifetime
	}
	if in.Lifetime < minSessionLifetime || in.Lifetime > maxSessionLifetime {
		return in, invalid(reason.SessionLifetimeOutOfRange, reason.Params{"min_minutes": strconv.Itoa(int(minSessionLifetime.Minutes())), "max_days": strconv.Itoa(int(maxSessionLifetime.Hours() / 24))})
	}
	in.Metadata, err = validMetadata(r.Metadata)
	return in, err
}

func (s *Sessions) byKey(ctx context.Context, accountID uuid.UUID, env store.Environment, key idempotent, now time.Time) (*CheckoutSession, error) {
	id, err := s.c.earlier(ctx, accountID, env, key, now)
	if err != nil {
		return nil, err
	}
	session, err := s.c.loadSession(ctx, id)
	if err != nil {
		return nil, err
	}
	session.Intent.Payer = session.Customer
	return session, nil
}

func (s *Sessions) Authenticate(clientSecret string) (uuid.UUID, bool) {
	return s.c.secrets.Session(clientSecret)
}

func (s *Sessions) View(ctx context.Context, r ViewCheckoutSessionRequest) (*CheckoutView, error) {
	caller, err := CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, account, err := s.c.viewable(ctx, caller, r.ID)
	if err != nil {
		return nil, err
	}
	session, err := s.c.current(ctx, row)
	if err != nil {
		return nil, err
	}
	view := &CheckoutView{
		SessionID:    session.ID,
		UIMode:       session.UIMode,
		ClientSecret: session.ClientSecret,
		ReturnURL:    session.ReturnURL,
		Status:       session.Status,
		ExpiresAt:    session.ExpiresAt,
		IntentID:     session.Intent.ID,
		IntentStatus: session.Intent.Status,
		Amount:       session.Intent.Amount,
		Currency:     session.Intent.Currency,
		Description:  session.Intent.Description,
		MerchantName: account.Name,
		Customer:     session.Customer,
		Form:         session.Fields.Form(),
		TestMode:     session.Environment == store.EnvironmentTest,
		Key:          PublishableKey{AccountID: session.AccountID, Environment: session.Environment},
		Methods:      []gateway.MethodType{},
		CardBrands:   []gateway.CardBrand{},
	}
	if session.UIMode != store.CheckoutUiModeHostedPage {
		view.FrameHosts, err = s.c.allowedHosts(ctx, session.AccountID, session.Environment)
		if err != nil {
			return nil, err
		}
	}
	attempts, err := s.c.queries.ListPaymentAttempts(ctx, session.Intent.ID)
	if err != nil {
		return nil, fmt.Errorf("list attempts: %w", err)
	}
	if len(attempts) > 0 {
		view.Entered = attemptCustomer(attempts[len(attempts)-1])
	}
	if session.Status != store.CheckoutSessionStatusOpen {
		return view, nil
	}
	if g, err := s.c.routedGateway(ctx, session.AccountID, session.Environment, session.Intent.Currency); err == nil {
		assets, err := s.c.gateways.ClientAssets(g)
		if err != nil {
			return nil, err
		}
		caps, err := capabilitiesOf(g)
		if err != nil {
			return nil, err
		}
		view.Methods = append(view.Methods, gateway.MethodCard)
		view.CardBrands = caps.CardBrands
		view.ClientOrigins = assets.Origins
		view.ClientScripts = assets.Scripts
	} else if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrInvalid) {
		return nil, err
	}
	active, err := s.c.activeAttempt(ctx, session.Intent.ID)
	if err != nil {
		return nil, err
	}
	if active != nil {
		view.ActiveAttempt = active.forCheckout()
	}
	return view, nil
}

func (s *Sessions) PrepareMethod(ctx context.Context, r PrepareMethodRequest) (*gateway.ClientConfig, error) {
	customer, err := customerFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, _, err := s.c.customerSession(ctx, customer, r.SessionID)
	if err != nil {
		return nil, err
	}
	if r.Method != gateway.MethodCard {
		return nil, invalid(reason.PaymentMethodNotOffered, reason.Params{"method": string(r.Method)})
	}
	session, err := s.c.current(ctx, row)
	if err != nil {
		return nil, err
	}
	if err := payable(session); err != nil {
		return nil, err
	}
	g, err := s.c.routedGateway(ctx, session.AccountID, session.Environment, session.Intent.Currency)
	if err != nil {
		return nil, err
	}
	adapter, err := s.c.gateways.Adapter(ctx, g)
	if err != nil {
		return nil, fmt.Errorf("resolve gateway %s: %w", g.ID, err)
	}
	intent := session.Intent
	cfg, err := adapter.Prepare(gateway.WithTags(ctx, gateway.Tags{
		AccountID:   session.AccountID,
		Environment: gateway.Environment(session.Environment),
		GatewayID:   g.ID,
		IntentID:    &intent.ID,
	}), gateway.Intent{ID: intent.ID, AmountMinor: intent.Amount, Currency: intent.Currency}, r.Method)
	if err != nil {
		return nil, newError(ErrGateway, reason.GatewayUnavailable).because(err)
	}
	return &cfg, nil
}

func (s *Sessions) Cancel(ctx context.Context, r CancelCheckoutSessionRequest) (*CheckoutSession, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.c.sessionFor(ctx, merchant, r.ID, identity.ManagePayments)
	if err != nil {
		return nil, err
	}
	if err := s.c.cancelSession(ctx, row.ID); err != nil {
		return nil, err
	}
	return s.Get(ctx, GetCheckoutSessionRequest(r))
}

func (s *Sessions) Get(ctx context.Context, r GetCheckoutSessionRequest) (*CheckoutSession, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.c.sessionFor(ctx, merchant, r.ID, identity.ViewPayments)
	if err != nil {
		return nil, err
	}
	session, err := s.c.current(ctx, row)
	if err != nil {
		return nil, err
	}
	intents := []PaymentIntent{session.Intent}
	if err := s.c.withPayers(ctx, intents); err != nil {
		return nil, err
	}
	session.Intent = intents[0]
	return &session, nil
}

func (s *Sessions) List(ctx context.Context, r ListCheckoutSessionsRequest) (List[CheckoutSession], error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return List[CheckoutSession]{}, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return List[CheckoutSession]{}, err
	}
	size, err := r.Page.size()
	if err != nil {
		return List[CheckoutSession]{}, err
	}
	beforeAt, beforeID := r.Page.before()
	scope, err := s.c.scope(ctx, merchant, r.Environment)
	if err != nil {
		return List[CheckoutSession]{}, err
	}
	var rows []store.CheckoutSession
	if r.IntentID != nil {
		rows, err = s.c.queries.ListCheckoutSessionsForIntentInScope(ctx, store.ListCheckoutSessionsForIntentInScopeParams{
			PaymentIntentID: *r.IntentID,
			AccountID:       r.AccountID,
			Environment:     r.Environment,
			AccountIDs:      scope.AccountIDs(identity.ViewPayments),
			PaymentLinkID:   r.LinkID,
			BeforeCreatedAt: beforeAt,
			BeforeID:        beforeID,
		})
	} else {
		rows, err = s.c.queries.ListCheckoutSessionsInScope(ctx, store.ListCheckoutSessionsInScopeParams{
			AccountID:       r.AccountID,
			Environment:     r.Environment,
			AccountIDs:      scope.AccountIDs(identity.ViewPayments),
			PaymentLinkID:   r.LinkID,
			BeforeCreatedAt: beforeAt,
			BeforeID:        beforeID,
			PageSize:        size + 1,
		})
	}
	if err != nil {
		return List[CheckoutSession]{}, fmt.Errorf("list sessions: %w", err)
	}
	if rows, err = s.c.withDueSessionsExpired(ctx, rows); err != nil {
		return List[CheckoutSession]{}, err
	}
	page := listOf(rows, size, func(row store.CheckoutSession) Cursor { return Cursor{At: row.CreatedAt, ID: row.ID} })
	sessions, err := s.c.withIntents(ctx, page.Items)
	if err != nil {
		return List[CheckoutSession]{}, err
	}
	return List[CheckoutSession]{Items: sessions, Next: page.Next}, nil
}

func (c *core) withIntents(ctx context.Context, rows []store.CheckoutSession) ([]CheckoutSession, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.PaymentIntentID)
	}
	intents, err := c.queries.ListPaymentIntentsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list intents: %w", err)
	}
	byID := make(map[uuid.UUID]store.PaymentIntent, len(intents))
	for _, intent := range intents {
		byID[intent.ID] = intent
	}
	out := make([]CheckoutSession, 0, len(rows))
	listed := make([]PaymentIntent, 0, len(rows))
	for _, row := range rows {
		intent, ok := byID[row.PaymentIntentID]
		if !ok {
			return nil, fmt.Errorf("session %s has no intent %s", row.ID, row.PaymentIntentID)
		}
		out = append(out, c.toSession(row, intent))
		listed = append(listed, out[len(out)-1].Intent)
	}
	if err := c.withPayers(ctx, listed); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Intent = listed[i]
	}
	return out, nil
}

func payable(s CheckoutSession) error {
	if s.Status != store.CheckoutSessionStatusOpen {
		return sessionClosed(s.Status)
	}
	if intentIsFinal(s.Intent.Status) {
		return intentClosed(s.Intent.Status)
	}
	return nil
}

func (c *core) current(ctx context.Context, row store.CheckoutSession) (CheckoutSession, error) {
	if row.Status == store.CheckoutSessionStatusOpen {
		now, err := c.now(ctx)
		if err != nil {
			return CheckoutSession{}, err
		}
		if !row.ExpiresAt.After(now) {
			if err := c.expireSession(ctx, row.ID); err != nil {
				return CheckoutSession{}, err
			}
		}
	}
	session, err := c.loadSession(ctx, row.ID)
	if err != nil {
		return CheckoutSession{}, err
	}
	return *session, nil
}

func (c *core) loadSession(ctx context.Context, id uuid.UUID) (*CheckoutSession, error) {
	row, err := c.queries.GetCheckoutSession(ctx, id)
	if err != nil {
		return nil, notFound(err, "get session")
	}
	intent, err := c.queries.GetPaymentIntent(ctx, row.PaymentIntentID)
	if err != nil {
		return nil, fmt.Errorf("get intent: %w", err)
	}
	session := c.toSession(row, intent)
	return &session, nil
}

func (c *core) activeAttempt(ctx context.Context, intentID uuid.UUID) (*Attempt, error) {
	row, err := c.activeRow(ctx, intentID)
	if err != nil || row == nil {
		return nil, err
	}
	return toAttempt(*row)
}

func (c *core) activeRow(ctx context.Context, intentID uuid.UUID) (*store.PaymentAttempt, error) {
	row, err := c.queries.GetActivePaymentAttempt(ctx, intentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get active attempt: %w", err)
	}
	row, err = c.currentAttempt(ctx, row)
	if err != nil {
		return nil, err
	}
	if !isActive(row.Status) {
		return nil, nil
	}
	return &row, nil
}

func (c *core) currentAttempt(ctx context.Context, row store.PaymentAttempt) (store.PaymentAttempt, error) {
	if !isOpen(row.Status) {
		return row, nil
	}
	now, err := c.now(ctx)
	if err != nil {
		return row, err
	}
	if row.ExpiresAt.After(now) {
		return row, nil
	}
	if err := c.expireAttempt(ctx, row.ID); err != nil {
		return row, err
	}
	return c.load(ctx, row.ID)
}

func (c *core) expireDue(ctx context.Context, sessions []store.CheckoutSession) (map[uuid.UUID]bool, error) {
	expired := map[uuid.UUID]bool{}
	var now *time.Time
	for _, s := range sessions {
		if s.Status != store.CheckoutSessionStatusOpen {
			continue
		}
		if now == nil {
			at, err := c.now(ctx)
			if err != nil {
				return nil, err
			}
			now = &at
		}
		if s.ExpiresAt.After(*now) {
			continue
		}
		if err := c.expireSession(ctx, s.ID); err != nil {
			return nil, err
		}
		expired[s.ID] = true
	}
	return expired, nil
}

func (c *core) withDueSessionsExpired(ctx context.Context, rows []store.CheckoutSession) ([]store.CheckoutSession, error) {
	expired, err := c.expireDue(ctx, rows)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		if !expired[row.ID] {
			continue
		}
		fresh, err := c.queries.GetCheckoutSession(ctx, row.ID)
		if err != nil {
			return nil, notFound(err, "get session")
		}
		rows[i] = fresh
	}
	return rows, nil
}

func (c *core) withDueIntentsExpired(ctx context.Context, rows []store.PaymentIntent) ([]store.PaymentIntent, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	sessions, err := c.queries.ListCheckoutSessionsByPaymentIntentIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	expired, err := c.expireDue(ctx, sessions)
	if err != nil || len(expired) == 0 {
		return rows, err
	}
	fresh, err := c.queries.ListPaymentIntentsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list intents: %w", err)
	}
	byID := make(map[uuid.UUID]store.PaymentIntent, len(fresh))
	for _, f := range fresh {
		byID[f.ID] = f
	}
	for i, row := range rows {
		if f, ok := byID[row.ID]; ok {
			rows[i] = f
		}
	}
	return rows, nil
}
