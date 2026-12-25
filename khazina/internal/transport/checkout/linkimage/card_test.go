package linkimage

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"unicode"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"golang.org/x/image/math/fixed"

	"github.com/stretchr/testify/require"
)

var english = Card{Merchant: "Qahwa House", Number: "12.500", Currency: "BHD", Description: "Saudi coffee, 250 g, Khawlani beans roasted this week", Pay: "Pay securely by card.", Footer: "Powered by Fidraq", Language: "en"}

var arabic = Card{Merchant: "بيت القهوة", Number: "12.500", Currency: "د.ب.", Description: "قهوة سعودية، 250 غرام، بن خولاني محمص هذا الأسبوع", Pay: "ادفع ببطاقتك بأمان.", Footer: "بدعم من Fidraq", RTL: true, Language: "ar"}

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

func TestArabicLettersJoinTheWayTheyDoOnThePage(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	r.setter.dir = di.DirectionRTL
	word := r.setter.runs("بيت", r.bold, 40)
	var joined []font.GID
	for _, run := range word {
		for _, g := range run.Glyphs {
			joined = append(joined, g.GlyphID)
		}
	}
	var alone []font.GID
	for _, letter := range []string{"ب", "ي", "ت"} {
		for _, run := range r.setter.runs(letter, r.bold, 40) {
			for _, g := range run.Glyphs {
				alone = append(alone, g.GlyphID)
			}
		}
	}
	require.Len(t, joined, 3)
	require.NotElementsMatch(t, alone, joined, "inside a word each letter takes its joined form")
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
	r.setter.dir = di.DirectionLTR
	for _, text := range []string{"a\nb", "Saudi coffee\n250 g", "x\n\ny", "one\ntwo\nthree\nfour", "\n\n"} {
		b := r.setter.set(text, r.regular, 34, 900, 2)
		require.LessOrEqual(t, len(b.lines), 2, text)
		card := english
		card.Description = text
		_, err := r.Render(card)
		require.NoError(t, err, text)
	}
	require.Len(t, r.setter.set("Saudi coffee\n250 g", r.regular, 34, 900, 2).lines, 2, "each line of the description starts its own line")
}

func TestLettersOurFontsCannotDrawAreLeftOutNotDrawnAsBoxes(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	require.Equal(t, "Qahwa  ", r.regular.drawable("Qahwa 中文 😀"))
	require.Equal(t, "بيت القهوة 12.500", r.regular.drawable("بيت القهوة 12.500"))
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
	for _, want := range []color.RGBA{navy, white, red, over(0.55)} {
		require.Contains(t, paletted.Palette, color.Color(want))
	}
}

func TestWrappedLinesDropTheSpaceAtTheBreak(t *testing.T) {
	fam, err := loadFamily("400")
	require.NoError(t, err)
	s := &setter{dir: di.DirectionRTL, lang: language.NewLanguage("ar")}
	text := "يدعم فِضْرَق بوابة MPGS وبطاقات Visa و Mastercard ومدى، ويعمل على Kubernetes 1.31 أو أحدث مع PostgreSQL 17 و Helm 3. رسوم العملية 1.250 د.ب. أو SAR 12.50 لكل 100 عملية، و API keys تبدأ بـ sk_live."
	runes := []rune(text)
	b := s.set(text, fam, 30, 1040, 0)
	require.Greater(t, len(b.lines), 1)
	latinEnd := false
	for i, line := range b.lines {
		last, end := -1, 0
		var width fixed.Int26_6
		for _, run := range line {
			end = max(end, run.Runes.Offset+run.Runes.Count)
			width += run.Advance
			for _, g := range run.Glyphs {
				last = max(last, g.TextIndex())
			}
		}
		require.GreaterOrEqual(t, last, 0)
		require.False(t, unicode.IsSpace(runes[last]), "line %d draws the space it breaks at", i+1)
		var drawn fixed.Int26_6
		for _, run := range line {
			for _, g := range run.Glyphs {
				drawn += g.Advance
			}
		}
		require.Equal(t, drawn, width, "line %d is measured wider than it draws", i+1)
		if i < len(b.lines)-1 && unicode.IsSpace(runes[end-1]) && unicode.Is(unicode.Latin, runes[last]) {
			latinEnd = true
		}
	}
	require.True(t, latinEnd, "the text must break inside a Latin phrase for this test to mean anything")
}
