package phone

import (
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/nyaruka/phonenumbers/v2"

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

func withoutTrunk(t Table, code int, digits string) string {
	trunk, ok := t.Trunk[strconv.Itoa(code)]
	if !ok {
		return digits
	}
	found := regexp.MustCompile("^(?:" + trunk.Prefix + ")").FindString(digits)
	if found == "" {
		return digits
	}
	general := regexp.MustCompile("^(?:" + trunk.General + ")$")
	if general.MatchString(digits) && !general.MatchString(digits[len(found):]) {
		return digits
	}
	return digits[len(found):]
}

func regionOf(t Table, code int, typed string) string {
	national := withoutTrunk(t, code, typed)
	for _, region := range t.Shared[strconv.Itoa(code)] {
		if digits, ok := t.Leading[region]; ok {
			if regexp.MustCompile("^(?:" + digits + ")").MatchString(national) {
				return region
			}
			continue
		}
		numbers := t.Numbers[region]
		if fits(numbers.General, national) && slices.ContainsFunc(numbers.Kinds, func(p Pattern) bool { return fits(p, national) }) {
			return region
		}
	}
	return ""
}

func fits(p Pattern, national string) bool {
	if len(p.Lengths) > 0 && !slices.Contains(p.Lengths, int32(len(national))) {
		return false
	}
	return regexp.MustCompile("^(?:" + p.Digits + ")$").MatchString(national)
}

func TestThePagesTableTellsSharedCodesApartExactlyAsTheServerDoes(t *testing.T) {
	table, err := ClientTable()
	require.NoError(t, err)
	numbers := []string{"+14165550123", "+12125550123", "+16135550123", "+18005550123", "+12425550123", "+441481256789", "+447781123456", "+441534456789", "+441624756789", "+442071234567", "+77012345678", "+79123456789", "+61891621234", "+61412345678", "+262269612345", "+262639123456"}
	for _, regions := range table.Shared {
		for _, region := range regions {
			for kind := phonenumbers.FIXED_LINE; kind <= phonenumbers.VOICEMAIL; kind++ {
				if example := phonenumbers.GetExampleNumberForTypeInRegion(region, kind); example != nil {
					numbers = append(numbers, phonenumbers.Format(example, phonenumbers.E164))
				}
			}
		}
	}
	checked := 0
	for _, e164 := range numbers {
		number, err := phonenumbers.Parse(e164, "")
		require.NoError(t, err, e164)
		require.NotEmpty(t, table.Shared[strconv.Itoa(int(number.GetCountryCode()))], e164)
		want := phonenumbers.GetRegionCodeForNumber(number)
		require.Equal(t, want, regionOf(table, int(number.GetCountryCode()), phonenumbers.GetNationalSignificantNumber(number)), e164)
		require.Equal(t, want, regionOf(table, int(number.GetCountryCode()), regexp.MustCompile(`\D`).ReplaceAllString(phonenumbers.Format(number, phonenumbers.NATIONAL), "")), "%s written the way its country writes it, trunk prefix and all", e164)
		checked++
	}
	require.Greater(t, checked, 200)
	require.Equal(t, "RU", regionOf(table, 7, "8001234567"), "a Russian freephone starts with 8 and keeps it")
	collection, err := phonenumbers.MetadataCollection()
	require.NoError(t, err)
	mains := map[string]bool{}
	for _, regions := range table.Shared {
		mains[regions[0]] = true
	}
	for _, m := range collection.GetMetadata() {
		if mains[m.GetId()] {
			require.Empty(t, m.GetNationalPrefixTransformRule(), "%s: the page strips the trunk prefix and never rewrites it, so no shared code may need a rewrite", m.GetId())
		}
	}
	require.Equal(t, "CA", regionOf(table, 1, "4165550123"))
	require.Empty(t, regionOf(table, 1, "416"), "a number still being typed names no country until it is whole")
}
