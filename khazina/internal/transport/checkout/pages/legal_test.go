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
	legal := Legal{Terms: "https://shop.example/legal/terms/", Privacy: "https://shop.example/legal/privacy/"}
	for _, tag := range []language.Tag{language.English, language.Arabic} {
		c := catalog(t).For(tag)
		for name, page := range map[string]func(Legal) templ.Component{
			"checkout": func(l Legal) templ.Component {
				return CheckoutPage(Checkout{Copy: c, Summary: Summary{Merchant: "Gym", Amount: "5.000 BHD", Legal: l}, Screen: ScreenPay, Data: map[string]any{}})
			},
			"link": func(l Legal) templ.Component {
				return LinkPage(Link{Copy: c, Summary: Summary{Merchant: "Gym", Amount: "5.000 BHD", Legal: l}, Available: true, Action: "/l/plink_x"})
			},
			"message": func(l Legal) templ.Component {
				return MessagePage(Message{Copy: c, Title: "title", Body: "body", NotFound: true, Legal: l})
			},
		} {
			shown := rendered(t, page(legal))
			require.Contains(t, shown, `<a class="legal" href="https://shop.example/legal/terms/" target="_blank" rel="noopener">`+c.T("terms")+`</a>`, name)
			require.Contains(t, shown, `<a class="legal" href="https://shop.example/legal/privacy/" target="_blank" rel="noopener">`+c.T("privacy")+`</a>`, name)

			hidden := rendered(t, page(Legal{}))
			require.NotContains(t, hidden, `class="legal"`, "%s: with no links set, a self-hosted checkout shows no terms at all, least of all Fidraq's", name)
			require.NotContains(t, hidden, "fidraq.com/legal", name)
		}
	}
}
