package phone

import (
	"strings"
	"unicode"

	"github.com/nyaruka/phonenumbers/v2"
	"golang.org/x/text/currency"
	"golang.org/x/text/language"
)

const HomeRegion = "SA"

var regionByCurrency = onlyRegions()

func onlyRegions() map[string]string {
	regions := map[string][]string{}
	for code := range phonenumbers.GetSupportedRegions() {
		region, err := language.ParseRegion(code)
		if err != nil {
			continue
		}
		unit, ok := currency.FromRegion(region)
		if !ok {
			continue
		}
		regions[unit.String()] = append(regions[unit.String()], code)
	}
	out := map[string]string{}
	for unit, codes := range regions {
		if len(codes) == 1 {
			out[unit] = codes[0]
		}
	}
	return out
}

func RegionFor(currencyCode string) string {
	if region, ok := regionByCurrency[strings.ToUpper(currencyCode)]; ok {
		return region
	}
	return HomeRegion
}

func E164(raw, region string) (string, bool) {
	raw = strings.TrimSpace(strings.Map(dropDirectionMark, raw))
	if raw == "" {
		return "", true
	}
	if strings.ContainsFunc(raw, notDialed) {
		return "", false
	}
	number, err := phonenumbers.Parse(raw, region)
	if err != nil || !phonenumbers.IsValidNumber(number) {
		return "", false
	}
	return phonenumbers.Format(number, phonenumbers.E164), true
}

func dropDirectionMark(r rune) rune {
	if unicode.Is(unicode.Bidi_Control, r) {
		return -1
	}
	return r
}

func notDialed(r rune) bool {
	return !unicode.IsDigit(r) && !unicode.IsSpace(r) && !strings.ContainsRune("+-().", r)
}
