package payments

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

type checked struct {
	gateway.Adapter
	check func(context.Context) (gateway.Capabilities, error)
}

func (c checked) Capabilities(ctx context.Context) (gateway.Capabilities, error) {
	return c.check(ctx)
}

type hold struct {
	reached chan struct{}
	release chan struct{}
}

type connectWorld struct {
	t        *testing.T
	ctx      context.Context
	db       testutil.TestDB
	q        *store.Queries
	seed     *seed.Seed
	gateways *Gateways
	settings *Settings
	adapters *Adapters
	key      []byte
	account  identitystore.Account
	user     identitystore.User
	logs     *bytes.Buffer
	mu       sync.Mutex
	built    []Credentials
	refused  map[string]bool
	holds    map[string]*hold
	offers   map[string][]string
}

func newConnectWorld(t *testing.T) *connectWorld {
	db := testutil.SetupIsolatedDB(t)
	q := store.New(db.Pool)
	key := make([]byte, 32)
	_, err := rand.Read(key)
	require.NoError(t, err)
	s := seed.New(t, db.Pool)
	account, user := s.AccountWithOwner()
	var logs bytes.Buffer
	w := &connectWorld{
		t: t, ctx: WithCaller(zerolog.New(&logs).WithContext(context.Background()), User{UserID: user.ID}), db: db, q: q, seed: s, key: key,
		account: account, user: user, logs: &logs,
		refused: map[string]bool{"wrong": true},
		holds:   map[string]*hold{},
		offers:  map[string][]string{},
	}
	w.adapters = w.newAdapters()
	w.gateways = w.service(w.adapters)
	w.settings = &Settings{c: w.gateways.c}
	return w
}

func (w *connectWorld) newAdapters() *Adapters {
	adapters, err := NewAdapters(AdaptersConfig{EncryptionKey: w.key, RequestLog: NewRequestLog(w.q)})
	require.NoError(w.t, err)
	kind := adapters.kinds[store.GatewayTypeMpgs]
	kind.build = w.fake
	adapters.kinds[store.GatewayTypeMpgs] = kind
	return adapters
}

func (w *connectWorld) service(adapters *Adapters) *Gateways {
	p, err := New(w.db.Pool, identity.NewAccounts(w.db.Pool), testutil.Jobs(w.t, w.db.Pool), adapters, Config{CheckoutURL: "https://checkout.fidraq.test", ClientSecretKey: testSecretKey, Events: testEvents{}})
	require.NoError(w.t, err)
	w.t.Cleanup(func() { require.NoError(w.t, p.Close()) })
	return p.Gateways
}

func (w *connectWorld) fake(c Credentials, _ *http.Client) (gateway.Adapter, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.built = append(w.built, c)
	h := w.holds[c.Password]
	delete(w.holds, c.Password)
	fake := gatewaytest.New()
	return checked{Adapter: fake, check: func(ctx context.Context) (gateway.Capabilities, error) {
		if h != nil {
			close(h.reached)
			<-h.release
		}
		w.mu.Lock()
		refused, unreachable := w.refused[c.Password], c.Password == "unreachable"
		offers, offered := w.offers[c.MerchantID]
		w.mu.Unlock()
		switch {
		case unreachable:
			return gateway.Capabilities{}, fmt.Errorf("%w: dial tcp: no such host", gateway.ErrNotSent)
		case refused:
			fake.RefuseCredentials()
		}
		caps, err := fake.Capabilities(ctx)
		if err == nil && offered {
			caps.Currencies = offers
		}
		return caps, err
	}}, nil
}

func (w *connectWorld) holdNextCheck(password string) *hold {
	h := &hold{reached: make(chan struct{}), release: make(chan struct{})}
	w.mu.Lock()
	w.holds[password] = h
	w.mu.Unlock()
	return h
}

func (w *connectWorld) refuse(password string, refused bool) {
	w.mu.Lock()
	w.refused[password] = refused
	w.mu.Unlock()
}

func (w *connectWorld) builtPasswords() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.built))
	for _, c := range w.built {
		out = append(out, c.Password)
	}
	return out
}

func (w *connectWorld) request(password string) CreateGatewayRequest {
	return CreateGatewayRequest{
		AccountID:   w.account.ID,
		Environment: store.EnvironmentTest,
		Type:        store.GatewayTypeMpgs,
		Name:        "Credimax",
		Credentials: Credentials{Host: " Credimax.Gateway.Mastercard.com ", MerchantID: " TEST1234 ", Password: password},
	}
}

func (w *connectWorld) connect(password string) *Gateway {
	w.t.Helper()
	return w.connectMerchant(password, "TEST1234")
}

