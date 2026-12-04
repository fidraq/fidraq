package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

const (
	maxGatewayName  = 100
	uniqueViolation = "23505"
)

type Gateway struct {
	ID                    uuid.UUID
	AccountID             uuid.UUID
	Environment           store.Environment
	Type                  store.GatewayType
	Name                  string
	Host                  string
	MerchantID            string
	PasswordSet           bool
	Capabilities          gateway.Capabilities
	CapabilitiesCheckedAt *time.Time
	CheckFailedAt         *time.Time
	CheckError            string
	IsActive              bool
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type (
	CreateGatewayRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		Type        store.GatewayType
		Name        string
		Credentials Credentials
	}
	GetGatewayRequest struct {
		ID uuid.UUID
	}
	ListGatewaysRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
	}
	UpdateGatewayRequest struct {
		ID       uuid.UUID
		Name     *string
		Password *string
	}
	ActivateGatewayRequest     GetGatewayRequest
	DeactivateGatewayRequest   GetGatewayRequest
	DeleteGatewayRequest       GetGatewayRequest
	RefreshCapabilitiesRequest GetGatewayRequest
)

type VerificationError struct {
	Gateway *Gateway
	Reason  string
	Err     error
}

func (e *VerificationError) Error() string {
	return fmt.Sprintf("gateway %s was not verified: %s: %v", e.Gateway.ID, e.Reason, e.Err)
}

func (e *VerificationError) Unwrap() []error {
	if errors.Is(e.Err, gateway.ErrInvalidCredentials) {
		return []error{ErrInvalid, e.Err}
	}
	return []error{ErrGateway, e.Err}
}

var errChangedDuringCheck = fmt.Errorf("%w: the gateway's password changed while it was being checked; try again", ErrConflict)

type Gateways struct {
	c        *core
	adapters *Adapters
}

func (g *Gateways) Create(ctx context.Context, r CreateGatewayRequest) (*Gateway, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := g.c.queries.GetAccountForUser(ctx, store.GetAccountForUserParams{ID: r.AccountID, UserID: user.UserID}); err != nil {
		return nil, notFound(err, "get account")
	}
	name, err := validName(r.Name)
	if err != nil {
		return nil, err
	}
	if r.Environment != store.EnvironmentSandbox && r.Environment != store.EnvironmentProduction {
		return nil, fmt.Errorf("%w: unknown environment %q", ErrInvalid, r.Environment)
	}
	creds := r.Credentials
	creds.Host = strings.ToLower(strings.TrimSpace(creds.Host))
	creds.MerchantID = strings.TrimSpace(creds.MerchantID)
	if err := g.adapters.check(r.Type, creds); err != nil {
		return nil, err
	}
	config, err := json.Marshal(gatewayConfig{Host: creds.Host, MerchantID: creds.MerchantID})
	if err != nil {
		return nil, fmt.Errorf("encode gateway config: %w", err)
	}
	id := uuid.New()
	secret, err := g.adapters.seal(id, creds.Password)
	if err != nil {
		return nil, fmt.Errorf("encrypt gateway password: %w", err)
	}
	row, err := g.c.queries.CreateGateway(ctx, store.CreateGatewayParams{
		ID:          id,
		AccountID:   r.AccountID,
		Environment: r.Environment,
		Type:        r.Type,
		Name:        name,
		Config:      config,
		Secret:      secret,
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return nil, fmt.Errorf("%w: merchant %s on %s is already connected in %s; set its password again instead", ErrConflict, creds.MerchantID, creds.Host, r.Environment)
	}
	if err != nil {
		return nil, fmt.Errorf("create gateway: %w", err)
	}
	return g.checkStored(ctx, row, creds)
}

func (g *Gateways) Get(ctx context.Context, r GetGatewayRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	return toGateway(row)
}

func (g *Gateways) List(ctx context.Context, r ListGatewaysRequest) ([]Gateway, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return nil, err
	}
	rows, err := g.c.queries.ListGatewaysForUser(ctx, store.ListGatewaysForUserParams{AccountID: r.AccountID, Environment: r.Environment, UserID: user.UserID})
	if err != nil {
		return nil, fmt.Errorf("list gateways: %w", err)
	}
	out := make([]Gateway, 0, len(rows))
	for _, row := range rows {
		gw, err := toGateway(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *gw)
	}
	return out, nil
}

