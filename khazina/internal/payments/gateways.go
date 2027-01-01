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

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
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
	CheckFailure          reason.Reason
	RoutedCurrencies      []money.Currency
	Notifications         Notifications
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type NotificationState int

const (
	NotificationsNotSetUp NotificationState = iota + 1
	NotificationsNeedPublicURL
	NotificationsWaiting
	NotificationsReceiving
	NotificationsRefused
	NotificationsMissing
)

const notificationGrace = 10 * time.Minute

type Notifications struct {
	State      NotificationState
	ReceivedAt *time.Time
}

type seen struct {
	now        time.Time
	reachable  bool
	unanswered map[uuid.UUID]time.Time
}

func notificationsOf(row store.Gateway, s seen) Notifications {
	n := Notifications{ReceivedAt: row.NotificationReceivedAt}
	received := row.NotificationReceivedAt
	refused := row.NotificationRefusedAt
	unanswered, paid := s.unanswered[row.ID]
	switch {
	case !s.reachable:
		n.State = NotificationsNeedPublicURL
	case row.NotificationSecret == nil:
		n.State = NotificationsNotSetUp
	case refused != nil && (received == nil || refused.After(*received)):
		n.State = NotificationsRefused
	case paid && s.now.Sub(unanswered) >= notificationGrace:
		n.State = NotificationsMissing
	case received == nil:
		n.State = NotificationsWaiting
	default:
		n.State = NotificationsReceiving
	}
	return n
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
		Page        Page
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
	Reason  reason.Reason
	Err     error
}

func (e *VerificationError) Params() reason.Params {
	return failureParams(e.Reason, e.Gateway.Host)
}

func (g *Gateway) CheckFailureParams() reason.Params {
	return failureParams(g.CheckFailure, g.Host)
}

func failureParams(r reason.Reason, host string) reason.Params {
	if r == reason.GatewayUnreachable {
		return reason.Params{"host": host}
	}
	return reason.Params{}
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

var errChangedDuringCheck = conflict(reason.GatewayChangedDuringCheck)

type Gateways struct {
	c        *core
	adapters *Adapters
}

func (g *Gateways) Create(ctx context.Context, r CreateGatewayRequest) (*Gateway, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := g.c.requireAccount(ctx, merchant, r.AccountID, r.Environment, identity.ManageGateways); err != nil {
		return nil, err
	}
	name, err := validName("display_name", r.Name)
	if err != nil {
		return nil, err
	}
	if r.Environment != store.EnvironmentTest && r.Environment != store.EnvironmentLive {
		return nil, invalid(reason.EnvironmentUnknown, reason.Params{"environment": string(r.Environment)})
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
		return nil, conflict(reason.GatewayAlreadyConnected, reason.Params{"merchant_id": creds.MerchantID, "host": creds.Host, "environment": string(r.Environment)})
	}
	if err != nil {
		return nil, fmt.Errorf("create gateway: %w", err)
	}
	return g.checkStored(ctx, row, creds)
}

func (g *Gateways) Get(ctx context.Context, r GetGatewayRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID, identity.ViewPayments)
	if err != nil {
		return nil, err
	}
	return g.view(ctx, row)
}