func (w *connectWorld) connectMerchant(password, merchantID string) *Gateway {
	w.t.Helper()
	r := w.request(password)
	r.Credentials.MerchantID = merchantID
	gw, err := w.gateways.Create(w.ctx, r)
	require.NoError(w.t, err)
	return gw
}

func (w *connectWorld) row(id uuid.UUID) store.Gateway {
	w.t.Helper()
	row, err := w.q.GetGateway(w.ctx, id)
	require.NoError(w.t, err)
	return row
}

func (w *connectWorld) storedPassword(id uuid.UUID) string {
	w.t.Helper()
	creds, err := w.adapters.credentials(w.row(id))
	require.NoError(w.t, err)
	return creds.Password
}

func (w *connectWorld) replaceSecret(id uuid.UUID, secret []byte) {
	w.t.Helper()
	row := w.row(id)
	now, err := w.q.Now(w.ctx)
	require.NoError(w.t, err)
	_, err = w.q.RotateGatewaySecret(w.ctx, store.RotateGatewaySecretParams{ID: id, Secret: secret, CheckedSecret: row.Secret, Capabilities: row.Capabilities, Now: now})
	require.NoError(w.t, err)
}

func (w *connectWorld) offer(merchantID string, currencies ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.offers[merchantID] = currencies
}

func (w *connectWorld) routed(id uuid.UUID) []string {
	w.t.Helper()
	rows, err := w.q.ListRoutesOfGateways(w.ctx, []uuid.UUID{id})
	require.NoError(w.t, err)
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Currency)
	}
	return out
}

func (w *connectWorld) by(id uuid.UUID) GetGatewayRequest {
	return GetGatewayRequest{ID: id}
}

func waitFor(t *testing.T, h *hold) {
	t.Helper()
	select {
	case <-h.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("the check never reached the gateway")
	}
}

func TestConnectingAGatewayVerifiesIt(t *testing.T) {
	w := newConnectWorld(t)

	gw := w.connect("s3cret-pass")

	require.Equal(t, "Credimax", gw.Name)
	require.Equal(t, "credimax.gateway.mastercard.com", gw.Host)
	require.Equal(t, "TEST1234", gw.MerchantID)
	require.True(t, gw.PasswordSet)
	require.Empty(t, gw.RoutedCurrencies)
	require.NotNil(t, gw.CapabilitiesCheckedAt)
	require.Nil(t, gw.CheckFailedAt)
	require.Empty(t, gw.CheckFailure)
	require.Equal(t, gateway.Capabilities{CardBrands: []gateway.CardBrand{gateway.BrandMastercard, gateway.BrandVisa}, Currencies: []string{"BHD"}}, gw.Capabilities)
	require.Equal(t, []Credentials{{Host: "credimax.gateway.mastercard.com", MerchantID: "TEST1234", Password: "s3cret-pass"}}, w.built)

	row := w.row(gw.ID)
	require.Equal(t, currentKeyVersion, row.Secret[0])
	require.False(t, bytes.Contains(row.Secret, []byte("s3cret-pass")))
	require.Equal(t, "s3cret-pass", w.storedPassword(gw.ID))
}

func TestAWrongPasswordIsRecordedAndCanBeFixed(t *testing.T) {
	w := newConnectWorld(t)

	gw, err := w.gateways.Create(w.ctx, w.request("wrong"))

	require.Nil(t, gw)
	require.ErrorIs(t, err, ErrInvalid)
	require.ErrorIs(t, err, gateway.ErrInvalidCredentials)
	var verr *VerificationError
	require.ErrorAs(t, err, &verr)
	require.Equal(t, reason.GatewayCredentialsRefused, verr.Reason)
	require.Nil(t, verr.Gateway.CapabilitiesCheckedAt)
	require.NotNil(t, verr.Gateway.CheckFailedAt)
	require.Equal(t, verr.Reason, verr.Gateway.CheckFailure)
	require.Empty(t, verr.Gateway.RoutedCurrencies)
	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(verr.Gateway.ID)))
	require.ErrorIs(t, err, ErrConflict)

	fixed, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: verr.Gateway.ID, Password: ptr.To("right")})
	require.NoError(t, err)
	require.NotNil(t, fixed.CapabilitiesCheckedAt)
	require.Nil(t, fixed.CheckFailedAt)
	require.Empty(t, fixed.CheckFailure)
	require.Equal(t, "right", w.storedPassword(fixed.ID))
}

func TestAnUnreachableGatewayIsAGatewayProblem(t *testing.T) {
	w := newConnectWorld(t)

	_, err := w.gateways.Create(w.ctx, w.request("unreachable"))

	require.ErrorIs(t, err, ErrGateway)
	require.NotErrorIs(t, err, ErrInvalid)
	require.ErrorIs(t, err, gateway.ErrNotSent)
	var verr *VerificationError
	require.ErrorAs(t, err, &verr)
	require.Equal(t, reason.GatewayUnreachable, verr.Reason)
	require.Equal(t, reason.Params{"host": "credimax.gateway.mastercard.com"}, verr.Params())
}

