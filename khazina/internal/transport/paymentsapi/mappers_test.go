package paymentsapi

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

func TestEveryValueHasAnAPIValue(t *testing.T) {
	for _, e := range store.AllEnvironmentValues() {
		require.Contains(t, environments, e)
	}
	for _, s := range store.AllPaymentIntentStatusValues() {
		require.Contains(t, intentStates, s)
	}
	for _, r := range store.AllPaymentIntentCancellationReasonValues() {
		require.Contains(t, intentCancellations, r)
	}
	for _, s := range store.AllCheckoutSessionStatusValues() {
		require.Contains(t, sessionStates, s)
	}
	for _, s := range store.AllPaymentAttemptStatusValues() {
		require.Contains(t, attemptStates, s)
	}
	for _, r := range store.AllPaymentAttemptCancellationReasonValues() {
		require.Contains(t, attemptCancellations, r)
	}
	for _, m := range store.AllPaymentMethodTypeValues() {
		require.Contains(t, attemptMethods, m)
	}
	for _, m := range store.AllAuthenticationMethodValues() {
		require.Contains(t, authenticationMethods, m)
	}
	for _, s := range store.AllAuthenticationStatusValues() {
		require.Contains(t, authenticationResults, s)
	}
}
