package phone

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestASaudiNumberIsReadHoweverItIsTyped(t *testing.T) {
	for _, typed := range []string{"0501234567", "050 123 4567", "+966 50 123 4567", "00966501234567", "966501234567", "٠٥٠١٢٣٤٥٦٧", "(050) 123-4567", "\u200e+966 50 123 4567", "+966\u200f50\u061c123 4567", "\u202a+966 50 123 4567\u202c", "\u2066050 123 4567\u2069"} {
		got, ok := E164(typed, "SA")
		require.True(t, ok, typed)
		require.Equal(t, "+966501234567", got, typed)
	}
}

func TestANumberWithoutItsCountryCodeIsReadAsTheCurrencysCountry(t *testing.T) {
	require.Equal(t, "BH", RegionFor("BHD"))
	require.Equal(t, "SA", RegionFor("sar"))
	require.Equal(t, "AE", RegionFor("AED"))
	require.Equal(t, HomeRegion, RegionFor("EUR"), "a currency many countries share names no country")
	require.Equal(t, HomeRegion, RegionFor("USD"))

	got, ok := E164("3600 1234", RegionFor("BHD"))
	require.True(t, ok)
	require.Equal(t, "+97336001234", got)
	got, ok = E164("+966501234567", RegionFor("BHD"))
	require.True(t, ok, "a number with its country code is read as written, whatever the currency")
	require.Equal(t, "+966501234567", got)
}

func TestNumbersNoCountryUsesAreRefused(t *testing.T) {
	for _, typed := range []string{"05012", "0501234567890", "+966 12", "+1 555 0100", "faisal", "+9665012345678", "123456", "+966 50 123 4567 ext 5", "0501234567x12", "0501234567;"} {
		_, ok := E164(typed, "SA")
		require.False(t, ok, typed)
	}
	got, ok := E164("  ", "SA")
	require.True(t, ok, "no number is fine; whether one is needed is the form's call")
	require.Empty(t, got)
}