func (g *Gateways) Update(ctx context.Context, r UpdateGatewayRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	var name *string
	if r.Name != nil {
		valid, err := validName(*r.Name)
		if err != nil {
			return nil, err
		}
		name = &valid
	}
	if r.Password == nil {
		if name == nil {
			return toGateway(row)
		}
		renamed, err := g.c.queries.RenameGateway(ctx, store.RenameGatewayParams{ID: row.ID, Name: *name})
		if err != nil {
			return nil, notFound(err, "rename gateway")
		}
		return toGateway(renamed)
	}
	cfg, err := readConfig(row)
	if err != nil {
		return nil, err
	}
	creds := Credentials{Host: cfg.Host, MerchantID: cfg.MerchantID, Password: *r.Password}
	if err := g.adapters.check(row.Type, creds); err != nil {
		return nil, err
	}
	caps, err := g.capabilities(ctx, row, creds)
	if err != nil {
		return nil, refused(row, verificationReason(err, creds.Host), err)
	}
	secret, err := g.adapters.seal(row.ID, creds.Password)
	if err != nil {
		return nil, fmt.Errorf("encrypt gateway password: %w", err)
	}
	return g.rotate(ctx, row, name, secret, caps)
}

func (g *Gateways) rotate(ctx context.Context, row store.Gateway, name *string, secret []byte, caps gateway.Capabilities) (*Gateway, error) {
	capabilities, err := json.Marshal(caps)
	if err != nil {
		return nil, fmt.Errorf("encode capabilities: %w", err)
	}
	tx, err := g.c.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := g.c.queries.WithTx(tx)
	saved, err := q.RotateGatewaySecret(ctx, store.RotateGatewaySecretParams{ID: row.ID, Secret: secret, CheckedSecret: row.Secret, Capabilities: capabilities})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, g.changed(ctx, row.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("save rotated password: %w", err)
	}
	if name != nil {
		if saved, err = q.RenameGateway(ctx, store.RenameGatewayParams{ID: row.ID, Name: *name}); err != nil {
			return nil, fmt.Errorf("rename gateway: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return toGateway(saved)
}

func (g *Gateways) RefreshCapabilities(ctx context.Context, r RefreshCapabilitiesRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	creds, err := g.adapters.credentials(row)
	if err != nil {
		return nil, g.recordFailure(ctx, row, "the stored password cannot be read; set it again", err)
	}
	return g.checkStored(ctx, row, creds)
}

func (g *Gateways) Activate(ctx context.Context, r ActivateGatewayRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if row.IsActive {
		return toGateway(row)
	}
	if row.CapabilitiesCheckedAt == nil {
		return nil, fmt.Errorf("%w: gateway %s is not verified yet", ErrConflict, row.ID)
	}
	if row.CheckFailedAt != nil {
		return nil, checkFailed(row.ID)
	}
	activated, err := g.c.queries.ActivateGateway(ctx, row.ID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return nil, g.alreadyActive(ctx, row)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := g.owned(ctx, row.ID); err != nil {
			return nil, err
		}
		return nil, checkFailed(row.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("activate gateway: %w", err)
	}
	return toGateway(activated)
}

func checkFailed(id uuid.UUID) error {
	return fmt.Errorf("%w: the latest check of gateway %s failed; fix the password or check it again first", ErrConflict, id)
}

func (g *Gateways) alreadyActive(ctx context.Context, row store.Gateway) error {
	active, err := g.c.queries.GetActiveGateway(ctx, store.GetActiveGatewayParams{AccountID: row.AccountID, Environment: row.Environment})
	if err != nil {
		return fmt.Errorf("%w: another gateway is active in %s, deactivate it first", ErrConflict, row.Environment)
	}
	return fmt.Errorf("%w: gateway %s is already active in %s, deactivate it first", ErrConflict, active.ID, row.Environment)
}

func (g *Gateways) Deactivate(ctx context.Context, r DeactivateGatewayRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	row, err = g.c.queries.DeactivateGateway(ctx, row.ID)
	if err != nil {
		return nil, notFound(err, "deactivate gateway")
	}
	return toGateway(row)
}

func (g *Gateways) Delete(ctx context.Context, r DeleteGatewayRequest) error {
	row, err := g.owned(ctx, r.ID)
	if err != nil {
		return err
	}
	if err := g.c.queries.DeleteGateway(ctx, row.ID); err != nil {
		return fmt.Errorf("delete gateway: %w", err)
	}
	return nil
}

func (g *Gateways) checkStored(ctx context.Context, row store.Gateway, creds Credentials) (*Gateway, error) {
	caps, err := g.capabilities(ctx, row, creds)
	if err != nil {
		return nil, g.recordFailure(ctx, row, verificationReason(err, creds.Host), err)
	}
	capabilities, err := json.Marshal(caps)
	if err != nil {
		return nil, fmt.Errorf("encode capabilities: %w", err)
	}
	saved, err := g.c.queries.SetGatewayCapabilities(ctx, store.SetGatewayCapabilitiesParams{ID: row.ID, CheckedSecret: row.Secret, Capabilities: capabilities})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, g.changed(ctx, row.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("save gateway capabilities: %w", err)
	}
	return toGateway(saved)
}

func (g *Gateways) recordFailure(ctx context.Context, row store.Gateway, reason string, cause error) error {
	failed, err := g.c.queries.SetGatewayCheckFailed(ctx, store.SetGatewayCheckFailedParams{ID: row.ID, CheckedSecret: row.Secret, CheckError: &reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return g.changed(ctx, row.ID)
	}
	if err != nil {
		return fmt.Errorf("save failed gateway check: %w", err)
	}
	if failed.IsActive {
		log.Ctx(ctx).Error().Err(cause).Str("alert", "gateway_check_failed").Str("gateway_id", row.ID.String()).Msg("the active gateway failed its check; payments through it will fail until the password is fixed")
	}
	return refused(failed, reason, cause)
}

func (g *Gateways) changed(ctx context.Context, id uuid.UUID) error {
	current, err := g.c.queries.GetGateway(ctx, id)
	if err != nil {
		return fmt.Errorf("get gateway: %w", err)
	}
	if current.DeletedAt != nil {
		return ErrNotFound
	}
	return errChangedDuringCheck
}

func (g *Gateways) capabilities(ctx context.Context, row store.Gateway, creds Credentials) (gateway.Capabilities, error) {
	adapter, err := g.adapters.build(row.Type, creds)
	if err != nil {
		return gateway.Capabilities{}, err
	}
	caps, err := adapter.Capabilities(gateway.WithTags(ctx, gateway.Tags{
		AccountID:   row.AccountID,
		Environment: gateway.Environment(row.Environment),
		GatewayID:   row.ID,
	}))
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("gateway_id", row.ID.String()).Msg("gateway check failed")
	}
	return caps, err
}

func refused(row store.Gateway, reason string, err error) error {
	current, convErr := toGateway(row)
	if convErr != nil {
		return convErr
	}
	return &VerificationError{Gateway: current, Reason: reason, Err: err}
}

func verificationReason(err error, host string) string {
	switch {
	case errors.Is(err, gateway.ErrInvalidCredentials):
		return "the gateway refused the merchant id or password; check the merchant id, password and host"
	case errors.Is(err, gateway.ErrNotSent):
		return "could not reach " + host + "; try again, and check the host if it keeps failing"
	default:
		return "the gateway did not accept the check; this host may not support API version 100"
	}
}

func (g *Gateways) owned(ctx context.Context, id uuid.UUID) (store.Gateway, error) {
	user, err := userFrom(ctx)
	if err != nil {
		return store.Gateway{}, err
	}
	row, err := g.c.queries.GetGatewayForUser(ctx, store.GetGatewayForUserParams{ID: id, UserID: user.UserID})
	if err != nil {
		return store.Gateway{}, notFound(err, "get gateway")
	}
	return row, nil
}

func notFound(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

func validName(name string) (string, error) {
	name, err := validText("the name", name, maxGatewayName)
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", fmt.Errorf("%w: the name must be 1 to %d characters", ErrInvalid, maxGatewayName)
	}
	return name, nil
}

func toGateway(row store.Gateway) (*Gateway, error) {
	cfg, err := readConfig(row)
	if err != nil {
		return nil, err
	}
	caps := gateway.Capabilities{CardBrands: []string{}, Currencies: []string{}}
	if err := json.Unmarshal(row.Capabilities, &caps); err != nil {
		return nil, fmt.Errorf("read gateway %s capabilities: %w", row.ID, err)
	}
	return &Gateway{
		ID:                    row.ID,
		AccountID:             row.AccountID,
		Environment:           row.Environment,
		Type:                  row.Type,
		Name:                  row.Name,
		Host:                  cfg.Host,
		MerchantID:            cfg.MerchantID,
		PasswordSet:           len(row.Secret) > 0,
		Capabilities:          caps,
		CapabilitiesCheckedAt: row.CapabilitiesCheckedAt,
		CheckFailedAt:         row.CheckFailedAt,
		CheckError:            ptr.Deref(row.CheckError),
		IsActive:              row.IsActive,
		CreatedAt:             row.CreatedAt,
		UpdatedAt:             row.UpdatedAt,
	}, nil
}