func (g *Gateways) List(ctx context.Context, r ListGatewaysRequest) (List[Gateway], error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return List[Gateway]{}, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return List[Gateway]{}, err
	}
	size, err := r.Page.size()
	if err != nil {
		return List[Gateway]{}, err
	}
	beforeAt, beforeID := r.Page.before()
	scope, err := g.c.scope(ctx, merchant, r.Environment)
	if err != nil {
		return List[Gateway]{}, err
	}
	rows, err := g.c.queries.ListGatewaysInScope(ctx, store.ListGatewaysInScopeParams{
		AccountID:       r.AccountID,
		Environment:     r.Environment,
		AccountIDs:      scope.AccountIDs(identity.ViewPayments),
		BeforeCreatedAt: beforeAt,
		BeforeID:        beforeID,
		PageSize:        size + 1,
	})
	if err != nil {
		return List[Gateway]{}, fmt.Errorf("list gateways: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	routes, err := g.c.routesOf(ctx, g.c.queries, ids...)
	if err != nil {
		return List[Gateway]{}, err
	}
	s, err := g.seen(ctx, rows...)
	if err != nil {
		return List[Gateway]{}, err
	}
	out := make([]Gateway, 0, len(rows))
	for _, row := range rows {
		gw, err := toGateway(row, routes[row.ID], s)
		if err != nil {
			return List[Gateway]{}, err
		}
		out = append(out, *gw)
	}
	return listOf(out, size, func(gw Gateway) Cursor { return Cursor{At: gw.CreatedAt, ID: gw.ID} }), nil
}

func (g *Gateways) Update(ctx context.Context, r UpdateGatewayRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID, identity.ManageGateways)
	if err != nil {
		return nil, err
	}
	var name *string
	if r.Name != nil {
		valid, err := validName("gateway.display_name", *r.Name)
		if err != nil {
			return nil, err
		}
		name = &valid
	}
	if r.Password == nil {
		if name == nil {
			return nil, invalid(reason.NothingToUpdate)
		}
		var renamed store.Gateway
		err := g.c.inTx(ctx, func(q *store.Queries) error {
			now, err := lockGateways(ctx, q, row)
			if err != nil {
				return err
			}
			renamed, err = q.RenameGateway(ctx, store.RenameGatewayParams{ID: row.ID, Name: *name, Now: now})
			if err != nil {
				return notFound(err, "rename gateway")
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return g.view(ctx, renamed)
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
		return nil, g.refused(ctx, row, checkFailure(err), err)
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
	var saved store.Gateway
	var lost *lostCurrencies
	err = g.c.inTx(ctx, func(q *store.Queries) error {
		now, err := lockGateways(ctx, q, row)
		if err != nil {
			return err
		}
		saved, err = q.RotateGatewaySecret(ctx, store.RotateGatewaySecretParams{ID: row.ID, Secret: secret, CheckedSecret: row.Secret, Capabilities: capabilities, Now: now})
		if errors.Is(err, pgx.ErrNoRows) {
			return g.changed(ctx, row.ID)
		}
		if err != nil {
			return fmt.Errorf("save rotated password: %w", err)
		}
		if name != nil {
			if saved, err = q.RenameGateway(ctx, store.RenameGatewayParams{ID: row.ID, Name: *name, Now: now}); err != nil {
				return fmt.Errorf("rename gateway: %w", err)
			}
		}
		lost, err = followCapabilities(ctx, q, now, saved, caps)
		return err
	})
	if err != nil {
		return nil, err
	}
	lost.raise(ctx)
	return g.view(ctx, saved)
}

func (g *Gateways) RefreshCapabilities(ctx context.Context, r RefreshCapabilitiesRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID, identity.ManageGateways)
	if err != nil {
		return nil, err
	}
	return g.refresh(ctx, row)
}

func (g *Gateways) refresh(ctx context.Context, row store.Gateway) (*Gateway, error) {
	creds, err := g.adapters.credentials(row)
	if err != nil {
		return nil, g.recordFailure(ctx, row, reason.GatewayPasswordUnreadable, err)
	}
	return g.checkStored(ctx, row, creds)
}

func (g *Gateways) Activate(ctx context.Context, r ActivateGatewayRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID, identity.ManageGateways)
	if err != nil {
		return nil, err
	}
	if row.CapabilitiesCheckedAt == nil {
		return nil, conflict(reason.GatewayNotVerified)
	}
	if row.CheckFailedAt != nil {
		return nil, conflict(reason.GatewayCheckFailed)
	}
	err = g.c.inTx(ctx, func(q *store.Queries) error {
		now, err := lockGateways(ctx, q, row)
		if err != nil {
			return err
		}
		current, err := q.GetRoutableGateway(ctx, row.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			if _, err := g.owned(ctx, row.ID, identity.ManageGateways); err != nil {
				return err
			}
			return conflict(reason.GatewayCheckFailed)
		}
		if err != nil {
			return fmt.Errorf("get gateway: %w", err)
		}
		caps, err := capabilitiesOf(current)
		if err != nil {
			return err
		}
		currencies := chargeable(caps)
		if len(currencies) == 0 {
			return conflict(reason.GatewayTakesNoCurrency)
		}
		return routeAll(ctx, q, now, current, currencies)
	})
	if err != nil {
		return nil, err
	}
	return g.view(ctx, row)
}

func (g *Gateways) Deactivate(ctx context.Context, r DeactivateGatewayRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID, identity.ManageGateways)
	if err != nil {
		return nil, err
	}
	err = g.c.inTx(ctx, func(q *store.Queries) error {
		now, err := lockGateways(ctx, q, row)
		if err != nil {
			return err
		}
		freed, err := q.UnrouteGateway(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("unroute gateway: %w", err)
		}
		if len(freed) == 0 {
			return nil
		}
		return touch(ctx, q, now, row.ID, nil)
	})
	if err != nil {
		return nil, err
	}
	return g.view(ctx, row)
}

func (g *Gateways) Delete(ctx context.Context, r DeleteGatewayRequest) error {
	row, err := g.owned(ctx, r.ID, identity.ManageGateways)
	if err != nil {
		return err
	}
	return g.c.inTx(ctx, func(q *store.Queries) error {
		now, err := lockGateways(ctx, q, row)
		if err != nil {
			return err
		}
		if _, err := q.UnrouteGateway(ctx, row.ID); err != nil {
			return fmt.Errorf("unroute gateway: %w", err)
		}
		if err := q.DeleteGateway(ctx, store.DeleteGatewayParams{ID: row.ID, Now: now}); err != nil {
			return fmt.Errorf("delete gateway: %w", err)
		}
		return nil
	})
}

func (g *Gateways) checkStored(ctx context.Context, row store.Gateway, creds Credentials) (*Gateway, error) {
	caps, err := g.capabilities(ctx, row, creds)
	if err != nil {
		return nil, g.recordFailure(ctx, row, checkFailure(err), err)
	}
	capabilities, err := json.Marshal(caps)
	if err != nil {
		return nil, fmt.Errorf("encode capabilities: %w", err)
	}
	var saved store.Gateway
	var lost *lostCurrencies
	err = g.c.inTx(ctx, func(q *store.Queries) error {
		now, err := lockGateways(ctx, q, row)
		if err != nil {
			return err
		}
		saved, err = q.SetGatewayCapabilities(ctx, store.SetGatewayCapabilitiesParams{ID: row.ID, CheckedSecret: row.Secret, Capabilities: capabilities, Now: now})
		if errors.Is(err, pgx.ErrNoRows) {
			return g.changed(ctx, row.ID)
		}
		if err != nil {
			return fmt.Errorf("save gateway capabilities: %w", err)
		}
		lost, err = followCapabilities(ctx, q, now, saved, caps)
		return err
	})
	if err != nil {
		return nil, err
	}
	lost.raise(ctx)
	return g.view(ctx, saved)
}

func (g *Gateways) recordFailure(ctx context.Context, row store.Gateway, why reason.Reason, cause error) error {
	code := string(why)
	var failed store.Gateway
	err := g.c.inTx(ctx, func(q *store.Queries) error {
		now, err := lockGateways(ctx, q, row)
		if err != nil {
			return err
		}
		failed, err = q.SetGatewayCheckFailed(ctx, store.SetGatewayCheckFailedParams{ID: row.ID, CheckedSecret: row.Secret, CheckError: &code, Now: now})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return g.changed(ctx, row.ID)
	}
	if err != nil {
		return fmt.Errorf("save failed gateway check: %w", err)
	}
	routes, err := g.c.routesOf(ctx, g.c.queries, failed.ID)
	if err != nil {
		return err
	}
	if len(routes[failed.ID]) > 0 {
		alerts.Raise(ctx, alerts.Alert{
			Kind:    alerts.GatewayCheckFailed,
			Message: "a gateway taking payments failed its check; payments through it will fail until the password is fixed",
			Fields:  map[string]string{"gateway_id": publicid.Encode(publicid.Gateway, row.ID), "account_id": row.AccountID.String(), "environment": string(row.Environment)},
			Err:     cause,
		})
	}
	return g.refused(ctx, failed, why, cause)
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

func (g *Gateways) refused(ctx context.Context, row store.Gateway, why reason.Reason, err error) error {
	current, convErr := g.view(ctx, row)
	if convErr != nil {
		return convErr
	}
	return &VerificationError{Gateway: current, Reason: why, Err: err}
}

func checkFailure(err error) reason.Reason {
	switch {
	case errors.Is(err, gateway.ErrInvalidCredentials):
		return reason.GatewayCredentialsRefused
	case errors.Is(err, gateway.ErrNotSent):
		return reason.GatewayUnreachable
	default:
		return reason.GatewayCheckRejected
	}
}

func (g *Gateways) owned(ctx context.Context, id uuid.UUID, need identity.Permission) (store.Gateway, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return store.Gateway{}, err
	}
	return g.c.gatewayFor(ctx, merchant, id, need)
}

func notFound(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

func validName(field, name string) (string, error) {
	name, err := validText(field, name, maxGatewayName)
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", invalid(reason.GatewayNameRequired)
	}
	return name, nil
}

func (g *Gateways) view(ctx context.Context, row store.Gateway) (*Gateway, error) {
	current, err := g.c.queries.GetGateway(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("get gateway: %w", err)
	}
	routes, err := g.c.routesOf(ctx, g.c.queries, row.ID)
	if err != nil {
		return nil, err
	}
	s, err := g.seen(ctx, current)
	if err != nil {
		return nil, err
	}
	return toGateway(current, routes[row.ID], s)
}

func (g *Gateways) seen(ctx context.Context, rows ...store.Gateway) (seen, error) {
	now, err := g.c.queries.Now(ctx)
	if err != nil {
		return seen{}, fmt.Errorf("read database time: %w", err)
	}
	unanswered := map[uuid.UUID]time.Time{}
	for _, row := range rows {
		since := lastHeard(row)
		if since == nil {
			continue
		}
		sent, err := g.c.queries.FirstSucceededCaptureAfter(ctx, store.FirstSucceededCaptureAfterParams{GatewayID: row.ID, CaptureSentAt: since})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return seen{}, fmt.Errorf("read captures with no update: %w", err)
		}
		unanswered[row.ID] = *sent
	}
	return seen{now: now, reachable: g.adapters.reachable, unanswered: unanswered}, nil
}

func lastHeard(row store.Gateway) *time.Time {
	from := row.NotificationSecretSetAt
	if from == nil {
		return nil
	}
	if row.NotificationReceivedAt != nil && row.NotificationReceivedAt.After(*from) {
		from = row.NotificationReceivedAt
	}
	since := from.Add(notificationNoteEvery)
	return &since
}

func toGateway(row store.Gateway, routed []money.Currency, s seen) (*Gateway, error) {
	cfg, err := readConfig(row)
	if err != nil {
		return nil, err
	}
	caps, err := capabilitiesOf(row)
	if err != nil {
		return nil, err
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
		CheckFailure:          reason.Reason(ptr.Deref(row.CheckError)),
		RoutedCurrencies:      routed,
		Notifications:         notificationsOf(row, s),
		CreatedAt:             row.CreatedAt,
		UpdatedAt:             row.UpdatedAt,
	}, nil
}
