package checkout

import (
	"context"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/linkimage"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/pages"
)

var shownSection = regexp.MustCompile(`(?s)<section class="screen" data-screen="([a-z_]+)" aria-live="polite">(.*?)</section>`)

type shown struct {
	screen, tone, icon, title string
}

var (
	markTone  = regexp.MustCompile(`class="mark" data-tone="([a-z]+)"`)
	markIcon  = regexp.MustCompile(`<path d="([^"]+)"`)
	markTitle = regexp.MustCompile(`<h1 class="status-title">([^<]*)</h1>`)
)

func first(re *regexp.Regexp, body string) string {
	if m := re.FindStringSubmatch(body); m != nil {
		return html.UnescapeString(m[1])
	}
	return ""
}

func markOn(body string) shown {
	return shown{tone: first(markTone, body), icon: first(markIcon, body), title: first(markTitle, body)}
}

func shownOn(t *testing.T, page string) shown {
	t.Helper()
	visible := shownSection.FindAllStringSubmatch(page, -1)
	require.Len(t, visible, 1, "the page shows exactly one screen")
	out := markOn(visible[0][2])
	out.screen = visible[0][1]
	return out
}

func render(t *testing.T, page templ.Component) string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, page.Render(context.Background(), &b))
	return b.String()
}

func TestThePageAndItsLinkImageShowTheSameState(t *testing.T) {
	catalog, err := pages.LoadCatalog(nil)
	require.NoError(t, err)
	cards := []gateway.MethodType{gateway.MethodCard}
	for _, lang := range []language.Tag{language.English, language.Arabic} {
		c := catalog.For(lang)
		summary := pages.Summary{Merchant: "Gharnata Coffee", Amount: "12.500 BHD"}
		for _, tc := range []struct {
			status  store.CheckoutSessionStatus
			methods []gateway.MethodType
			want    pages.Screen
			tone    linkimage.Tone
		}{
			{store.CheckoutSessionStatusOpen, cards, pages.ScreenPay, linkimage.Open},
			{store.CheckoutSessionStatusOpen, nil, pages.ScreenUnavailable, linkimage.Unavailable},
			{store.CheckoutSessionStatusComplete, cards, pages.ScreenPaid, linkimage.Paid},
			{store.CheckoutSessionStatusComplete, nil, pages.ScreenPaid, linkimage.Paid},
			{store.CheckoutSessionStatusExpired, cards, pages.ScreenSessionExpired, linkimage.Final},
			{store.CheckoutSessionStatusCanceled, nil, pages.ScreenSessionCanceled, linkimage.Final},
		} {
			view := &payments.CheckoutView{Status: tc.status, Methods: tc.methods, MerchantName: summary.Merchant, Amount: 12500, Currency: money.Currency("BHD")}
			screen := screenOf(view)
			require.Equal(t, tc.want, screen, "%s with %d methods", tc.status, len(tc.methods))
			card, err := sessionCard(c, view)
			require.NoError(t, err)
			require.Equal(t, tc.tone, card.Tone, tc.want)
			page := shownOn(t, render(t, pages.CheckoutPage(pages.Checkout{Copy: c, Summary: summary, Screen: screen, Data: map[string]any{}})))
			require.Equal(t, string(screen), page.screen)
			agree(t, page, card)
		}
		for _, tc := range []struct {
			available bool
			methods   []gateway.MethodType
			want      pages.Screen
		}{
			{true, []gateway.MethodType{gateway.MethodCard}, pages.ScreenPay},
			{true, []gateway.MethodType{}, pages.ScreenUnavailable},
			{false, []gateway.MethodType{}, pages.ScreenLinkUnavailable},
		} {
			want := tc.want
			link := &payments.LinkPage{MerchantName: summary.Merchant, Amount: 12500, Currency: money.Currency("BHD"), Available: tc.available, Methods: tc.methods}
			require.Equal(t, want, linkScreen(link))
			card, err := linkCard(c, link, want)
			require.NoError(t, err)
			if want == pages.ScreenPay {
				require.Equal(t, linkimage.Open, card.Tone)
				continue
			}
			agree(t, markOn(render(t, pages.LinkPage(pages.Link{Copy: c, Summary: summary, Screen: want}))), card)
		}
	}
}

func agree(t *testing.T, page shown, card linkimage.Card) {
	t.Helper()
	if card.Tone == linkimage.Open {
		require.Empty(t, page.tone, "an open checkout shows no state mark")
		require.Empty(t, card.Message)
		return
	}
	require.Equal(t, string(card.Tone), page.tone, "the page's mark and the image's mark are the same tone")
	require.Equal(t, card.Icon.Path(), page.icon, "the page and the image draw the same icon")
	require.NotEmpty(t, page.icon)
	require.Equal(t, page.title, card.Message, "the image says what the page says")
}
