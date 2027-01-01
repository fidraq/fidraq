package brand

import (
	"embed"
	"fmt"
	"image/color"
	"sync"

	"github.com/fidraq/fidraq/khazina/internal/pkg/lawh"
)

//go:embed fonts/*.woff
var files embed.FS

type Fonts struct {
	Regular  *lawh.Family
	Medium   *lawh.Family
	Semibold *lawh.Family
}

var LoadFonts = sync.OnceValues(func() (Fonts, error) {
	family := func(weight int) (*lawh.Family, error) {
		var fonts []*lawh.Font
		for _, name := range fontFiles[weight] {
			data, err := files.ReadFile(name)
			if err != nil {
				return nil, fmt.Errorf("read the brand font %s: %w", name, err)
			}
			f, err := lawh.ParseFont(data)
			if err != nil {
				return nil, fmt.Errorf("the brand font %s: %w", name, err)
			}
			fonts = append(fonts, f)
		}
		return lawh.NewFamily(fonts...), nil
	}
	var out Fonts
	var err error
	for weight, into := range map[int]**lawh.Family{400: &out.Regular, 500: &out.Medium, 600: &out.Semibold} {
		if *into, err = family(weight); err != nil {
			return Fonts{}, err
		}
	}
	return out, nil
})

type wordmark struct {
	viewBox [4]float32
	ink     string
	dot     string
}

type Logo struct {
	lang string
	mark wordmark
}

func Wordmark(lang string) (Logo, error) {
	w, ok := wordmarks[lang]
	if !ok {
		return Logo{}, fmt.Errorf("the brand has no %q wordmark", lang)
	}
	return Logo{lang: lang, mark: w}, nil
}

func (l Logo) Width(height float32) float32 {
	return height * l.mark.viewBox[2] / l.mark.viewBox[3]
}

func (l Logo) Draw(c *lawh.Canvas, x, y, height float32, ink color.RGBA) error {
	box := l.mark.viewBox
	s := height / box[3]
	at := lawh.Transform{Scale: s, X: x - box[0]*s, Y: y - box[1]*s}
	var body, dot lawh.Path
	if err := body.SVG(l.mark.ink, at); err != nil {
		return fmt.Errorf("the %s wordmark: %w", l.lang, err)
	}
	if err := dot.SVG(l.mark.dot, at); err != nil {
		return fmt.Errorf("the %s wordmark dot: %w", l.lang, err)
	}
	c.Fill(&body, ink)
	c.Fill(&dot, Brand)
	return nil
}

type markShape struct {
	radius           float32
	scale, x, y      float32
	path             string
	dotX, dotY, dotR float32
}

func Mark(c *lawh.Canvas, x, y, size float32, tile, ink color.RGBA) error {
	m := appMark
	s := size / 100
	var square lawh.Path
	square.RoundRect(x, y, size, size, m.radius*s)
	c.Fill(&square, tile)
	at := lawh.Transform{Scale: m.scale * s, X: x + (50-m.scale*m.x)*s, Y: y + (50-m.scale*m.y)*s}
	var f lawh.Path
	if err := f.SVG(m.path, at); err != nil {
		return fmt.Errorf("the brand mark: %w", err)
	}
	c.Fill(&f, ink)
	var dot lawh.Path
	dx, dy := at.Scale*m.dotX+at.X, at.Scale*m.dotY+at.Y
	dot.Circle(dx, dy, m.dotR*at.Scale)
	c.Fill(&dot, Brand)
	return nil
}

type Icon string

func (i Icon) Path() string {
	return iconPaths[i]
}

func DrawIcon(c *lawh.Canvas, icon Icon, x, y, size float32, ink color.RGBA) error {
	d, ok := iconPaths[icon]
	if !ok {
		return fmt.Errorf("the brand has no %q icon", icon)
	}
	var p lawh.Path
	if err := p.SVG(d, lawh.Transform{Scale: size / IconGrid, X: x, Y: y}); err != nil {
		return fmt.Errorf("the %s icon: %w", icon, err)
	}
	c.Fill(&p, ink)
	return nil
}