func TestARefusedRotationChangesNothing(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("old")
	before := w.row(gw.ID)

	_, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Name: ptr.To("New name"), Password: ptr.To("wrong")})

	require.ErrorIs(t, err, gateway.ErrInvalidCredentials)
	var verr *VerificationError
	require.ErrorAs(t, err, &verr)
	require.Equal(t, "Credimax", verr.Gateway.Name)
	after := w.row(gw.ID)
	require.Equal(t, before.Secret, after.Secret)
	require.Equal(t, before.Name, after.Name)
	require.Equal(t, before.CapabilitiesCheckedAt, after.CapabilitiesCheckedAt)
	require.Nil(t, after.CheckFailedAt)
}

func TestARotationCanRenameInTheSameStep(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("old")

	updated, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Name: ptr.To(" BBK "), Password: ptr.To("new")})

	require.NoError(t, err)
	require.Equal(t, "BBK", updated.Name)
	require.Equal(t, "new", w.storedPassword(gw.ID))
}

func TestBadUpdatesWriteNothing(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("old")
	before := w.row(gw.ID)

	for name, r := range map[string]UpdateGatewayRequest{
		"empty password with a name": {Name: ptr.To("Fine"), Password: ptr.To("")},
		"empty name with a password": {Name: ptr.To(" "), Password: ptr.To("new")},
		"empty name":                 {Name: ptr.To("")},
	} {
		r.ID = gw.ID
		_, err := w.gateways.Update(w.ctx, r)
		require.ErrorIs(t, err, ErrInvalid, name)
	}

	after := w.row(gw.ID)
	require.Equal(t, before.Name, after.Name)
	require.Equal(t, before.Secret, after.Secret)
	require.Equal(t, []string{"old"}, w.builtPasswords())
}

func TestRenamingKeepsThePassword(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	before := w.row(gw.ID)

	renamed, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Name: ptr.To("  BBK  ")})

	require.NoError(t, err)
	require.Equal(t, "BBK", renamed.Name)
	require.Equal(t, before.Secret, w.row(gw.ID).Secret)
	require.Len(t, w.built, 1)
}

func TestAPasswordCanBeReplacedWhenTheOldOneCannotBeOpened(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("old")
	_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(gw.ID)))
	require.NoError(t, err)
	w.replaceSecret(gw.ID, []byte{9, 1, 2, 3})

	_, err = w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))
	require.ErrorContains(t, err, "key version 9")
	var verr *VerificationError
	require.ErrorAs(t, err, &verr)
	require.Equal(t, reason.GatewayPasswordUnreadable, verr.Gateway.CheckFailure)
	require.NotNil(t, w.row(gw.ID).CheckFailedAt)
	require.Contains(t, w.logs.String(), `"alert":"gateway_check_failed"`)

	_, err = w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Password: ptr.To("new")})

	require.NoError(t, err)
	require.Equal(t, "new", w.storedPassword(gw.ID))
}

func TestARefreshNeverUndoesARotation(t *testing.T) {
	for name, oldRefusedByThen := range map[string]bool{
		"old password still accepted":  false,
		"old password already revoked": true,
	} {
		t.Run(name, func(t *testing.T) {
			w := newConnectWorld(t)
			gw := w.connect("old")
			held := w.holdNextCheck("old")
			refreshed := make(chan error, 1)
			go func() {
				_, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))
				refreshed <- err
			}()
			waitFor(t, held)

			_, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Password: ptr.To("new")})
			require.NoError(t, err)
			w.refuse("old", oldRefusedByThen)
			close(held.release)

			require.ErrorIs(t, <-refreshed, ErrConflict)
			require.Equal(t, "new", w.storedPassword(gw.ID))
			require.Nil(t, w.row(gw.ID).CheckFailedAt)
		})
	}
}

func TestTwoRotationsNeverLoseTheLaterOne(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("old")
	held := w.holdNextCheck("first")
	first := make(chan error, 1)
	go func() {
		_, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Password: ptr.To("first")})
		first <- err
	}()
	waitFor(t, held)

	_, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Password: ptr.To("second")})
	require.NoError(t, err)
	close(held.release)

	require.ErrorIs(t, <-first, ErrConflict)
	require.Equal(t, "second", w.storedPassword(gw.ID))
}

