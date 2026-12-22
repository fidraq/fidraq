package checkout

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

func TestEveryStatusHasAnAPIValue(t *testing.T) {
	for _, s := range store.AllCheckoutSessionStatusValues() {
		require.Contains(t, sessionStates, s)
	}
	for _, s := range store.AllPaymentIntentStatusValues() {
		require.Contains(t, intentStates, s)
	}
	for _, s := range store.AllPaymentAttemptStatusValues() {
		require.Contains(t, attemptStates, s)
	}
	for _, r := range store.AllPaymentAttemptCancellationReasonValues() {
		require.Contains(t, attemptCancellations, r)
	}
}
