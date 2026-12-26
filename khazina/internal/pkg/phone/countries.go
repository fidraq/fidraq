package phone

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nyaruka/phonenumbers/v2"
)

func DialCode(region string) int {
	return phonenumbers.GetCountryCodeForRegion(strings.ToUpper(region))
}

func Regions() []string {
	out := make([]string, 0, len(phonenumbers.GetSupportedRegions()))
	for region := range phonenumbers.GetSupportedRegions() {
		out = append(out, region)
	}
	slices.Sort(out)
	return out
}

func InCountry(raw, region string) string {
	cleaned := strings.TrimSpace(strings.Map(dropDirectionMark, raw))
	code := DialCode(region)
	if cleaned == "" || code == 0 || strings.ContainsFunc(cleaned, notDialed) {
		return raw
	}
	if number, err := phonenumbers.Parse(cleaned, strings.ToUpper(region)); err == nil && phonenumbers.IsValidNumber(number) {
		return phonenumbers.Format(number, phonenumbers.E164)
	}
	if international(cleaned) {
		return raw
	}
	return "+" + strconv.Itoa(code) + " " + cleaned
}

func international(cleaned string) bool {
	if strings.HasPrefix(cleaned, "+") {
		return true
	}
	lead := []rune(cleaned)
	return len(lead) >= 2 && phonenumbers.NormalizeDigitsOnly(string(lead[:2])) == "00"
}

func Split(e164 string) (region, national string, ok bool) {
	number, err := phonenumbers.Parse(e164, "")
	if err != nil || !phonenumbers.IsValidNumber(number) {
		return "", "", false
	}
	region = phonenumbers.GetRegionCodeForNumber(number)
	if DialCode(region) == 0 {
		return "", "", false
	}
	prefix := "+" + strconv.Itoa(int(number.GetCountryCode())) + " "
	return region, strings.TrimPrefix(phonenumbers.Format(number, phonenumbers.INTERNATIONAL), prefix), true
}

type Table struct {
	Regions map[string]int      `json:"regions"`
	Shared  map[string][]string `json:"shared"`
	Leading map[string]string   `json:"leading"`
}

var table = sync.OnceValues(buildTable)

func ClientTable() (Table, error) {
	return table()
}

func buildTable() (Table, error) {
	collection, err := phonenumbers.MetadataCollection()
	if err != nil {
		return Table{}, err
	}
	leading := map[string]string{}
	for _, m := range collection.GetMetadata() {
		if m.GetLeadingDigits() != "" {
			leading[m.GetId()] = m.GetLeadingDigits()
		}
	}
	t := Table{Regions: map[string]int{}, Shared: map[string][]string{}, Leading: map[string]string{}}
	for _, region := range Regions() {
		t.Regions[region] = DialCode(region)
	}
	for code := range phonenumbers.GetSupportedCallingCodes() {
		regions := phonenumbers.GetRegionCodesForCountryCode(code)
		if len(regions) < 2 {
			continue
		}
		t.Shared[strconv.Itoa(code)] = regions
		for _, region := range regions {
			if digits, ok := leading[region]; ok {
				t.Leading[region] = digits
			}
		}
	}
	return t, nil
}