func TestAFailedRefreshIsRecordedAndAlerted(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(gw.ID)))
	require.NoError(t, err)
	w.refuse("pass", true)

	_, err = w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))

	var verr *VerificationError
	require.ErrorAs(t, err, &verr)
	require.Equal(t, []money.Currency{"BHD"}, verr.Gateway.RoutedCurrencies, "a failed check keeps its currencies; only the alert goes out")
	require.NotNil(t, verr.Gateway.CheckFailedAt)
	require.Equal(t, reason.GatewayCredentialsRefused, verr.Gateway.CheckFailure)
	require.Equal(t, gw.CapabilitiesCheckedAt, verr.Gateway.CapabilitiesCheckedAt)
	require.Contains(t, w.logs.String(), `"alert":"gateway_check_failed"`)

	_, err = w.gateways.Deactivate(w.ctx, DeactivateGatewayRequest(w.by(gw.ID)))
	require.NoError(t, err)
	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(gw.ID)))
	require.ErrorIs(t, err, ErrConflict)
	requireReason(t, err, reason.GatewayCheckFailed)

	w.refuse("pass", false)
	healthy, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))
	require.NoError(t, err)
	require.Nil(t, healthy.CheckFailedAt)
	require.Empty(t, healthy.CheckFailure)
	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(gw.ID)))
	require.NoError(t, err)
}

func TestAFailedRefreshOfAnInactiveGatewayDoesNotAlert(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	w.refuse("pass", true)

	_, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))

	require.ErrorIs(t, err, gateway.ErrInvalidCredentials)
	require.NotContains(t, w.logs.String(), "gateway_check_failed")
}

func TestARefreshChecksWithTheStoredPassword(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("stored")

	refreshed, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))

	require.NoError(t, err)
	require.Equal(t, []string{"stored", "stored"}, w.builtPasswords())
	require.True(t, refreshed.CapabilitiesCheckedAt.After(*gw.CapabilitiesCheckedAt))
}

