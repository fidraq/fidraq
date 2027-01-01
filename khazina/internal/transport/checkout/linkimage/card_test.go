package linkimage

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/pkg/brand"
	"github.com/fidraq/fidraq/khazina/internal/pkg/sharecard"
)

var english = Card{Merchant: "Gharnata Coffee", Whole: "12", Fraction: "500", Currency: "BHD", Description: "Saudi coffee, 250 g, Khawlani beans roasted this week", Pay: "Pay securely by card", Tone: Open, Powered: "Powered by", Language: "en"}

var arabic = Card{Merchant: "قهوة غرناطة", Whole: "12", Fraction: "500", Currency: "د.ب.", Description: "قهوة سعودية، 250 غرام، بن خولاني محمص هذا الأسبوع", Pay: "ادفع بأمان بالبطاقة", Tone: Open, Powered: "بدعم من", RTL: true, Language: "ar"}

func paid(c Card) Card {
	c.Tone, c.Icon, c.Message = Paid, brand.IconCheck, "Payment complete"
	if c.RTL {
		c.Message = "تم الدفع بنجاح"
	}
	return c
}

func closed(c Card, icon brand.Icon, message string) Card {
	c.Tone, c.Icon, c.Message = Final, icon, message
	return c
}

func unavailable(c Card) Card {
	c.Tone, c.Icon, c.Message = Unavailable, brand.IconProhibit, "Card payments aren't available right now"
	if c.RTL {
		c.Message = "الدفع بالبطاقة غير متاح حاليًا"
	}
	return c
}

func samples() map[string]Card {
	long, longArabic := english, arabic
	long.Merchant = "Gharnata Specialty Coffee Roasters and Bakery, King Fahd Road Branch"
	long.Description = "Saudi coffee, 250 g, Khawlani beans roasted this week in small batches, with a cardamom sachet and a hand-written note for Saleh"
	longArabic.Merchant = "قهوة غرناطة المختصة للتحميص والمخبوزات، فرع طريق الملك فهد"
	longArabic.Description = "قهوة سعودية، 250 غرام، بن خولاني محمص هذا الأسبوع على دفعات صغيرة، مع كيس هيل ورسالة مكتوبة بخط اليد لصالح"
	huge, yen, plain, test, testArabic := english, english, english, english, arabic
	huge.Whole = "123456789012345"
	yen.Whole, yen.Fraction, yen.Currency = "12500", "", "JPY"
	plain.Description = ""
	test.Badge, testArabic.Badge = "Test mode", "وضع الاختبار"
	return map[string]Card{
		"open-en":             english,
		"open-ar":             arabic,
		"open-test-en":        test,
		"open-test-ar":        testArabic,
		"open-long-en":        long,
		"open-long-ar":        longArabic,
		"open-huge-en":        huge,
		"open-yen-en":         yen,
		"open-plain-en":       plain,
		"paid-en":             paid(english),
		"paid-ar":             paid(arabic),
		"paid-test-en":        paid(test),
		"paid-long-ar":        paid(longArabic),
		"paid-huge-en":        paid(huge),
		"paid-yen-en":         paid(yen),
		"expired-en":          closed(english, brand.IconHourglass, "This payment page has expired"),
		"expired-ar":          closed(arabic, brand.IconHourglass, "انتهت صلاحية صفحة الدفع هذه"),
		"canceled-en":         closed(english, brand.IconX, "This payment was canceled"),
		"canceled-ar":         closed(arabic, brand.IconX, "أُلغيت عملية الدفع هذه"),
		"unavailable-en":      unavailable(english),
		"unavailable-ar":      unavailable(arabic),
		"link-unavailable-en": closed(english, brand.IconLinkBreak, "This payment link isn't available"),
		"link-unavailable-ar": closed(testArabic, brand.IconLinkBreak, "رابط الدفع هذا غير متاح"),
	}
}

func draw(t *testing.T, r *Renderer, card Card) (*image.Paletted, []byte) {
	t.Helper()
	out, err := r.Render(card)
	require.NoError(t, err)
	img, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	paletted, ok := img.(*image.Paletted)
	require.True(t, ok, "the PNG is indexed to stay small at twice the size")
	return paletted, out
}

func rgba(img image.Image, x, y int) color.RGBA {
	r, g, b, a := img.At(x, y).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
}

func count(img image.Image, want color.RGBA, area image.Rectangle) int {
	n := 0
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if rgba(img, x, y) == want {
				n++
			}
		}
	}
	return n
}

func scaled(x0, y0, x1, y1 int) image.Rectangle {
	return image.Rect(x0*pixelScale, y0*pixelScale, x1*pixelScale, y1*pixelScale)
}

var (
	whole      = scaled(0, 0, layoutWidth, layoutHeight)
	amountBand = scaled(0, 160, layoutWidth, 470)
)

