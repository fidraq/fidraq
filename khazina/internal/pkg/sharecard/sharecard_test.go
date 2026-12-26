package sharecard_test

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/pkg/sharecard"
)

func TestACardIsATwiceSizePNGInEitherLanguage(t *testing.T) {
	for _, c := range []sharecard.Card{
		{Lang: "ar", Kicker: "بعد الدفع", Title: "الانتقال إلى الوضع الحي", Body: "اربط حساب التاجر في MPGS.", Address: "docs.fidraq.com/ar/going-live/"},
		{Lang: "en", Kicker: "Get started", Title: "Quickstart", Body: "Take your first payment in five minutes.", Address: "docs.fidraq.com/quickstart/"},
		{Lang: "en", Title: "Fidraq", Address: "fidraq.com"},
	} {
		out, err := sharecard.Render(c)
		require.NoError(t, err, c.Title)
		img, err := png.Decode(bytes.NewReader(out))
		require.NoError(t, err)
		require.Equal(t, [2]int{sharecard.Width, sharecard.Height}, [2]int{img.Bounds().Dx(), img.Bounds().Dy()})
		require.Less(t, len(out), 300*1024, "WhatsApp drops previews above about 300 KB")
	}
}

func TestATitleThatNeedsMoreThanThreeLinesIsRefused(t *testing.T) {
	_, err := sharecard.Render(sharecard.Card{Lang: "en", Title: strings.Repeat("payments ", 40), Address: "docs.fidraq.com/x/"})
	require.ErrorContains(t, err, "the title needs more than 3 lines")
}

func TestLettersTheFontsCannotDrawAreRefusedByName(t *testing.T) {
	_, err := sharecard.Render(sharecard.Card{Lang: "en", Title: "Pay → now", Address: "docs.fidraq.com/x/"})
	require.ErrorContains(t, err, `cannot draw "→" in the title "Pay → now"`)
}

func TestAWordWiderThanTheCardIsRefused(t *testing.T) {
	_, err := sharecard.Render(sharecard.Card{Lang: "en", Title: strings.Repeat("x", 80), Address: "docs.fidraq.com/x/"})
	require.ErrorContains(t, err, "a single word in the title or the description is wider than the card")
}

func TestAnAddressTooLongToFitIsRefused(t *testing.T) {
	_, err := sharecard.Render(sharecard.Card{Lang: "en", Title: "Fidraq", Address: "docs.fidraq.com/" + strings.Repeat("long-path/", 20)})
	require.ErrorContains(t, err, "is too long to fit")
}

func TestOnlyEnglishAndArabicCardsExist(t *testing.T) {
	_, err := sharecard.Render(sharecard.Card{Lang: "fr", Title: "Fidraq", Address: "fidraq.com"})
	require.ErrorContains(t, err, `language "fr" is not en or ar`)
}