func TestConnectRefusesBadInput(t *testing.T) {
	w := newConnectWorld(t)
	for name, change := range map[string]func(*CreateGatewayRequest){
		"host with scheme": func(r *CreateGatewayRequest) { r.Credentials.Host = "https://credimax.gateway.mastercard.com" },
		"host with path":   func(r *CreateGatewayRequest) { r.Credentials.Host = "credimax.gateway.mastercard.com/api" },
		"host with port":   func(r *CreateGatewayRequest) { r.Credentials.Host = "credimax.gateway.mastercard.com:8443" },
		"another host":     func(r *CreateGatewayRequest) { r.Credentials.Host = "evil.example" },
		"an internal ip":   func(r *CreateGatewayRequest) { r.Credentials.Host = "10.0.0.7" },
		"no host":          func(r *CreateGatewayRequest) { r.Credentials.Host = "" },
		"bad merchant id":  func(r *CreateGatewayRequest) { r.Credentials.MerchantID = "TEST 1" },
		"no password":      func(r *CreateGatewayRequest) { r.Credentials.Password = "" },
		"no name":          func(r *CreateGatewayRequest) { r.Name = "  " },
		"long name":        func(r *CreateGatewayRequest) { r.Name = strings.Repeat("n", 101) },
		"unknown type":     func(r *CreateGatewayRequest) { r.Type = "stripe" },
		"unknown env":      func(r *CreateGatewayRequest) { r.Environment = "staging" },
	} {
		r := w.request("pass")
		change(&r)
		_, err := w.gateways.Create(w.ctx, r)
		require.ErrorIs(t, err, ErrInvalid, name)
	}
	require.Empty(t, w.built)
	list, err := w.gateways.List(w.ctx, ListGatewaysRequest{AccountID: w.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Empty(t, list.Items)
}

func TestAStoredHostIsCheckedAgainBeforeUse(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	row := w.row(gw.ID)
	row.Config = []byte(`{"host":"evil.example","merchant_id":"TEST1234"}`)

	_, err := w.adapters.Adapter(w.ctx, row)

	require.ErrorIs(t, err, ErrInvalid)
	requireReason(t, err, reason.GatewayHostInvalid)
	require.Equal(t, []string{"pass"}, w.builtPasswords())
}

func TestOnlyMembersSeeAGateway(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	_, stranger := w.seed.AccountWithOwner()
	sctx := WithCaller(w.ctx, User{UserID: stranger.ID})
	theirs := GetGatewayRequest{ID: gw.ID}

	_, err := w.gateways.Create(sctx, w.request("pass"))
	require.ErrorIs(t, err, ErrNotFound)

	for name, call := range map[string]func() error{
		"get": func() error { _, err := w.gateways.Get(sctx, theirs); return err },
		"rename": func() error {
			_, err := w.gateways.Update(sctx, UpdateGatewayRequest{ID: gw.ID, Name: ptr.To("x")})
			return err
		},
		"rotate": func() error {
			_, err := w.gateways.Update(sctx, UpdateGatewayRequest{ID: gw.ID, Password: ptr.To("x")})
			return err
		},
		"activate":   func() error { _, err := w.gateways.Activate(sctx, ActivateGatewayRequest(theirs)); return err },
		"deactivate": func() error { _, err := w.gateways.Deactivate(sctx, DeactivateGatewayRequest(theirs)); return err },
		"refresh": func() error {
			_, err := w.gateways.RefreshCapabilities(sctx, RefreshCapabilitiesRequest(theirs))
			return err
		},
		"delete": func() error { return w.gateways.Delete(sctx, DeleteGatewayRequest(theirs)) },
	} {
		require.ErrorIs(t, call(), ErrNotFound, name)
	}
	list, err := w.gateways.List(sctx, ListGatewaysRequest{AccountID: w.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Empty(t, list.Items)
	require.Equal(t, "Credimax", w.row(gw.ID).Name)
	require.Len(t, w.built, 1)
}

func TestADeletedAccountHidesItsGateways(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	_, err := w.db.Pool.Exec(w.ctx, "UPDATE accounts SET deleted_at = NOW() WHERE id = $1", w.account.ID)
	require.NoError(t, err)

	_, err = w.gateways.Get(w.ctx, w.by(gw.ID))
	require.ErrorIs(t, err, ErrNotFound)
	list, err := w.gateways.List(w.ctx, ListGatewaysRequest{AccountID: w.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Empty(t, list.Items)
}

func TestEachCurrencyGoesThroughOneGateway(t *testing.T) {
	w := newConnectWorld(t)
	w.offer("BAHRAIN", "BHD")
	w.offer("SAUDI", "SAR")
	w.offer("BOTH", "BHD", "SAR", "XAU")
	bahrain := w.connectMerchant("pass", "BAHRAIN")
	saudi := w.connectMerchant("pass", "SAUDI")
	both := w.connectMerchant("pass", "BOTH")
	liveRequest := w.request("pass")
	liveRequest.Environment = store.EnvironmentLive
	live, err := w.gateways.Create(w.ctx, liveRequest)
	require.NoError(t, err)

	first, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(bahrain.ID)))
	require.NoError(t, err)
	require.Equal(t, []money.Currency{"BHD"}, first.RoutedCurrencies)
	again, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(bahrain.ID)))
	require.NoError(t, err)
	require.Equal(t, first.UpdatedAt, again.UpdatedAt, "activating again changes nothing")
	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(saudi.ID)))
	require.NoError(t, err)
	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(live.ID)))
	require.NoError(t, err)
	require.Equal(t, []string{"BHD"}, w.routed(bahrain.ID))
	require.Equal(t, []string{"SAR"}, w.routed(saudi.ID), "two gateways take payments side by side, one currency each")

	took, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(both.ID)))
	require.NoError(t, err)
	require.Equal(t, []money.Currency{"BHD", "SAR"}, took.RoutedCurrencies, "it takes every currency it accepts, never one that is not money")
	require.Empty(t, w.routed(bahrain.ID))
	require.Empty(t, w.routed(saudi.ID))
	require.True(t, w.row(bahrain.ID).UpdatedAt.After(first.UpdatedAt), "a gateway that lost its currencies shows it changed")
	require.Equal(t, []string{"BHD"}, w.routed(live.ID), "live is untouched by a switch in test")

	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(saudi.ID)))
	require.NoError(t, err)
	require.Equal(t, []string{"BHD"}, w.routed(both.ID), "taking SAR back leaves BHD where it was")
	off, err := w.gateways.Deactivate(w.ctx, DeactivateGatewayRequest(w.by(both.ID)))
	require.NoError(t, err)
	require.Empty(t, off.RoutedCurrencies)
	require.Equal(t, []string{"SAR"}, w.routed(saudi.ID))
}

func TestAGatewayThatAcceptsNoCurrencyCannotTakePayments(t *testing.T) {
	w := newConnectWorld(t)
	w.offer("NOTHING", "XAU")
	gw := w.connectMerchant("pass", "NOTHING")

	_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(gw.ID)))

	requireReason(t, err, reason.GatewayTakesNoCurrency)
	require.Empty(t, w.routed(gw.ID))
}

