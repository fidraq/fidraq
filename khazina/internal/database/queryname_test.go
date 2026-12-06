package database

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLSpansAreNamedAfterTheirQuery(t *testing.T) {
	require.Equal(t, "LockPaymentIntent", QueryName("-- name: LockPaymentIntent :one\nSELECT * FROM payment_intents WHERE id = $1 FOR UPDATE\n"))
	require.Equal(t, "SELECT", QueryName("select 1"))
	require.Equal(t, "query", QueryName("  "))
}