func TestEveryStateIsASharpPNGSmallEnoughForEveryChatApp(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	dir := os.Getenv("LINKIMAGE_OUT")
	for name, card := range samples() {
		img, out := draw(t, r, card)
		require.Equal(t, [2]int{2400, 1260}, [2]int{img.Bounds().Dx(), img.Bounds().Dy()}, "%s is drawn at twice 1200 by 630 so it stays sharp on dense screens", name)
		require.Less(t, len(out), 300*1024, "%s: WhatsApp drops previews above about 300 KB", name)
		if dir != "" {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name+".png"), out, 0o600))
		}
	}
}

func TestTheDotInTheAmountShowsTheState(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	disc := scaled(side, bottom-markSize, side+markSize, bottom)
	discArea := int(math.Round(math.Pi * markSize * markSize / 4 * pixelScale * pixelScale))

	open, _ := draw(t, r, english)
	assert.Positive(t, count(open, brand.Brand, amountBand), "an open checkout's amount has the vermilion dot")
	for _, c := range []color.RGBA{brand.StatusPaid, brand.StatusUnavailable} {
		assert.Zero(t, count(open, c, whole), "no state colour while it can be paid")
	}

	done, _ := draw(t, r, paid(english))
	assert.Zero(t, count(done, brand.Brand, amountBand), "a paid checkout has no vermilion dot")
	assert.Positive(t, count(done, brand.StatusPaid, amountBand), "the dot in the amount turns the page's green")
	assert.Greater(t, count(done, brand.StatusPaid, disc), discArea/2, "a solid green disc")
	assert.Positive(t, count(done, brand.StatusPaidForeground, disc), "the tick is drawn inside the green disc")

	paused, _ := draw(t, r, unavailable(english))
	assert.Zero(t, count(paused, brand.Brand, amountBand), "no vermilion dot while cards can't be taken")
	assert.Positive(t, count(paused, brand.StatusUnavailable, amountBand), "the dot turns amber")
	assert.Greater(t, count(paused, brand.StatusUnavailable, disc), discArea/2, "a solid amber disc")
	assert.Positive(t, count(paused, brand.StatusUnavailableForeground, disc), "its icon is drawn inside the amber disc")
	assert.Positive(t, count(paused, pale, amountBand), "the amount is pale while it can't be paid")

	for _, c := range []Card{closed(english, brand.IconHourglass, "This payment page has expired"), closed(english, brand.IconX, "This payment was canceled"), closed(english, brand.IconLinkBreak, "This payment link isn't available")} {
		img, _ := draw(t, r, c)
		assert.Zero(t, count(img, brand.Brand, amountBand), c.Message)
		assert.Zero(t, count(img, brand.StatusPaid, whole), c.Message)
		assert.Zero(t, count(img, brand.StatusUnavailable, whole), c.Message)
		assert.Greater(t, count(img, brand.StatusFinal, disc), discArea/2, "%s: a solid dark disc", c.Message)
		assert.Positive(t, count(img, brand.StatusFinalForeground, disc), "%s: its icon is drawn inside the dark disc", c.Message)
		assert.Positive(t, count(img, pale, amountBand), "%s: the amount is pale once it can no longer be paid", c.Message)
		first, last := columns(img, brand.StatusFinal, amountBand)
		assert.Less(t, last-first, amountMost*pixelScale/4, "%s: only the dot in the amount takes the dark colour", c.Message)
	}
}

