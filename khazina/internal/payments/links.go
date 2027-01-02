package payments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/metadata"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

type (
	CreatePaymentLinkRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		Money       Money
		Description string
		ExpiresAt   *time.Time
		Metadata    map[string]string
		Key         string
		Fields      CustomerFields
	}
	GetPaymentLinkRequest struct {
		ID uuid.UUID
	}
	ShowPaymentLinkRequest struct {
		ID uuid.UUID
	}
	ListPaymentLinksRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		Page        Page
	}
	UpdatePaymentLinkRequest struct {
		ID          uuid.UUID
		IsActive    *bool
		ExpiresAt   *time.Time
		ClearExpiry bool
	}
	OpenPaymentLinkRequest struct {
		ID uuid.UUID
	}
)

type Links struct {
	c *core
}

func (l *Links) Create(ctx context.Context, r CreatePaymentLinkRequest) (*PaymentLink, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := l.c.requireAccount(ctx, merchant, r.AccountID, r.Environment, identity.ManagePayments); err != nil {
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
	key, err := newIdempotent(r.Key, opCreateLink, hash)
	if err != nil {
		return nil, err
	}
	if key != nil {
		if earlier, err := l.byKey(ctx, r.AccountID, r.Environment, *key); !errors.Is(err, ErrNotFound) {
			return earlier, err
		}
	}
	if _, err := l.c.routedGateway(ctx, r.AccountID, r.Environment, in.Currency); err != nil {
		return nil, err
	}
	var row store.PaymentLink
	err = l.c.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = l.insert(ctx, q, r, in, key)
		return err
	})
	if key != nil && keyTaken(err) {
		return l.byKey(ctx, r.AccountID, r.Environment, *key)
	}
	if err != nil {
		return nil, err
	}
	link := l.c.toLink(row)
	return &link, nil
}

func (l *Links) insert(ctx context.Context, q *store.Queries, r CreatePaymentLinkRequest, in linkInput, key *idempotent) (store.PaymentLink, error) {
	now, err := q.Now(ctx)
	if err != nil {
		return store.PaymentLink{}, fmt.Errorf("read the clock: %w", err)
	}
	if err := futureExpiry(r.ExpiresAt, now); err != nil {
		return store.PaymentLink{}, err
	}
	nameField, emailField, phoneField := in.Fields.columns()
	row, err := q.CreatePaymentLink(ctx, store.CreatePaymentLinkParams{
		AccountID:   r.AccountID,
		Environment: r.Environment,
		AmountMinor: in.Amount,
		Currency:    in.Currency,
		Description: in.Description,
		Metadata:    in.Metadata,
		ExpiresAt:   r.ExpiresAt,
		NameField:   nameField,
		EmailField:  emailField,
		PhoneField:  phoneField,
	})
	if err != nil {
		return store.PaymentLink{}, fmt.Errorf("create link: %w", err)
	}
	if key == nil {
		return row, nil
	}
	return row, l.c.claim(ctx, q, r.AccountID, r.Environment, *key, row.ID, now)
}

type linkInput struct {
	Amount      money.MinorAmount
	Currency    money.Currency
	Description string
	ExpiresAt   *time.Time
	Metadata    metadata.Metadata
	Fields      CustomerFields
}

func (r CreatePaymentLinkRequest) clean() (linkInput, error) {
	in := linkInput{ExpiresAt: r.ExpiresAt}
	var err error
	if in.Amount, in.Currency, err = r.Money.exact(); err != nil {
		return in, err
	}
	if in.Description, err = validLines("description", r.Description, maxDescription); err != nil {
		return in, err
	}
	if in.Description == "" {
		return in, invalid(reason.DescriptionRequired)
	}
	if in.Fields, err = r.Fields.Clean(); err != nil {
		return in, err
	}
	in.Metadata, err = validMetadata(r.Metadata)
	return in, err
}

func (in linkInput) fingerprint() ([]byte, error) {
	return fingerprint(struct {
		Amount      money.MinorAmount `json:"amount"`
		Currency    money.Currency    `json:"currency"`
		Description string            `json:"description"`
		ExpiresAt   *time.Time        `json:"expires_at,omitempty"`
		Metadata    metadata.Metadata `json:"metadata,omitempty"`
		Fields      CustomerFields    `json:"customer_fields,omitzero"`
	}{in.Amount, in.Currency, in.Description, in.ExpiresAt, in.Metadata, in.Fields})
}

func (l *Links) byKey(ctx context.Context, accountID uuid.UUID, env store.Environment, key idempotent) (*PaymentLink, error) {
	id, err := l.c.earlier(ctx, accountID, env, key)
	if err != nil {
		return nil, err
	}
	row, err := l.c.queries.GetPaymentLink(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load the link made with this idempotency key: %w", err)
	}
	link := l.c.toLink(row)
	return &link, nil
}

func (l *Links) Get(ctx context.Context, r GetPaymentLinkRequest) (*PaymentLink, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := l.c.linkFor(ctx, merchant, r.ID, identity.ViewPayments)
	if err != nil {
		return nil, err
	}
	link := l.c.toLink(row)
	return &link, nil
}

