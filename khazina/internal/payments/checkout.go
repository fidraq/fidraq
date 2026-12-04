package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

const (
	sessionLifetime    = 24 * time.Hour
	minSessionLifetime = attemptLifetime
	maxSessionLifetime = 30 * 24 * time.Hour
	maxDescription     = 500
	maxExternalID      = 255
	maxCustomerName    = 100
	maxCustomerEmail   = 320
)

var phoneNumber = regexp.MustCompile(`^\+?[0-9]{6,15}$`)

type Money struct {
	Amount   string
	Currency string
}

func (m Money) parse() (money.MinorAmount, money.Currency, error) {
	currency := money.Currency(m.Currency)
	if err := currency.Validate(); err != nil {
		return 0, "", fmt.Errorf("%w: currency %q: %w", ErrInvalid, m.Currency, err)
	}
	amount, err := money.ParseDecimalString(m.Amount, currency)
	if err != nil {
		return 0, "", fmt.Errorf("%w: amount %q: %w", ErrInvalid, m.Amount, err)
	}
	if amount <= 0 {
		return 0, "", fmt.Errorf("%w: the amount must be more than zero", ErrInvalid)
	}
	return amount, currency, nil
}

func validText(name, value string, limit int) (string, error) {
	if !plainText(value, false) {
		return "", fmt.Errorf("%w: %s must be plain text on one line", ErrInvalid, name)
	}
	return trimmedWithin(name, value, limit)
}

func validLines(name, value string, limit int) (string, error) {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	if !plainText(value, true) {
		return "", fmt.Errorf("%w: %s must be plain text", ErrInvalid, name)
	}
	return trimmedWithin(name, value, limit)
}

func plainText(value string, lines bool) bool {
	if !utf8.ValidString(value) {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool {
		if lines && r == '\n' {
			return false
		}
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
	})
}

func trimmedWithin(name, value string, limit int) (string, error) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > limit {
		return "", fmt.Errorf("%w: %s must be at most %d characters", ErrInvalid, name, limit)
	}
	return value, nil
}

func validEnvironment(env store.Environment) error {
	if !env.Valid() {
		return fmt.Errorf("%w: unknown environment %q", ErrInvalid, env)
	}
	return nil
}

func (d CustomerDetails) clean() (CustomerDetails, error) {
	var err error
	if d.Name, err = validText("the name", d.Name, maxCustomerName); err != nil {
		return d, err
	}
	d.Phone = strings.Join(strings.Fields(d.Phone), "")
	if !plainText(d.Email, false) {
		return d, fmt.Errorf("%w: the email must be plain text on one line", ErrInvalid)
	}
	if d.Phone != "" && !phoneNumber.MatchString(d.Phone) {
		return d, fmt.Errorf("%w: the phone number must be 6 to 15 digits, optionally starting with +", ErrInvalid)
	}
	d.Email = strings.TrimSpace(d.Email)
	if d.Email != "" {
		addr, parseErr := mail.ParseAddress(d.Email)
		if parseErr != nil || addr.Address != d.Email || len(d.Email) > maxCustomerEmail {
			return d, fmt.Errorf("%w: %q is not an email address", ErrInvalid, d.Email)
		}
	}
	return d, nil
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (c *core) payableGateway(ctx context.Context, accountID uuid.UUID, env store.Environment, currency money.Currency) (store.Gateway, error) {
	g, err := c.queries.GetActiveGateway(ctx, store.GetActiveGatewayParams{AccountID: accountID, Environment: env})
	if errors.Is(err, pgx.ErrNoRows) {
		return g, fmt.Errorf("%w: the account has no active gateway in %s", ErrConflict, env)
	}
	if err != nil {
		return g, fmt.Errorf("get active gateway: %w", err)
	}
	return g, takes(g, currency)
}

func takes(g store.Gateway, currency money.Currency) error {
	var caps gateway.Capabilities
	if err := json.Unmarshal(g.Capabilities, &caps); err != nil {
		return fmt.Errorf("read gateway %s capabilities: %w", g.ID, err)
	}
	if !slices.Contains(caps.Currencies, string(currency)) {
		return fmt.Errorf("%w: the active gateway does not take %s", ErrInvalid, currency)
	}
	return nil
}

type newCheckout struct {
	AccountID   uuid.UUID
	Environment store.Environment
	Amount      money.MinorAmount
	Currency    money.Currency
	Description string
	ExternalID  string
	LinkID      *uuid.UUID
	Customer    CustomerDetails
	ExpiresAt   time.Time
}

func createCheckout(ctx context.Context, q *store.Queries, n newCheckout) (CheckoutSession, error) {
	intent, err := q.CreatePaymentIntent(ctx, store.CreatePaymentIntentParams{
		AccountID:   n.AccountID,
		Environment: n.Environment,
		AmountMinor: n.Amount,
		Currency:    n.Currency,
		Description: orNil(n.Description),
		ExternalID:  orNil(n.ExternalID),
	})
	if err != nil {
		return CheckoutSession{}, fmt.Errorf("create intent: %w", err)
	}
	session, err := q.CreateCheckoutSession(ctx, store.CreateCheckoutSessionParams{
		AccountID:       n.AccountID,
		Environment:     n.Environment,
		PaymentIntentID: intent.ID,
		PaymentLinkID:   n.LinkID,
		CustomerName:    orNil(n.Customer.Name),
		CustomerPhone:   orNil(n.Customer.Phone),
		CustomerEmail:   orNil(n.Customer.Email),
		ExpiresAt:       n.ExpiresAt,
	})
	if err != nil {
		return CheckoutSession{}, fmt.Errorf("create session: %w", err)
	}
	return toSession(session, intent), nil
}

func (c *core) now(ctx context.Context) (time.Time, error) {
	now, err := c.queries.Now(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the clock: %w", err)
	}
	return now, nil
}
