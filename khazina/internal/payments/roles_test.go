package payments

import (
	"testing"

	"github.com/stretchr/testify/require"

	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

func requireRoleNotAllowed(t *testing.T, err error, name string) {
	t.Helper()
	require.ErrorIs(t, err, ErrForbidden, name)
	requireReason(t, err, reason.RoleNotAllowed)
}

func TestMembersSeeGatewaysButCannotChangeThem(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("pass")
	member := WithCaller(w.ctx, User{UserID: w.seed.Teammate(w.account, identitystore.OrganizationRoleMember).ID})
	theirs := GetGatewayRequest{ID: gw.ID}

	got, err := w.gateways.Get(member, theirs)
	require.NoError(t, err)
	require.Equal(t, gw.ID, got.ID)
	list, err := w.gateways.List(member, ListGatewaysRequest{AccountID: w.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Len(t, list.Items, 1)

	for name, call := range map[string]func() error{
		"create": func() error { _, err := w.gateways.Create(member, w.request("pass")); return err },
		"rename": func() error {
			_, err := w.gateways.Update(member, UpdateGatewayRequest{ID: gw.ID, Name: ptr.To("x")})
			return err
		},
		"activate":   func() error { _, err := w.gateways.Activate(member, ActivateGatewayRequest(theirs)); return err },
		"deactivate": func() error { _, err := w.gateways.Deactivate(member, DeactivateGatewayRequest(theirs)); return err },
		"refresh": func() error {
			_, err := w.gateways.RefreshCapabilities(member, RefreshCapabilitiesRequest(theirs))
			return err
		},
		"delete": func() error { return w.gateways.Delete(member, DeleteGatewayRequest(theirs)) },
	} {
		requireRoleNotAllowed(t, call(), name)
	}
	require.Equal(t, "Credimax", w.row(gw.ID).Name)
}

func TestAdminsManageGateways(t *testing.T) {
	w := newConnectWorld(t)
	admin := WithCaller(w.ctx, User{UserID: w.seed.Teammate(w.account, identitystore.OrganizationRoleAdmin).ID})

	gw, err := w.gateways.Create(admin, w.request("pass"))
	require.NoError(t, err)
	_, err = w.gateways.Update(admin, UpdateGatewayRequest{ID: gw.ID, Name: ptr.To("Renamed")})
	require.NoError(t, err)
	require.NoError(t, w.gateways.Delete(admin, DeleteGatewayRequest{ID: gw.ID}))
}

func TestMembersTakePaymentsButCannotChangeDomains(t *testing.T) {
	s := newShop(t)
	member := WithCaller(s.ctx, User{UserID: s.seed.Teammate(s.account, identitystore.OrganizationRoleMember).ID})

	session, err := s.sessions.Create(member, CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.000", Currency: "BHD"}})
	require.NoError(t, err)
	_, err = s.sessions.Cancel(member, CancelCheckoutSessionRequest{ID: session.ID})
	require.NoError(t, err)

	domain, err := s.domains.Create(s.asUser(), CreatePaymentMethodDomainRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, DomainName: "shop.example.com"})
	require.NoError(t, err)
	_, err = s.domains.Get(member, GetPaymentMethodDomainRequest{ID: domain.ID})
	require.NoError(t, err)

	_, err = s.domains.Create(member, CreatePaymentMethodDomainRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, DomainName: "other.example.com"})
	requireRoleNotAllowed(t, err, "create domain")
	_, err = s.domains.Update(member, UpdatePaymentMethodDomainRequest{ID: domain.ID, Enabled: ptr.To(false)})
	requireRoleNotAllowed(t, err, "update domain")
}

func TestOnlyOwnersAndAdminsReadRawGatewayRequests(t *testing.T) {
	s := newShop(t)
	session, err := s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.000", Currency: "BHD"}})
	require.NoError(t, err)
	member := WithCaller(s.ctx, User{UserID: s.seed.Teammate(s.account, identitystore.OrganizationRoleMember).ID})
	admin := WithCaller(s.ctx, User{UserID: s.seed.Teammate(s.account, identitystore.OrganizationRoleAdmin).ID})

	_, err = s.intents.ListAttempts(member, ListAttemptsRequest{IntentID: session.Intent.ID})
	require.NoError(t, err)
	_, err = s.intents.ListGatewayRequests(member, ListGatewayRequestsRequest{IntentID: session.Intent.ID})
	requireRoleNotAllowed(t, err, "member reads requests")
	_, err = s.intents.ListGatewayRequests(admin, ListGatewayRequestsRequest{IntentID: session.Intent.ID})
	require.NoError(t, err)
	_, err = s.intents.ListGatewayRequests(s.asUser(), ListGatewayRequestsRequest{IntentID: session.Intent.ID})
	require.NoError(t, err)
}