func TestACheckMovesCurrenciesWithWhatTheGatewayAccepts(t *testing.T) {
	w := newConnectWorld(t)
	w.offer("MAIN", "BHD", "SAR")
	w.offer("OTHER", "USD")
	main := w.connectMerchant("pass", "MAIN")
	other := w.connectMerchant("pass", "OTHER")
	_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(main.ID)))
	require.NoError(t, err)
	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(other.ID)))
	require.NoError(t, err)

	w.offer("MAIN", "BHD", "USD", "KWD")
	checked, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(main.ID)))

	require.NoError(t, err)
	require.Equal(t, []money.Currency{"BHD", "KWD"}, checked.RoutedCurrencies, "SAR is gone at the bank, KWD is new, USD stays with the gateway that has it")
	require.Equal(t, []string{"USD"}, w.routed(other.ID))
	require.Contains(t, w.logs.String(), `"alert":"gateway_currency_lost"`)
	require.Contains(t, w.logs.String(), `"currencies":"SAR"`)

	w.offer("OTHER", "USD", "JPY")
	quiet, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(other.ID)))
	require.NoError(t, err)
	require.Equal(t, []money.Currency{"JPY", "USD"}, quiet.RoutedCurrencies)
	inactive := w.connectMerchant("pass", "IDLE")
	w.offer("IDLE", "EUR")
	idle, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(inactive.ID)))
	require.NoError(t, err)
	require.Empty(t, idle.RoutedCurrencies, "a gateway that is off stays off whatever it finds")
}

func TestACheckThatFindsNoCurrencyKeepsPaymentsGoing(t *testing.T) {
	w := newConnectWorld(t)
	w.offer("MAIN", "BHD", "SAR")
	main := w.connectMerchant("pass", "MAIN")
	_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(main.ID)))
	require.NoError(t, err)

	w.offer("MAIN")
	checked, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(main.ID)))

	require.NoError(t, err)
	require.Equal(t, []money.Currency{"BHD", "SAR"}, checked.RoutedCurrencies, "an empty answer from the bank is more likely a glitch than a merchant that takes nothing")
	require.Contains(t, w.logs.String(), `"alert":"gateway_currency_lost"`)
	require.Contains(t, w.logs.String(), `"currencies":"BHD,SAR"`)
}

func TestSwitchingAtTheSameTimeLeavesOneGatewayPerCurrency(t *testing.T) {
	w := newConnectWorld(t)
	ids := []uuid.UUID{w.connectMerchant("pass", "TEST1").ID, w.connectMerchant("pass", "TEST2").ID, w.connectMerchant("pass", "TEST3").ID, w.connectMerchant("pass", "TEST4").ID}
	errs := make(chan error, len(ids))
	var start sync.WaitGroup
	start.Add(1)
	for _, id := range ids {
		go func() {
			start.Wait()
			_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(id)))
			errs <- err
		}()
	}
	start.Done()

	for range ids {
		require.NoError(t, <-errs)
	}
	taking := 0
	for _, id := range ids {
		if len(w.routed(id)) > 0 {
			taking++
		}
	}
	require.Equal(t, 1, taking)
}

func TestADeletedGatewayIsGoneForEveryCall(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(gw.ID)))
	require.NoError(t, err)

	require.NoError(t, w.gateways.Delete(w.ctx, DeleteGatewayRequest(w.by(gw.ID))))

	row := w.row(gw.ID)
	require.NotNil(t, row.DeletedAt)
	require.Empty(t, w.routed(gw.ID), "a removed gateway takes no currency")
	for name, call := range map[string]func() error{
		"get": func() error { _, err := w.gateways.Get(w.ctx, w.by(gw.ID)); return err },
		"rename": func() error {
			_, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Name: ptr.To("x")})
			return err
		},
		"rotate": func() error {
			_, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Password: ptr.To("x")})
			return err
		},
		"activate": func() error { _, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(gw.ID))); return err },
		"deactivate": func() error {
			_, err := w.gateways.Deactivate(w.ctx, DeactivateGatewayRequest(w.by(gw.ID)))
			return err
		},
		"refresh": func() error {
			_, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))
			return err
		},
		"delete": func() error { return w.gateways.Delete(w.ctx, DeleteGatewayRequest(w.by(gw.ID))) },
	} {
		require.ErrorIs(t, call(), ErrNotFound, name)
	}
}

func TestADeleteDuringACheckIsNotUndone(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	held := w.holdNextCheck("pass")
	refreshed := make(chan error, 1)
	go func() {
		_, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))
		refreshed <- err
	}()
	waitFor(t, held)

	require.NoError(t, w.gateways.Delete(w.ctx, DeleteGatewayRequest(w.by(gw.ID))))
	close(held.release)

	require.ErrorIs(t, <-refreshed, ErrNotFound)
	require.NotNil(t, w.row(gw.ID).DeletedAt)
}

