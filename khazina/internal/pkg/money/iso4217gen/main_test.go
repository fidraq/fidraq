package main

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestACurrencyISOWithdrawsStaysKnownSoOldPaymentsStillRead(t *testing.T) {
	out := filepath.Join(t.TempDir(), "currencies_gen.go")
	require.NoError(t, writeGo(out, "2026-01-01", []currency{{code: "BHD", exponent: 3}, {code: "HRK", exponent: 2}}))

	before, err := previous(out)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"BHD": 3, "HRK": 2}, before)

	now, err := keepWithdrawn([]currency{{code: "BHD", exponent: 3}, {code: "SAR", exponent: 2}}, before)
	require.NoError(t, err)
	require.Equal(t, []currency{{code: "BHD", exponent: 3}, {code: "HRK", exponent: 2, withdrawn: true}, {code: "SAR", exponent: 2}}, now)

	require.NoError(t, writeGo(out, "2026-06-01", now))
	again, err := previous(out)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"BHD": 3, "HRK": 2, "SAR": 2}, again, "a withdrawn code is kept on every later run too")
}

func TestADecimalsChangeNeedsAPerson(t *testing.T) {
	_, err := keepWithdrawn([]currency{{code: "ISK", exponent: 2}}, map[string]int{"ISK": 0})
	require.ErrorContains(t, err, "ISK changes from 0 to 2 decimals")
}

func TestTheFirstRunHasNothingBefore(t *testing.T) {
	before, err := previous(filepath.Join(t.TempDir(), "missing.go"))
	require.NoError(t, err)
	require.Empty(t, before)
}
