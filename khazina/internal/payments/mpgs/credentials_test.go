package mpgs

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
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
		require.ErrorContains(t, err, "not a Mastercard Gateway host", host)
	}
}

func TestCredentialsNeedAMerchantIDAndPassword(t *testing.T) {
	host := "credimax.gateway.mastercard.com"
	for name, c := range map[string][2]string{
		"merchant with a space": {"TEST 1", "pw"},
		"merchant too long":     {strings.Repeat("A", 41), "pw"},
		"no merchant":           {"", "pw"},
		"no password":           {"TEST1", ""},
		"password too long":     {"TEST1", strings.Repeat("p", maxPassword+1)},
	} {
		require.Error(t, CheckCredentials(host, c[0], c[1]), name)
	}
	require.NoError(t, CheckCredentials(host, strings.Repeat("A", 40), strings.Repeat("p", maxPassword)))
}