func TestARenameDuringACheckIsKept(t *testing.T) {
	for name, check := range map[string]func(w *connectWorld, id uuid.UUID) error{
		"refresh": func(w *connectWorld, id uuid.UUID) error {
			_, err := w.gateways.RefreshCapabilities(w.ctx, RefreshCapabilitiesRequest(w.by(id)))
			return err
		},
		"password only": func(w *connectWorld, id uuid.UUID) error {
			_, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: id, Password: ptr.To("pass")})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newConnectWorld(t)
			gw := w.connect("pass")
			held := w.holdNextCheck("pass")
			done := make(chan error, 1)
			go func() { done <- check(w, gw.ID) }()
			waitFor(t, held)

			_, err := w.gateways.Update(w.ctx, UpdateGatewayRequest{ID: gw.ID, Name: ptr.To("BBK")})
			require.NoError(t, err)
			close(held.release)

			require.NoError(t, <-done)
			require.Equal(t, "BBK", w.row(gw.ID).Name)
		})
	}
}

func TestActivationRefusesAGatewayWhoseCheckJustFailed(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	row := w.row(gw.ID)
	_, err := w.q.SetGatewayCheckFailed(w.ctx, store.SetGatewayCheckFailedParams{ID: gw.ID, CheckedSecret: row.Secret, CheckError: ptr.To("refused")})
	require.NoError(t, err)

	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(gw.ID)))

	requireReason(t, err, reason.GatewayCheckFailed)
	require.Empty(t, w.routed(gw.ID))
}

func TestTheSameMerchantCannotBeConnectedTwice(t *testing.T) {
	w := newConnectWorld(t)
	_, err := w.gateways.Create(w.ctx, w.request("wrong"))
	require.ErrorIs(t, err, gateway.ErrInvalidCredentials)

	_, err = w.gateways.Create(w.ctx, w.request("right"))
	require.ErrorIs(t, err, ErrConflict)
	requireReason(t, err, reason.GatewayAlreadyConnected)

	liveRequest := w.request("right")
	liveRequest.Environment = store.EnvironmentLive
	_, err = w.gateways.Create(w.ctx, liveRequest)
	require.NoError(t, err)
}

func TestTheResolverDecryptsTheStoredPassword(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("for-payments")

	adapter, err := w.adapters.Adapter(w.ctx, w.row(gw.ID))

	require.NoError(t, err)
	require.NotNil(t, adapter)
	require.Equal(t, []string{"for-payments", "for-payments"}, w.builtPasswords())
}

func TestSecretsOpenOnlyForTheirOwnGateway(t *testing.T) {
	w := newConnectWorld(t)
	mine := w.connectMerchant("mine", "TEST1")
	other := w.connectMerchant("other", "TEST2")
	w.replaceSecret(other.ID, w.row(mine.ID).Secret)

	_, err := w.adapters.Adapter(w.ctx, w.row(other.ID))
	require.ErrorContains(t, err, "decrypt gateway")

	sealed, err := w.adapters.seal(mine.ID, "pw")
	require.NoError(t, err)
	other9 := append([]byte{}, sealed...)
	other9[0] = 9
	_, err = w.adapters.open(mine.ID, other9)
	require.ErrorContains(t, err, "key version 9")
	tampered := append([]byte{}, sealed...)
	tampered[len(tampered)-1] ^= 1
	_, err = w.adapters.open(mine.ID, tampered)
	require.Error(t, err)
	_, err = w.adapters.open(mine.ID, []byte{1})
	require.Error(t, err)

	_, err = NewAdapters(AdaptersConfig{EncryptionKey: []byte("short"), RequestLog: NewRequestLog(w.q)})
	require.Error(t, err)
}

func TestTheCheckIsRecordedInTheRequestLog(t *testing.T) {
	w := newConnectWorld(t)
	var asked []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(http.StatusCreated)
		_, _ = rw.Write([]byte(`{"result":"SUCCESS","paymentTypes":{"card":{"cardTypes":[{"cardType":"MASTERCARD"}],"currencies":[{"currency":"BHD"}]}}}`))
	}))
	t.Cleanup(srv.Close)
	transport := srv.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig.ServerName = "example.com"
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	adapters, err := NewAdapters(AdaptersConfig{EncryptionKey: w.key, RequestLog: NewRequestLog(w.q)})
	require.NoError(t, err)
	adapters.transport = transport
	gateways := w.service(adapters)
	r := w.request("real-pass")
	r.Credentials.Host = "test.gateway.mastercard.com"

	gw, err := gateways.Create(w.ctx, r)

	require.NoError(t, err)
	require.Equal(t, []gateway.CardBrand{gateway.BrandMastercard}, gw.Capabilities.CardBrands)
	require.Equal(t, []string{"POST /api/rest/version/100/merchant/TEST1234/paymentOptionsInquiry"}, asked)
	rows, err := w.q.ListGatewayRequestsForGateway(w.ctx, store.ListGatewayRequestsForGatewayParams{GatewayID: gw.ID, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, w.account.ID, rows[0].AccountID)
	require.Equal(t, store.EnvironmentTest, rows[0].Environment)
	require.Nil(t, rows[0].PaymentIntentID)
	require.Contains(t, rows[0].RequestHeaders, "Authorization: [redacted]")
	require.NotContains(t, rows[0].RequestHeaders, "real-pass")
	require.NotNil(t, rows[0].FinishedAt)
}

