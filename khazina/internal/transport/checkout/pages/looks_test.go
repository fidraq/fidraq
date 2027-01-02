package pages

import (
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/linkimage"
)

func TestEveryScreenSaysWhatItIsOnThePageAndWhenShared(t *testing.T) {
	catalog := catalog(t)
	drawnByTheServer := []Screen{ScreenPay, ScreenPaid, ScreenSessionExpired, ScreenSessionCanceled, ScreenUnavailable, ScreenLinkUnavailable}
	for _, lang := range []language.Tag{language.English, language.Arabic} {
		c := catalog.For(lang)
		for _, s := range append(drawnByTheServer, ScreenExhausted, ScreenFailed) {
			look, ok := looks[s]
			require.True(t, ok, "%s has a look", s)
			if s == ScreenPay {
				require.Equal(t, linkimage.Open, look.Tone)
				continue
			}
			require.Contains(t, []linkimage.Tone{linkimage.Paid, linkimage.Unavailable, linkimage.Final}, look.Tone, s)
			require.NotEmpty(t, look.Icon.Path(), "%s shows an icon", s)
			require.True(t, c.Has(look.Title), "%s has a title in %s", s, lang)
			if s == ScreenFailed {
				require.Empty(t, look.Body, "the page says why this try failed")
				continue
			}
			require.True(t, c.Has(look.Body), "%s has a body in %s", s, lang)
		}
		for _, s := range drawnByTheServer {
			require.True(t, c.Has(looks[s].Share), "%s is shared with its own title in %s", s, lang)
		}
	}
	require.Len(t, looks, len(drawnByTheServer)+2, "every screen with a look is checked here")
}
