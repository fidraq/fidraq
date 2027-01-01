package pages

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

var (
	formLabel = regexp.MustCompile(`class="label"[^>]*>([^<]+)</`)
	pillText  = regexp.MustCompile(`<span class="pill" aria-hidden="true">([^<]+)</span>`)
)

type labelled struct {
	label, optional string
}

func labelsOf(t *testing.T, page templ.Component, from string) []labelled {
	t.Helper()
	var b strings.Builder
	require.NoError(t, page.Render(context.Background(), &b))
	html := b.String()
	if i := strings.Index(html, from); i >= 0 {
		html = html[i:]
	}
	starts := formLabel.FindAllStringSubmatchIndex(html, -1)
	out := make([]labelled, 0, len(starts))
	for i, s := range starts {
		end := len(html)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		field := labelled{label: html[s[2]:s[3]]}
		if m := pillText.FindStringSubmatch(html[s[1]:end]); m != nil {
			field.optional = m[1]
		}
		out = append(out, field)
	}
	return out
}

func TestTheFirstScreenShowsTheSameLabelsAsTheLoadedCardForm(t *testing.T) {
	catalog := catalog(t)
	asks := []Field{{Ask: "required"}, {Ask: "optional"}, {Ask: "off"}, {Value: "Saleh Al-Rundi", Locked: true}}
	for _, lang := range []language.Tag{language.English, language.Arabic} {
		c := catalog.For(lang)
		for _, email := range asks {
			for _, phone := range asks {
				for _, name := range asks {
					customer := Customer{Email: email, Phone: phone, Name: name, Country: PhoneCountry{Region: "SA", Dial: "966"}}
					placeholder := labelsOf(t, CheckoutPage(Checkout{Copy: c, Summary: Summary{Merchant: "Gharnata Coffee", Amount: "12.500 BHD"}, Screen: ScreenPay, Customer: customer, Data: map[string]any{}}), `class="element-placeholder"`)
					loaded := labelsOf(t, ElementPage(Element{Copy: c, Customer: customer, Data: map[string]any{}}), "<body")
					require.Equal(t, loaded, placeholder, "%s: email %+v, phone %+v, name %+v", lang, email, phone, name)
					require.Contains(t, placeholder, labelled{label: c.T("card_information")})
				}
			}
		}
	}
	optional := labelsOf(t, ElementPage(Element{Copy: catalog.For(language.English), Customer: Customer{Email: Field{Ask: "optional"}}, Data: map[string]any{}}), "<body")
	require.Equal(t, labelled{label: "Email", optional: "Optional"}, optional[0], "an optional box says so")
}
