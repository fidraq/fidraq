package money

import (
	"strings"

	"golang.org/x/text/currency"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

func (a MinorAmount) Display(c Currency, lang language.Tag) (string, error) {
	digits, err := a.Format(c)
	if err != nil {
		return "", err
	}
	return digits + " " + c.Name(lang), nil
}

func (c Currency) Name(lang language.Tag) string {
	if base, _ := lang.Base(); base.String() == "en" {
		return string(c)
	}
	unit, err := currency.ParseISO(string(c))
	if err != nil {
		return string(c)
	}
	zero, err := MinorAmount(0).Format(c)
	if err != nil {
		return string(c)
	}
	latin, err := lang.SetTypeForKey("nu", "latn")
	if err != nil {
		return string(c)
	}
	sample := message.NewPrinter(latin).Sprint(currency.Symbol(unit.Amount(0)))
	if strings.Count(sample, zero) != 1 {
		return string(c)
	}
	if name := strings.TrimSpace(strings.Replace(sample, zero, "", 1)); name != "" {
		return name
	}
	return string(c)
}

func Names(lang language.Tag) map[Currency]string {
	out := map[Currency]string{}
	for c := range exponents {
		if name := c.Name(lang); name != string(c) && c.Current() {
			out[c] = name
		}
	}
	return out
}
