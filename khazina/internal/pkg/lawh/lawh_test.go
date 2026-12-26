package lawh_test

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/pkg/brand"
	"github.com/fidraq/fidraq/khazina/internal/pkg/lawh"
)

func fonts(t *testing.T) brand.Fonts {
	f, err := brand.LoadFonts()
	require.NoError(t, err)
	return f
}

func TestArabicLettersJoinTheWayTheyDoOnThePage(t *testing.T) {
	text := lawh.Text{Family: fonts(t).Semibold, Size: 40, RTL: true, Lang: "ar"}
	word := text.Line("بيت")
	alone := text.Line("ب").Width() + text.Line("ي").Width() + text.Line("ت").Width()
	require.Less(t, word.Width(), alone*0.8, "inside a word each letter takes its narrower joined form")
}

func TestWrappedLinesFitTheirRoom(t *testing.T) {
	text := lawh.Text{Family: fonts(t).Regular, Size: 30, RTL: true, Lang: "ar"}
	long := "يدعم فِضْرَق بوابة MPGS وبطاقات Visa و Mastercard ومدى، ويعمل على Kubernetes 1.31 أو أحدث مع PostgreSQL 17 و Helm 3."
	lines := text.Wrap(long, 600)
	require.Greater(t, len(lines), 1)
	for i, line := range lines {
		require.LessOrEqual(t, line.Width(), float32(600), "line %d", i+1)
	}
}

func TestALineLongerThanItsRoomEndsInAnEllipsis(t *testing.T) {
	text := lawh.Text{Family: fonts(t).Semibold, Size: 38}
	lines := text.Clamp("The Very Long Merchant Name Coffee Roasters of Riyadh and Jeddah Company", 600, 1)
	require.Len(t, lines, 1)
	require.LessOrEqual(t, lines[0].Width(), float32(600))
	require.Greater(t, lines[0].Width(), float32(500), "it keeps as many words as fit")

	word := text.Clamp("Supercalifragilisticexpialidociousnessandmore", 300, 1)
	require.Len(t, word, 1)
	require.LessOrEqual(t, word[0].Width(), float32(300), "a single word too long for the line is cut between letters")
}

func TestBalancedLinesAreCloseInLength(t *testing.T) {
	text := lawh.Text{Family: fonts(t).Semibold, Size: 60}
	lines := text.Balance("Take card payments with a hosted checkout page", 1040)
	require.Len(t, lines, 2)
	require.InDelta(t, lines[0].Width(), lines[1].Width(), 200)
}

func TestShapesFillWithEdgesSmoothedAndClippedToTheCanvas(t *testing.T) {
	c := lawh.NewCanvas(100, 50, 2, color.RGBA{0xff, 0xff, 0xff, 0xff})
	var p lawh.Path
	p.Circle(0, 0, 30)
	c.Fill(&p, color.RGBA{0xe5, 0x48, 0x2c, 0xff})
	img := c.Image()
	require.Equal(t, color.RGBA{0xe5, 0x48, 0x2c, 0xff}, img.RGBAAt(2, 2), "a circle centred on the corner covers the corner")
	require.Equal(t, color.RGBA{0xff, 0xff, 0xff, 0xff}, img.RGBAAt(90, 90), "and nothing outside its radius")
	edge := img.RGBAAt(42, 42)
	require.NotEqual(t, color.RGBA{0xff, 0xff, 0xff, 0xff}, edge)
	require.NotEqual(t, color.RGBA{0xe5, 0x48, 0x2c, 0xff}, edge, "the edge pixel is a blend")
	out, err := c.PNG()
	require.NoError(t, err)
	decoded, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	require.Equal(t, [2]int{200, 100}, [2]int{decoded.Bounds().Dx(), decoded.Bounds().Dy()})
}

func TestSVGPathsDrawLikeTheBrowserDrawsThem(t *testing.T) {
	c := lawh.NewCanvas(100, 100, 1, color.RGBA{0, 0, 0, 0xff})
	var p lawh.Path
	require.NoError(t, p.SVG("M10 10H90V90H10Z M30 30v40h40v-40z", lawh.Transform{Scale: 1}))
	c.Fill(&p, color.RGBA{0xff, 0xff, 0xff, 0xff})
	img := c.Image()
	require.Equal(t, uint8(0xff), img.RGBAAt(20, 20).R, "inside the outer square")
	require.Equal(t, uint8(0), img.RGBAAt(50, 50).R, "the inner square, drawn the other way round, is a hole")

	var arc lawh.Path
	require.NoError(t, arc.SVG("M50 10A40 40 0 1 1 49.99 10Z", lawh.Transform{Scale: 1}))
	c2 := lawh.NewCanvas(100, 100, 1, color.RGBA{0, 0, 0, 0xff})
	c2.Fill(&arc, color.RGBA{0xff, 0xff, 0xff, 0xff})
	require.Equal(t, uint8(0xff), c2.Image().RGBAAt(50, 50).R, "a large arc round to its start fills the circle")
	require.Equal(t, uint8(0), c2.Image().RGBAAt(5, 5).R)

	var bad lawh.Path
	require.ErrorContains(t, bad.SVG("10 10", lawh.Transform{Scale: 1}), "does not start with a command")
	require.ErrorContains(t, bad.SVG("M10 x", lawh.Transform{Scale: 1}), "bad number")
}

