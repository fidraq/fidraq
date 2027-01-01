package pages

import (
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func rendered(t *testing.T, page templ.Component) string {
	t.Helper()
	var out strings.Builder
	require.NoError(t, page.Render(context.Background(), &out))
	return out.String()
}

func TestTheFooterLinksTheOperatorsTermsOnlyWhenTheyAreSet(t *testing.T) {
	legal := Legal{
		Terms:   Localized{En: "https://shop.example/legal/terms/", Ar: "https://shop.example/ar/legal/terms/"},
		Privacy: Localized{En: "https://shop.example/legal/privacy/"},
	}
	for tag, want := range map[language.Tag][2]string{
		language.English: {"https://shop.example/legal/terms/", "https://shop.example/legal/privacy/"},
		language.Arabic:  {"https://shop.example/ar/legal/terms/", "https://shop.example/legal/privacy/"},
	} {
		c := catalog(t).For(tag)
		for name, page := range map[string]func(Legal) templ.Component{
			"checkout": func(l Legal) templ.Component {
				return CheckoutPage(Checkout{Copy: c, Summary: Summary{Merchant: "Gharnata Coffee", Amount: "5.000 BHD", Legal: l}, Screen: ScreenPay, Data: map[string]any{}})
			},
			"link": func(l Legal) templ.Component {
				return LinkPage(Link{Copy: c, Summary: Summary{Merchant: "Gharnata Coffee", Amount: "5.000 BHD", Legal: l}, Screen: ScreenLinkUnavailable})
			},
			"message": func(l Legal) templ.Component {
				return MessagePage(Message{Copy: c, Title: "title", Body: "body", NotFound: true, Legal: l})
			},
		} {
			shown := rendered(t, page(legal))
			require.Contains(t, shown, `<a class="legal" href="`+want[0]+`" target="_blank" rel="noopener">`+c.T("terms")+`</a>`, "%s in %s: the terms in the page's language", name, tag)
			require.Contains(t, shown, `<a class="legal" href="`+want[1]+`" target="_blank" rel="noopener">`+c.T("privacy")+`</a>`, "%s in %s: no Arabic privacy page, so the English one", name, tag)

			hidden := rendered(t, page(Legal{}))
			require.NotContains(t, hidden, `class="legal"`, "%s: with no links set, a self-hosted checkout shows no terms at all, least of all Fidraq's", name)
			require.NotContains(t, hidden, "fidraq.com/legal", name)
		}
	}
}
