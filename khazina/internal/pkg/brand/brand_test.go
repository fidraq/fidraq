package brand_test

import (
	"image/color"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/pkg/brand"
	"github.com/fidraq/fidraq/khazina/internal/pkg/lawh"
)

func TestTheEnglishWordmarkDrawsItsLettersAndDot(t *testing.T) {
	logo, err := brand.Wordmark("en")
	require.NoError(t, err)
	require.InDelta(t, 1464, logo.Width(476), 0.01)
	c := lawh.NewCanvas(1464, 476, 1, brand.Background)
	require.NoError(t, logo.Draw(c, 0, 0, 476, brand.Foreground))
	img := c.Image()
	at := func(x, y int) color.RGBA { return img.RGBAAt(x-400, y-138) }
	require.Equal(t, brand.Foreground, at(480, 400), "inside the stem of the f")
	require.Equal(t, brand.Brand, at(686, 180), "the dot over the i is vermilion")
	require.Equal(t, brand.Background, at(906, 382), "the counter of the d is open")
	require.Equal(t, brand.Foreground, at(1006, 382), "the bowl of the d is ink")
}

func TestTheArabicWordmarkDraws(t *testing.T) {
	logo, err := brand.Wordmark("ar")
	require.NoError(t, err)
	c := lawh.NewCanvas(400, 200, 1, brand.Background)
	require.NoError(t, logo.Draw(c, 10, 10, 160, brand.Foreground))
	inked := map[color.RGBA]bool{}
	for y := range 200 {
		for x := range 400 {
			inked[c.Image().RGBAAt(x, y)] = true
		}
	}
	require.True(t, inked[brand.Foreground])
	require.True(t, inked[brand.Brand], "the dots are vermilion")
	_, err = brand.Wordmark("fr")
	require.Error(t, err)
}

func TestTheMarkIsAnFAndADotOnARoundedTile(t *testing.T) {
	white := color.RGBA{0xff, 0xff, 0xff, 0xff}
	c := lawh.NewCanvas(100, 100, 1, white)
	require.NoError(t, brand.Mark(c, 0, 0, 100, brand.Foreground, white))
	img := c.Image()
	require.Equal(t, white, img.RGBAAt(1, 1), "the corner is rounded off")
	require.Equal(t, brand.Foreground, img.RGBAAt(55, 60), "the tile shows between the letters")
	require.Equal(t, white, img.RGBAAt(38, 60), "the stem of the f")
	require.Equal(t, brand.Brand, img.RGBAAt(69, 28), "the dot")
}

func TestTheIconsThePageShowsDrawInTheCards(t *testing.T) {
	c := lawh.NewCanvas(256, 256, 1, brand.Background)
	require.NoError(t, brand.DrawIcon(c, brand.IconCheck, 0, 0, 256, brand.Foreground))
	img := c.Image()
	require.Equal(t, brand.Foreground, img.RGBAAt(96, 183), "on the stroke of the tick")
	require.Equal(t, brand.Background, img.RGBAAt(128, 60), "above the tick stays empty")
	require.NotEmpty(t, brand.IconCheck.Path(), "the page draws the same path")
	require.Error(t, brand.DrawIcon(c, brand.Icon("star"), 0, 0, 24, brand.Foreground))
}
