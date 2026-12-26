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
	Numbers map[string]Numbers  `json:"numbers"`
	Trunk   map[string]Trunk    `json:"trunk"`
}

type Trunk struct {
	Prefix  string `json:"prefix"`
	General string `json:"general"`
}

type Pattern struct {
	Digits  string  `json:"pattern"`
	Lengths []int32 `json:"lengths,omitempty"`
}

type Numbers struct {
	General Pattern   `json:"general"`
	Kinds   []Pattern `json:"kinds"`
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
	metadata := map[string]*phonenumbers.PhoneMetadata{}
	for _, m := range collection.GetMetadata() {
		metadata[m.GetId()] = m
	}
	t := Table{Regions: map[string]int{}, Shared: map[string][]string{}, Leading: map[string]string{}, Numbers: map[string]Numbers{}, Trunk: map[string]Trunk{}}
	for _, region := range Regions() {
		t.Regions[region] = DialCode(region)
	}
	for code := range phonenumbers.GetSupportedCallingCodes() {
		regions := phonenumbers.GetRegionCodesForCountryCode(code)
		if len(regions) < 2 {
			continue
		}
		t.Shared[strconv.Itoa(code)] = regions
		if main := metadata[regions[0]]; main.GetNationalPrefixForParsing() != "" {
			t.Trunk[strconv.Itoa(code)] = Trunk{Prefix: main.GetNationalPrefixForParsing(), General: main.GetGeneralDesc().GetNationalNumberPattern()}
		}
		for _, region := range regions {
			t.addShared(region, metadata[region])
		}
	}
	return t, nil
}

func (t Table) addShared(region string, m *phonenumbers.PhoneMetadata) {
	if m.GetLeadingDigits() != "" {
		t.Leading[region] = m.GetLeadingDigits()
		return
	}
	numbers := Numbers{General: patternOf(m.GetGeneralDesc())}
	for _, d := range []*phonenumbers.PhoneNumberDesc{m.GetPremiumRate(), m.GetTollFree(), m.GetSharedCost(), m.GetVoip(), m.GetPersonalNumber(), m.GetPager(), m.GetUan(), m.GetVoicemail(), m.GetFixedLine(), m.GetMobile()} {
		if p := patternOf(d); p.Digits != "" && !slices.Equal(p.Lengths, []int32{-1}) {
			numbers.Kinds = append(numbers.Kinds, p)
		}
	}
	t.Numbers[region] = numbers
}

func patternOf(d *phonenumbers.PhoneNumberDesc) Pattern {
	return Pattern{Digits: d.GetNationalNumberPattern(), Lengths: d.GetPossibleLength()}
}