func TestThePageAndTheImageColourEveryStateFromTheSameTokens(t *testing.T) {
	generated, err := os.ReadFile(filepath.Join("..", "pages", "assets", "brand.css"))
	require.NoError(t, err)
	page, err := os.ReadFile(filepath.Join("..", "pages", "assets", "page.css"))
	require.NoError(t, err)
	hex := func(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	for _, tone := range []Tone{Paid, Unavailable, Final} {
		l, err := lookOf(tone)
		require.NoError(t, err)
		name := "--brand-status-" + string(tone)
		assert.Contains(t, string(generated), name+": "+hex(l.fill)+";", "%s: the page's disc is the image's disc", tone)
		assert.Contains(t, string(generated), name+"-foreground: "+hex(l.glyph)+";", "%s: the page's icon is the image's icon", tone)
		assert.Equal(t, l.fill, l.dot, "%s: the dot in the amount is the disc's colour", tone)
		for _, rule := range []string{
			"--status-" + string(tone) + ": var(" + name + ");",
			"--status-" + string(tone) + ": var(" + name + "-dark);",
			".mark[data-tone=\"" + string(tone) + "\"] {\n  --mark-fill: var(--status-" + string(tone) + ");\n  --mark-ink: var(--status-" + string(tone) + "-foreground);",
		} {
			assert.Contains(t, string(page), rule, "%s: the page reads the generated token", tone)
		}
	}
	_, err = lookOf(Tone("closed"))
	require.Error(t, err, "a tone without its own colours is refused")
}

func columns(img image.Image, want color.RGBA, area image.Rectangle) (first, last int) {
	first, last = -1, -1
	for x := area.Min.X; x < area.Max.X; x++ {
		for y := area.Min.Y; y < area.Max.Y; y++ {
			if rgba(img, x, y) == want {
				if first < 0 {
					first = x
				}
				last = x
				break
			}
		}
	}
	return first, last
}

func TestArabicMirrorsTheCard(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	middle := layoutWidth * pixelScale / 2
	header := scaled(0, top-10, layoutWidth, top+rowSize+10)
	footer := scaled(0, bottom-markSize-12, layoutWidth, bottom+12)
	for _, tc := range []struct {
		name string
		card Card
		rtl  bool
	}{{"open-test-en", samples()["open-test-en"], false}, {"open-test-ar", samples()["open-test-ar"], true}} {
		img, _ := draw(t, r, tc.card)
		badge, _ := columns(img, badgeFill, header)
		dot, _ := columns(img, brand.Brand, amountBand)
		require.Positive(t, badge, tc.name)
		require.Positive(t, dot, tc.name)
		assert.Equal(t, tc.rtl, badge > middle, "%s: the merchant and its badge sit at the start", tc.name)
		assert.Equal(t, tc.rtl, dot > middle, "%s: the amount sits at the start", tc.name)
		done, _ := draw(t, r, paid(tc.card))
		mark, _ := columns(done, brand.StatusPaid, footer)
		require.Positive(t, mark, tc.name)
		assert.Equal(t, tc.rtl, mark > middle, "%s: the state mark sits at the start", tc.name)
	}
}

func TestAnAmountWithoutMinorUnitsEndsWithTheDot(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	yen, _ := draw(t, r, samples()["open-yen-en"])
	_, digits := columns(yen, ink, amountBand)
	dotStart, dotEnd := columns(yen, brand.Brand, amountBand)
	currency, _ := columns(yen, muted, scaled(0, 160, layoutWidth, 470).Intersect(image.Rect(dotEnd, 0, layoutWidth*pixelScale, layoutHeight*pixelScale)))
	assert.Less(t, digits, dotStart, "the dot comes after the last digit")
	assert.Greater(t, currency, dotEnd, "then the currency")

	dinar, _ := draw(t, r, english)
	_, fraction := columns(dinar, ink, amountBand)
	_, dot := columns(dinar, brand.Brand, amountBand)
	assert.Greater(t, fraction, dot, "with minor units the dot sits between the digits")
}

func TestAHugeAmountShrinksToStayInsideTheCard(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	for _, name := range []string{"open-huge-en", "paid-huge-en"} {
		img, _ := draw(t, r, samples()[name])
		for y := 160 * pixelScale; y < 470*pixelScale; y++ {
			for _, x := range []int{0, (side - 8) * pixelScale, Width - (side-8)*pixelScale - 1, Width - 1} {
				require.Equal(t, paper, rgba(img, x, y), "%s: nothing is drawn in the margin at %d,%d", name, x, y)
			}
		}
	}
}

func TestLongNamesAndDescriptionsStayInsideTheCard(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	for _, name := range []string{"open-long-en", "open-long-ar", "paid-long-ar"} {
		img, _ := draw(t, r, samples()[name])
		for y := 0; y < Height; y++ {
			for _, x := range []int{0, (side - 12) * pixelScale, Width - (side-12)*pixelScale - 1, Width - 1} {
				require.Equal(t, paper, rgba(img, x, y), "%s: nothing is drawn in the margin at %d,%d", name, x, y)
			}
		}
	}
}

func TestADescriptionOnSeveralLinesKeepsItsBreaksAndStaysWithinTwoLines(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	p := page{card: english}
	for _, text := range []string{"a\nb", "Saudi coffee\n250 g", "x\n\ny", "one\ntwo\nthree\nfour", "\n\n"} {
		b := p.set(text, r.fonts.Regular, detailSize, room, 2)
		require.LessOrEqual(t, len(b.lines), 2, text)
		card := english
		card.Description = text
		_, err := r.Render(card)
		require.NoError(t, err, text)
	}
	require.Len(t, p.set("Saudi coffee\n250 g", r.fonts.Regular, detailSize, room, 2).lines, 2, "each line of the description starts its own line")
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
	for _, c := range []Card{samples()["open-test-en"], paid(english), closed(arabic, brand.IconX, "أُلغيت عملية الدفع هذه")} {
		img, _ := draw(t, r, c)
		for _, want := range []color.RGBA{paper, ink, muted} {
			require.Contains(t, img.Palette, color.Color(want))
		}
	}
}

func TestACardInALanguageWithoutAWordmarkIsRefused(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	card := english
	card.Language = "fr"
	_, err = r.Render(card)
	require.Error(t, err)
}

func TestManyCardsCanBeDrawnAtOnce(t *testing.T) {
	r, err := NewRenderer()
	require.NoError(t, err)
	cards := []Card{english, arabic, paid(arabic), closed(english, brand.IconLinkBreak, "This payment link isn't available")}
	want := make([][]byte, len(cards))
	for i, card := range cards {
		_, want[i] = draw(t, r, card)
	}
	var wg sync.WaitGroup
	got := make([][]byte, 2*len(cards))
	for i := range got {
		wg.Go(func() {
			if out, err := r.Render(cards[i%len(cards)]); err == nil {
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
		require.Equal(t, want[i%len(cards)], out, "card %d drawn alongside others is the same as drawn alone", i)
	}
}
