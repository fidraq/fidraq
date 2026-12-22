package mpgs

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

func TestOnlyMastercardGatewayHostsAreAccepted(t *testing.T) {
	for _, host := range []string{
		"credimax.gateway.mastercard.com",
		"ap-gateway.mastercard.com",
		"eu-gateway.mastercard.com",
		"na-gateway.mastercard.com",
		"test-gateway.mastercard.com",
		"bank-of-x.gateway.mastercard.com",
	} {
		require.NoError(t, CheckCredentials(host, "TEST1234", "pw"), host)
	}
	for _, host := range []string{
		"evil.example",
		"gateway.mastercard.com.evil.example",
		"evilgateway.mastercard.com.example",
		"credimax.gateway.mastercard.com.",
		"credimax.gateway.mastercard.com:8443",
		"10.0.0.1",
		"[::1]",
		"localhost",
		"a.b.gateway.mastercard.com",
		"mastercard.com",
		"gateway.mastercard.com",
		"-gateway.mastercard.com",
		"CREDIMAX.gateway.mastercard.com",
		"",
	} {
		err := CheckCredentials(host, "TEST1234", "pw")
		var bad *gateway.CredentialError
		require.ErrorAs(t, err, &bad, host)
		require.Equal(t, gateway.CredentialHost, bad.Field, host)
	}
}

func TestCredentialsNeedAMerchantIDAndPassword(t *testing.T) {
	host := "credimax.gateway.mastercard.com"
	for name, c := range map[string]struct {
		merchant, password string
		field              gateway.CredentialField
	}{
		"merchant with a space": {"TEST 1", "pw", gateway.CredentialMerchantID},
		"merchant too long":     {strings.Repeat("A", 41), "pw", gateway.CredentialMerchantID},
		"no merchant":           {"", "pw", gateway.CredentialMerchantID},
		"no password":           {"TEST1", "", gateway.CredentialPassword},
		"password too long":     {"TEST1", strings.Repeat("p", maxPassword+1), gateway.CredentialPassword},
	} {
		var bad *gateway.CredentialError
		require.ErrorAs(t, CheckCredentials(host, c.merchant, c.password), &bad, name)
		require.Equal(t, c.field, bad.Field, name)
	}
	require.NoError(t, CheckCredentials(host, strings.Repeat("A", 40), strings.Repeat("p", maxPassword)))
}
