package linkimage

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/pkg/brand"
	"github.com/fidraq/fidraq/khazina/internal/pkg/sharecard"
)

var english = Card{Merchant: "Gharnata Coffee", Number: "12.500", Currency: "BHD", Description: "Saudi coffee, 250 g, Khawlani beans roasted this week", Pay: "Pay securely by card.", Footer: "Powered by Fidraq", Language: "en"}

var arabic = Card{Merchant: "قهوة غرناطة", Number: "12.500", Currency: "د.ب.", Description: "قهوة سعودية، 250 غرام، بن خولاني محمص هذا الأسبوع", Pay: "ادفع ببطاقتك بأمان.", Footer: "بدعم من Fidraq", RTL: true, Language: "ar"}

func TestALinkImageIsASharpPNGSmallEnoughForEveryChatApp(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	for name, card := range map[string]Card{"en": english, "ar": arabic} {
		out, err := r.Render(card)
		require.NoError(t, err)
		img, err := png.Decode(bytes.NewReader(out))
		require.NoError(t, err)
		require.Equal(t, [2]int{2400, 1260}, [2]int{img.Bounds().Dx(), img.Bounds().Dy()}, "drawn at twice 1200 by 630 so it stays sharp on dense screens")
		require.Less(t, len(out), 300*1024, "WhatsApp drops previews above about 300 KB")
		if dir := os.Getenv("LINKIMAGE_OUT"); dir != "" {
			require.NoError(t, os.WriteFile(dir+"/"+name+".png", out, 0o600))
		}
	}
}

func TestAHugeAmountShrinksToStayInsideTheCard(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	huge := english
	huge.Number = "123456789012345.500"
	out, err := r.Render(huge)
	require.NoError(t, err)
	img, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	for y := 200 * pixelScale; y < 400*pixelScale; y++ {
		for _, x := range []int{0, 40 * pixelScale, Width - 41*pixelScale, Width - 1} {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			require.Equal(t, [3]uint32{0x1313, 0x2020, 0x3a3a}, [3]uint32{cr, cg, cb}, "nothing is drawn in the margin at %d,%d", x, y)
		}
	}
}

func TestADescriptionOnSeveralLinesKeepsItsBreaksAndStaysWithinTwoLines(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	p := page{card: english}
	for _, text := range []string{"a\nb", "Saudi coffee\n250 g", "x\n\ny", "one\ntwo\nthree\nfour", "\n\n"} {
		b := p.set(text, r.fonts.Regular, 34, 900, 2)
		require.LessOrEqual(t, len(b.lines), 2, text)
		card := english
		card.Description = text
		_, err := r.Render(card)
		require.NoError(t, err, text)
	}
	require.Len(t, p.set("Saudi coffee\n250 g", r.fonts.Regular, 34, 900, 2).lines, 2, "each line of the description starts its own line")
}

func TestLettersOurFontsCannotDrawAreLeftOutNotDrawnAsBoxes(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	require.Equal(t, "Gharnata  ", r.fonts.Regular.Drawable("Gharnata 中文 😀"))
	require.Equal(t, "قهوة غرناطة 12.500", r.fonts.Regular.Drawable("قهوة غرناطة 12.500"))
}

func TestTheSmallerPaletteKeepsEveryColourTheCardPaintsWith(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	out, err := r.Render(english)
	require.NoError(t, err)
	img, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	paletted, ok := img.(*image.Paletted)
	require.True(t, ok, "the PNG is indexed to stay small at twice the size")
	for _, want := range []color.RGBA{navy, white, brand.Brand, over(0.55)} {
		require.Contains(t, paletted.Palette, color.Color(want))
	}
}

func TestManyCardsCanBeDrawnAtOnce(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	want := map[string][]byte{}
	for name, card := range map[string]Card{"en": english, "ar": arabic} {
		out, err := r.Render(card)
		require.NoError(t, err)
		want[name] = out
	}
	var wg sync.WaitGroup
	got := make([][]byte, 4)
	for i := range got {
		wg.Go(func() {
			card := english
			if i%2 == 1 {
				card = arabic
			}
			out, err := r.Render(card)
			if err == nil {
				got[i] = out
			}
		})
	}
	wg.Go(func() {
		_, err := sharecard.Render(sharecard.Card{Lang: "ar", Title: "الانتقال إلى الوضع الحي", Address: "docs.fidraq.com/ar/"})
		assert.NoError(t, err)
	})
	wg.Wait()
	for i, out := range got {
		name := "en"
		if i%2 == 1 {
			name = "ar"
		}
		require.Equal(t, want[name], out, "card %d drawn alongside others is the same as drawn alone", i)
	}
}
