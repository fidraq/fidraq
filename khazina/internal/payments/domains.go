package payments

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/net/idna"

	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

const localhost = "localhost"

var domainProfile = idna.New(idna.MapForLookup(), idna.BidiRule(), idna.StrictDomainName(true), idna.VerifyDNSLength(true))

type (
	CreatePaymentMethodDomainRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		DomainName  string
		Enabled     *bool
	}
	GetPaymentMethodDomainRequest struct {
		ID uuid.UUID
	}
	ListPaymentMethodDomainsRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		Page        Page
	}
	UpdatePaymentMethodDomainRequest struct {
		ID      uuid.UUID
		Enabled *bool
	}
)

type PaymentMethodDomain struct {
	ID          uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
	DomainName  string
	Enabled     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Domains struct {
	c *core
}

func (d *Domains) Create(ctx context.Context, r CreatePaymentMethodDomainRequest) (*PaymentMethodDomain, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := d.c.queries.GetAccountForUser(ctx, store.GetAccountForUserParams{ID: r.AccountID, UserID: user.UserID}); err != nil {
		return nil, notFound(err, "get account")
	}
	if err := validEnvironment(r.Environment); err != nil {
		return nil, err
	}
	name, err := domainName(r.DomainName, r.Environment)
	if err != nil {
		return nil, err
	}
	enabled := true
	if r.Enabled != nil {
		enabled = *r.Enabled
	}
	row, err := d.c.queries.CreatePaymentMethodDomain(ctx, store.CreatePaymentMethodDomainParams{
		AccountID:   r.AccountID,
		Environment: r.Environment,
		DomainName:  name,
		Enabled:     enabled,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, newError(ErrAlreadyExists, reason.DomainAlreadyAdded, reason.Params{"domain": name})
	}
	if err != nil {
		return nil, fmt.Errorf("create payment method domain: %w", err)
	}
	out := toDomain(row)
	return &out, nil
}

func (d *Domains) Get(ctx context.Context, r GetPaymentMethodDomainRequest) (*PaymentMethodDomain, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	row, err := d.c.queries.GetPaymentMethodDomainForUser(ctx, store.GetPaymentMethodDomainForUserParams{ID: r.ID, UserID: user.UserID})
	if err != nil {
		return nil, notFound(err, "get payment method domain")
	}
	out := toDomain(row)
	return &out, nil
}

func (d *Domains) List(ctx context.Context, r ListPaymentMethodDomainsRequest) (List[PaymentMethodDomain], error) {
	user, err := userFrom(ctx)
	if err != nil {
		return List[PaymentMethodDomain]{}, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return List[PaymentMethodDomain]{}, err
	}
	size, err := r.Page.size()
	if err != nil {
		return List[PaymentMethodDomain]{}, err
	}
	beforeAt, beforeID := r.Page.before()
	rows, err := d.c.queries.ListPaymentMethodDomainsForUser(ctx, store.ListPaymentMethodDomainsForUserParams{
		AccountID:       r.AccountID,
		Environment:     r.Environment,
		UserID:          user.UserID,
		BeforeCreatedAt: beforeAt,
		BeforeID:        beforeID,
		PageSize:        size + 1,
	})
	if err != nil {
		return List[PaymentMethodDomain]{}, fmt.Errorf("list payment method domains: %w", err)
	}
	out := make([]PaymentMethodDomain, 0, len(rows))
	for _, row := range rows {
		out = append(out, toDomain(row))
	}
	return listOf(out, size, func(p PaymentMethodDomain) Cursor { return Cursor{At: p.CreatedAt, ID: p.ID} }), nil
}

func (d *Domains) Update(ctx context.Context, r UpdatePaymentMethodDomainRequest) (*PaymentMethodDomain, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	if r.Enabled == nil {
		return nil, invalid(reason.NothingToUpdate)
	}
	owned, err := d.c.queries.GetPaymentMethodDomainForUser(ctx, store.GetPaymentMethodDomainForUserParams{ID: r.ID, UserID: user.UserID})
	if err != nil {
		return nil, notFound(err, "get payment method domain")
	}
	row, err := d.c.queries.SetPaymentMethodDomainEnabled(ctx, store.SetPaymentMethodDomainEnabledParams{ID: owned.ID, Enabled: *r.Enabled})
	if err != nil {
		return nil, fmt.Errorf("update payment method domain: %w", err)
	}
	out := toDomain(row)
	return &out, nil
}

func domainName(raw string, env store.Environment) (string, error) {
	name := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	if name == "" {
		return "", invalid(reason.FieldRequired, reason.Params{"field": "domain_name"})
	}
	if strings.ContainsAny(name, ":/?#@*") {
		return "", invalid(reason.DomainNameInvalid, reason.Params{"domain": raw})
	}
	if _, err := netip.ParseAddr(strings.Trim(name, "[]")); err == nil {
		return "", invalid(reason.DomainNameInvalid, reason.Params{"domain": raw})
	}
	ascii, err := domainProfile.ToASCII(name)
	if err != nil {
		return "", invalid(reason.DomainNameInvalid, reason.Params{"domain": raw}).because(err)
	}
	ascii = strings.ToLower(ascii)
	if ascii == localhost {
		if env != store.EnvironmentSandbox {
			return "", invalid(reason.DomainLocalhostSandboxOnly)
		}
		return ascii, nil
	}
	if !strings.Contains(ascii, ".") {
		return "", invalid(reason.DomainNameInvalid, reason.Params{"domain": raw})
	}
	return ascii, nil
}

func toDomain(r store.PaymentMethodDomain) PaymentMethodDomain {
	return PaymentMethodDomain{
		ID:          r.ID,
		AccountID:   r.AccountID,
		Environment: r.Environment,
		DomainName:  r.DomainName,
		Enabled:     r.Enabled,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}