func TestFamiliesSayWhichLettersTheyCannotDraw(t *testing.T) {
	f := fonts(t).Medium
	r, missing := f.Missing("Pay → now")
	require.True(t, missing)
	require.Equal(t, '→', r)
	_, missing = f.Missing("فِضْرَق Fidraq \u200f1.250")
	require.False(t, missing, "Arabic with its marks, Latin, digits and direction marks all draw")
}

func svgPixels(t *testing.T, d string) []byte {
	t.Helper()
	c := lawh.NewCanvas(100, 100, 1, color.RGBA{0, 0, 0, 0xff})
	var p lawh.Path
	require.NoError(t, p.SVG(d, lawh.Transform{Scale: 1}), d)
	c.Fill(&p, color.RGBA{0xff, 0xff, 0xff, 0xff})
	return c.Image().Pix
}

func TestSVGShorthandsAndRelativeCommandsMatchTheirLongForms(t *testing.T) {
	for short, long := range map[string]string{
		"M10 50 C10 10 50 10 50 50 S90 90 90 50 Z":    "M10 50 C10 10 50 10 50 50 C50 90 90 90 90 50 Z",
		"M10 50 L30 50 S90 90 90 50 Z":                "M10 50 L30 50 C30 50 90 90 90 50 Z",
		"M10 50 Q30 10 50 50 T90 50 Z":                "M10 50 Q30 10 50 50 Q70 90 90 50 Z",
		"M10 50 L20 50 T90 50 L90 90 Z":               "M10 50 L20 50 Q20 50 90 50 L90 90 Z",
		"m10 50 c0 -40 40 -40 40 0 s40 40 40 0 z":     "M10 50 C10 10 50 10 50 50 C50 90 90 90 90 50 Z",
		"m10 10 h80 v30 h-80 z l40 80 l40 -80 z":      "M10 10 H90 V40 H10 Z M10 10 L50 90 L90 10 Z",
		"M10 50 a40 40 0 1 1 80 0 a40 40 0 1 1 -80 0": "M10 50 A40 40 0 1 1 90 50 A40 40 0 1 1 10 50",
		"M10,50 L90,50,90,90 10,90z":                  "M10 50 L90 50 L90 90 L10 90 Z",
		"M10 10 l8e1 0 0 80 -80 0 Z":                  "M10 10 L90 10 L90 90 L10 90 Z",
	} {
		require.Equal(t, svgPixels(t, long), svgPixels(t, short), short)
	}
}

func TestSVGPathsWithMistakesAreRefusedNotDrawnWrong(t *testing.T) {
	for d, want := range map[string]string{
		"10 10":                   "does not start with a command",
		"M10 x":                   "bad number",
		"M0 0 L10 0 L10 10 Z 5 5": "numbers after a z",
		"M0 0 A10 10 0 2 0 5 5":   "bad arc flag",
	} {
		var p lawh.Path
		require.ErrorContains(t, p.SVG(d, lawh.Transform{Scale: 1}), want, d)
	}
}

func TestClampWithoutALimitKeepsEveryLine(t *testing.T) {
	text := lawh.Text{Family: fonts(t).Regular, Size: 30}
	require.Len(t, text.Clamp("one\ntwo\nthree", 900, 0), 3)
}

func TestATransparentCanvasKeepsItsTransparencyInThePNG(t *testing.T) {
	c := lawh.NewCanvas(10, 10, 1, color.RGBA{})
	out, err := c.PNG()
	require.NoError(t, err)
	img, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	_, _, _, a := img.At(5, 5).RGBA()
	require.Zero(t, a)
}

func TestSpacesTheFontsLackAreMissingNotDrawnAsBoxes(t *testing.T) {
	_, missing := fonts(t).Medium.Missing("Fidraq　docs")
	require.True(t, missing)
}
