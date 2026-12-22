package money

import (
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func TestAmountsReadInThePagesLanguageWithDigitsFromZeroToNine(t *testing.T) {
	for _, tc := range []struct {
		amount   MinorAmount
		currency Currency
		lang     language.Tag
		want     string
	}{
		{1250, "BHD", language.English, "1.250 BHD"},
		{1250, "BHD", language.Arabic, "1.250 د.ب.\u200f"},
		{15000, "SAR", language.Arabic, "150.00 ر.س.\u200f"},
		{123456789125, "KWD", language.Arabic, "123456789.125 د.ك.\u200f"},
		{100, "JPY", language.Arabic, "100 JP¥"},
	} {
		got, err := tc.amount.Display(tc.currency, tc.lang)
		require.NoError(t, err)
		require.Equal(t, tc.want, got, "%s %s", tc.currency, tc.lang)
	}
}

func TestTheNamesListHoldsOnlyNamesThatDifferFromTheCode(t *testing.T) {
	names := Names(language.Arabic)
	require.Equal(t, "د.ب.\u200f", names["BHD"])
	require.Equal(t, "ر.س.\u200f", names["SAR"])
	for c, name := range names {
		require.NotEqual(t, string(c), name)
	}
	require.Empty(t, Names(language.English))
}