func (l *Links) Show(ctx context.Context, r ShowPaymentLinkRequest) (*LinkPage, error) {
	if _, err := visitorFrom(ctx); err != nil {
		return nil, err
	}
	row, account, err := l.c.visitorLink(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	now, err := l.c.now(ctx)
	if err != nil {
		return nil, err
	}
	_, closed := openUntil(row, now)
	page := &LinkPage{ID: row.ID, MerchantName: account.Name, Amount: row.AmountMinor, Currency: row.Currency, Description: row.Description, TestMode: row.Environment == store.EnvironmentTest, Available: closed == nil, Methods: []gateway.MethodType{}, Form: fieldsOf(row.NameField, row.EmailField, row.PhoneField).Form()}
	if !page.Available {
		return page, nil
	}
	_, cards, err := l.c.cardGateway(ctx, row.AccountID, row.Environment, row.Currency)
	if err != nil {
		return nil, err
	}
	if cards {
		page.Methods = append(page.Methods, gateway.MethodCard)
	}
	return page, nil
}

func (l *Links) List(ctx context.Context, r ListPaymentLinksRequest) (List[PaymentLink], error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return List[PaymentLink]{}, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return List[PaymentLink]{}, err
	}
	size, err := r.Page.size()
	if err != nil {
		return List[PaymentLink]{}, err
	}
	beforeAt, beforeID := r.Page.before()
	scope, err := l.c.scope(ctx, merchant, r.Environment)
	if err != nil {
		return List[PaymentLink]{}, err
	}
	rows, err := l.c.queries.ListPaymentLinksInScope(ctx, store.ListPaymentLinksInScopeParams{
		AccountID:       r.AccountID,
		Environment:     r.Environment,
		AccountIDs:      scope.AccountIDs(identity.ViewPayments),
		BeforeCreatedAt: beforeAt,
		BeforeID:        beforeID,
		PageSize:        size + 1,
	})
	if err != nil {
		return List[PaymentLink]{}, fmt.Errorf("list links: %w", err)
	}
	out := make([]PaymentLink, 0, len(rows))
	for _, row := range rows {
		out = append(out, l.c.toLink(row))
	}
	return listOf(out, size, func(p PaymentLink) Cursor { return Cursor{At: p.CreatedAt, ID: p.ID} }), nil
}

func (l *Links) Update(ctx context.Context, r UpdatePaymentLinkRequest) (*PaymentLink, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case r.IsActive == nil && r.ExpiresAt == nil && !r.ClearExpiry:
		return nil, invalid(reason.NothingToUpdate)
	case r.ExpiresAt != nil && r.ClearExpiry:
		return nil, invalid(reason.ExpirySetAndCleared)
	}
	owned, err := l.c.linkFor(ctx, merchant, r.ID, identity.ManagePayments)
	if err != nil {
		return nil, err
	}
	var row store.PaymentLink
	err = l.c.inTx(ctx, func(q *store.Queries) error {
		current, err := q.LockPaymentLink(ctx, owned.ID)
		if err != nil {
			return notFound(err, "lock link")
		}
		now, err := q.NowAfterLocking(ctx)
		if err != nil {
			return fmt.Errorf("read the clock: %w", err)
		}
		if err := futureExpiry(r.ExpiresAt, now); err != nil {
			return err
		}
		p := store.UpdatePaymentLinkParams{ID: current.ID, IsActive: current.IsActive, ExpiresAt: current.ExpiresAt, UpdatedAt: now}
		if r.IsActive != nil {
			p.IsActive = *r.IsActive
		}
		if r.ExpiresAt != nil {
			p.ExpiresAt = r.ExpiresAt
		}
		if r.ClearExpiry {
			p.ExpiresAt = nil
		}
		row, err = q.UpdatePaymentLink(ctx, p)
		if err != nil {
			return fmt.Errorf("update link: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	link := l.c.toLink(row)
	return &link, nil
}

func (l *Links) Open(ctx context.Context, r OpenPaymentLinkRequest) (*CheckoutSession, error) {
	if _, err := visitorFrom(ctx); err != nil {
		return nil, err
	}
	shown, _, err := l.c.visitorLink(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if _, err := l.c.routedGateway(ctx, shown.AccountID, shown.Environment, shown.Currency); err != nil {
		return nil, err
	}
	var session CheckoutSession
	err = l.c.inTx(ctx, func(q *store.Queries) error {
		link, err := q.ShareLockPaymentLink(ctx, shown.ID)
		if err != nil {
			return notFound(err, "lock link")
		}
		now, err := q.NowAfterLocking(ctx)
		if err != nil {
			return fmt.Errorf("read the clock: %w", err)
		}
		expiresAt, err := openUntil(link, now)
		if err != nil {
			return err
		}
		session, err = l.c.createCheckout(ctx, q, newCheckout{
			AccountID:   link.AccountID,
			Environment: link.Environment,
			Amount:      link.AmountMinor,
			Currency:    link.Currency,
			Description: link.Description,
			Metadata:    link.Metadata,
			LinkID:      &link.ID,
			Fields:      fieldsOf(link.NameField, link.EmailField, link.PhoneField),
			ExpiresAt:   expiresAt,
			Now:         now,
			UIMode:      store.CheckoutUiModeHostedPage,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return &session, nil
}

func openUntil(link store.PaymentLink, now time.Time) (time.Time, error) {
	if !link.IsActive {
		return time.Time{}, conflict(reason.LinkInactive)
	}
	until := now.Add(sessionLifetime)
	if link.ExpiresAt == nil {
		return until, nil
	}
	if !link.ExpiresAt.After(now) {
		return time.Time{}, conflict(reason.LinkExpired)
	}
	if link.ExpiresAt.Before(until) {
		return *link.ExpiresAt, nil
	}
	return until, nil
}

func futureExpiry(at *time.Time, now time.Time) error {
	if at == nil {
		return nil
	}
	if !at.After(now) {
		return invalid(reason.ExpiryInPast)
	}
	return nil
}