func TestAnUnknownCheckAnswerSuggestsTheAPIVersion(t *testing.T) {
	require.Equal(t, reason.GatewayCheckRejected, checkFailure(errors.New("odd")))
	unreachable := &Gateway{Host: "nope.example", CheckFailure: checkFailure(gateway.ErrNotSent)}
	require.Equal(t, reason.Params{"host": "nope.example"}, unreachable.CheckFailureParams())
}

func TestTheCheckoutLoadsScriptsOnlyFromTheGatewaysOwnHost(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")

	assets, err := w.adapters.ClientAssets(w.row(gw.ID))

	require.NoError(t, err)
	require.Equal(t, []string{"https://credimax.gateway.mastercard.com"}, assets.Origins)
	require.Len(t, assets.Scripts, 1)
	require.True(t, strings.HasPrefix(assets.Scripts[0], "https://credimax.gateway.mastercard.com/form/version/"), assets.Scripts[0])
	require.True(t, strings.HasSuffix(assets.Scripts[0], "/session.js"), assets.Scripts[0])
	require.Empty(t, w.builtPasswords()[1:], "naming the origins and scripts builds no adapter and calls nothing")
}

func TestTheDailyRefreshChecksEveryActiveGateway(t *testing.T) {
	w := newConnectWorld(t)
	active := w.connect("pass")
	_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest{ID: active.ID})
	require.NoError(t, err)
	w.connectMerchant("pass", "TEST5678")
	jobs := &Jobs{c: w.gateways.c, gateways: w.gateways}

	require.NoError(t, (&refreshDue{c: jobs.c}).Work(w.ctx, &river.Job[RefreshDueArgs]{JobRow: &rivertype.JobRow{}}))
	var queuedArgs []string
	rows, err := w.db.Pool.Query(w.ctx, "SELECT args::text FROM river.river_job WHERE kind = 'payments.gateways_refresh'")
	require.NoError(t, err)
	for rows.Next() {
		var a string
		require.NoError(t, rows.Scan(&a))
		queuedArgs = append(queuedArgs, a)
	}
	require.NoError(t, rows.Err())
	require.Len(t, queuedArgs, 1)
	require.JSONEq(t, `{"gateway_id":"`+active.ID.String()+`"}`, queuedArgs[0])

	refresh := &refreshGateway{g: w.gateways}
	jobCtx := zerolog.New(w.logs).WithContext(context.Background())
	before := len(w.builtPasswords())
	require.NoError(t, refresh.Work(jobCtx, &river.Job[RefreshGatewayArgs]{JobRow: &rivertype.JobRow{}, Args: RefreshGatewayArgs{GatewayID: active.ID}}))
	require.Len(t, w.builtPasswords(), before+1)

	w.refuse("pass", true)
	w.logs.Reset()
	require.NoError(t, refresh.Work(jobCtx, &river.Job[RefreshGatewayArgs]{JobRow: &rivertype.JobRow{}, Args: RefreshGatewayArgs{GatewayID: active.ID}}), "a failed check is recorded and alerted, not retried")
	require.NotNil(t, w.row(active.ID).CheckError)
	require.Contains(t, w.logs.String(), `"alert":"gateway_check_failed"`)

	require.NoError(t, w.gateways.Delete(w.ctx, DeleteGatewayRequest{ID: active.ID}))
	before = len(w.builtPasswords())
	require.NoError(t, refresh.Work(jobCtx, &river.Job[RefreshGatewayArgs]{JobRow: &rivertype.JobRow{}, Args: RefreshGatewayArgs{GatewayID: active.ID}}))
	require.Len(t, w.builtPasswords(), before, "a deleted gateway is not checked")
}

func TestATestGatewayNeverShowsInLive(t *testing.T) {
	w := newConnectWorld(t)
	test := w.connect("pass")
	_, err := w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(test.ID)))
	require.NoError(t, err)

	live, err := w.gateways.List(w.ctx, ListGatewaysRequest{AccountID: w.account.ID, Environment: store.EnvironmentLive})
	require.NoError(t, err)
	require.Empty(t, live.Items)
	liveSettings, err := w.settings.Get(w.ctx, GetPaymentSettingsRequest{AccountID: w.account.ID, Environment: store.EnvironmentLive})
	require.NoError(t, err)
	require.Empty(t, liveSettings.Currencies, "a test gateway takes no live payments")

	tested, err := w.gateways.List(w.ctx, ListGatewaysRequest{AccountID: w.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Len(t, tested.Items, 1)
}
