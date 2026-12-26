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

func TestTheChosenCountryReadsANumberWithoutItsCode(t *testing.T) {
	cases := map[[2]string]string{
		{"0501234567", "SA"}:         "+966501234567",
		{"50 123 4567", "SA"}:        "+966501234567",
		{"٠٥٠١٢٣٤٥٦٧", "SA"}:         "+966501234567",
		{"3600 1234", "BH"}:          "+97336001234",
		{"+973 3600 1234", "SA"}:     "+97336001234",
		{"00973 3600 1234", "SA"}:    "+97336001234",
		{"٠٠٩٧٣٣٦٠٠١٢٣٤", "SA"}:      "+97336001234",
		{"(416) 555-0123", "CA"}:     "+14165550123",
		{"3600 1234", "SA"}:          "+966 3600 1234",
		{"call me", "SA"}:            "call me",
		{"0501234567", "ZZ"}:         "0501234567",
		{"", "SA"}:                   "",
		{"\u200e050 123 4567", "SA"}: "+966501234567",
	}
	for in, want := range cases {
		require.Equal(t, want, InCountry(in[0], in[1]), in)
	}
	got, ok := E164(InCountry("3600 1234", "SA"), RegionFor("BHD"))
	require.False(t, ok, "a Bahraini local number under a chosen Saudi code is refused, not read as Bahraini because the price is in dinars: %s", got)
}

func TestAStoredNumberSplitsIntoItsCountryAndTheRest(t *testing.T) {
	for e164, want := range map[string][2]string{
		"+966501234567": {"SA", "50 123 4567"},
		"+97336001234":  {"BH", "3600 1234"},
		"+14165550123":  {"CA", "416-555-0123"},
		"+12125550123":  {"US", "212-555-0123"},
		"+77012345678":  {"KZ", "701 234 5678"},
	} {
		region, national, ok := Split(e164)
		require.True(t, ok, e164)
		require.Equal(t, want, [2]string{region, national}, e164)
	}
	_, _, ok := Split("0501234567")
	require.False(t, ok)
	_, _, ok = Split("+80012345678")
	require.False(t, ok, "a freephone number belongs to no country, so it stays whole in the box")
}

func TestThePagesTableNamesEveryCountryAndHowToTellSharedCodesApart(t *testing.T) {
	table, err := ClientTable()
	require.NoError(t, err)
	require.Len(t, table.Regions, len(Regions()))
	require.Equal(t, "US", table.Shared["1"][0], "the main country comes first")
	require.Contains(t, table.Shared["1"], "CA")
	require.Equal(t, "GB", table.Shared["44"][0])
	require.Equal(t, "RU", table.Shared["7"][0])
	require.Equal(t, "242", table.Leading["BS"])
	require.Equal(t, "7", table.Leading["KZ"])
	require.NotContains(t, table.Shared, "966")
	for region, digits := range table.Leading {
		require.Regexp(t, `^[0-9|()\[\]\-?:]+$`, digits, "%s: browsers read this pattern as is, so it may use only digits, classes and alternatives", region)
	}
}
