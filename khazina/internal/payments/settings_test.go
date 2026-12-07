package payments

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

func TestTheDefaultCurrencyIsOneTheAccountCanCharge(t *testing.T) {
	w := newConnectWorld(t)
	test := GetPaymentSettingsRequest{AccountID: w.account.ID, Environment: store.EnvironmentTest}
	set := func(code money.Currency) (*PaymentSettings, error) {
		return w.settings.Update(w.ctx, UpdatePaymentSettingsRequest{AccountID: w.account.ID, Environment: store.EnvironmentTest, DefaultCurrency: &code})
	}

	empty, err := w.settings.Get(w.ctx, test)
	require.NoError(t, err)
	require.Empty(t, empty.DefaultCurrency, "nothing to charge, nothing to default to")
	require.Empty(t, empty.Currencies)
	require.Nil(t, empty.UpdatedAt)

	w.offer("SAUDI", "SAR")
	w.offer("BAHRAIN", "BHD", "KWD")
	saudi := w.connectMerchant("pass", "SAUDI")
	bahrain := w.connectMerchant("pass", "BAHRAIN")
	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(saudi.ID)))
	require.NoError(t, err)
	only, err := w.settings.Get(w.ctx, test)
	require.NoError(t, err)
	require.Equal(t, money.Currency("SAR"), only.DefaultCurrency, "with one currency there is nothing to pick")

	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(bahrain.ID)))
	require.NoError(t, err)
	unpicked, err := w.settings.Get(w.ctx, test)
	require.NoError(t, err)
	require.Equal(t, []money.Currency{"BHD", "KWD", "SAR"}, unpicked.Currencies)
	require.Empty(t, unpicked.DefaultCurrency, "with several, the merchant picks; nothing is guessed")

	picked, err := set("BHD")
	require.NoError(t, err)
	require.Equal(t, money.Currency("BHD"), picked.DefaultCurrency)
	require.NotNil(t, picked.UpdatedAt)
	live, err := w.settings.Get(w.ctx, GetPaymentSettingsRequest{AccountID: w.account.ID, Environment: store.EnvironmentLive})
	require.NoError(t, err)
	require.Empty(t, live.DefaultCurrency, "test and live keep their own settings")

	_, err = set("USD")
	requireReason(t, err, reason.CurrencyNotAccepted)
	_, err = set("XAU")
	requireReason(t, err, reason.CurrencyUnknown)
	_, err = w.settings.Update(w.ctx, UpdatePaymentSettingsRequest{AccountID: w.account.ID, Environment: store.EnvironmentTest})
	requireReason(t, err, reason.NothingToUpdate)

	_, err = w.gateways.Deactivate(w.ctx, DeactivateGatewayRequest(w.by(bahrain.ID)))
	require.NoError(t, err)
	orphaned, err := w.settings.Get(w.ctx, test)
	require.NoError(t, err)
	require.Equal(t, money.Currency("SAR"), orphaned.DefaultCurrency, "a default no gateway takes any more is not offered; SAR is now the only currency")
	_, err = w.gateways.Activate(w.ctx, ActivateGatewayRequest(w.by(bahrain.ID)))
	require.NoError(t, err)
	back, err := w.settings.Get(w.ctx, test)
	require.NoError(t, err)
	require.Equal(t, money.Currency("BHD"), back.DefaultCurrency, "and comes back when a gateway takes it again")

	cleared, err := set("")
	require.NoError(t, err)
	require.Empty(t, cleared.DefaultCurrency)
}

func TestOnlyPeopleWhoManageGatewaysChangeSettings(t *testing.T) {
	w := newConnectWorld(t)
	other, _ := w.seed.AccountWithOwner()
	_, err := w.settings.Get(w.ctx, GetPaymentSettingsRequest{AccountID: other.ID, Environment: store.EnvironmentTest})
	require.ErrorIs(t, err, ErrNotFound)
	code := money.Currency("BHD")
	_, err = w.settings.Update(w.ctx, UpdatePaymentSettingsRequest{AccountID: other.ID, Environment: store.EnvironmentTest, DefaultCurrency: &code})
	require.ErrorIs(t, err, ErrNotFound)
}
