package linkimage

import (
	"image/color"
	"math"
	"strings"
	"unicode"

	"github.com/fidraq/fidraq/khazina/internal/pkg/brand"
	"github.com/fidraq/fidraq/khazina/internal/pkg/lawh"
)

const (
	layoutWidth  = 1200
	layoutHeight = 630
	pixelScale   = 2

	Width  = layoutWidth * pixelScale
	Height = layoutHeight * pixelScale

	side      = 96
	footLine  = 574
	maxAmount = layoutWidth - 2*side
	leading   = 1.35
)

type Card struct {
	Merchant    string
	Number      string
	Currency    string
	Description string
	Pay         string
	Footer      string
	Badge       string
	Ended       string
	RTL         bool
	Language    string
}

var (
	navy  = brand.Foreground
	white = brand.Background
)

func over(alpha float64) color.RGBA {
	mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*alpha + float64(b)*(1-alpha))) }
	return color.RGBA{mix(white.R, navy.R), mix(white.G, navy.G), mix(white.B, navy.B), 0xff}
}

type Renderer struct {
	fonts brand.Fonts
}

func NewRenderer() (*Renderer, error) {
	fonts, err := brand.LoadFonts()
	if err != nil {
		return nil, err
	}
	return &Renderer{fonts: fonts}, nil
}

type block struct {
	lines []lawh.Line
	size  float32
}

func (b block) width() float32 {
	var w float32
	for _, l := range b.lines {
		w = max(w, l.Width())
	}
	return w
}

type page struct {
	*lawh.Canvas
	card Card
}

func (p page) set(text string, family *lawh.Family, size, width float32, maxLines int) block {
	t := lawh.Text{Family: family, Size: size, RTL: p.card.RTL, Lang: p.card.Language}
	return block{lines: t.Clamp(family.Drawable(text), width, maxLines), size: size}
}

func (p page) mirror(x, w float32) float32 {
	if p.card.RTL {
		return layoutWidth - x - w
	}
	return x
}

func (p page) text(b block, x, baseline float32, col color.RGBA) {
	for i, l := range b.lines {
		p.Text(l, x, baseline+float32(i)*b.size*leading, col)
	}
}

func (p page) centered(b block, baseline float32, col color.RGBA) {
	for i, l := range b.lines {
		p.Text(l, (layoutWidth-l.Width())/2, baseline+float32(i)*b.size*leading, col)
	}
}

func (p page) shape(col color.RGBA, draw func(*lawh.Path)) {
	var path lawh.Path
	draw(&path)
	p.Fill(&path, col)
}

func (r *Renderer) Render(card Card) ([]byte, error) {
	p := page{Canvas: lawh.NewCanvas(layoutWidth, layoutHeight, pixelScale, navy), card: card}
	r.body(p)
	if err := r.footer(p); err != nil {
		return nil, err
	}
	return p.PNG()
}

func (r *Renderer) body(p page) {
	const circle = 64
	card := p.card
	bold, regular := r.fonts.Semibold, r.fonts.Regular
	name := p.set(card.Merchant, bold, 38, maxAmount-circle-20, 1)
	initial := p.set(initialOf(card.Merchant), bold, 30, circle, 1)

	var amount, currency, desc, ended block
	gap := float32(18)
	if card.Ended != "" {
		ended = p.set(card.Ended, bold, 44, maxAmount, 2)
	} else {
		size := float32(132)
		for {
			amount = p.set(card.Number, bold, size, 4*layoutWidth, 1)
			currency = p.set(card.Currency, regular, size*0.46, 4*layoutWidth, 1)
			gap = size * 0.14
			if amount.width()+gap+currency.width() <= maxAmount || size <= 40 {
				break
			}
			size -= 4
		}
		if card.Description != "" {
			desc = p.set(card.Description, regular, 34, 900, 2)
		}
	}

	badgeH := float32(0)
	if card.Badge != "" {
		badgeH = 44 + 28
	}
	rowH := float32(circle)
	var middleH float32
	if card.Ended != "" {
		middleH = 40 + float32(len(ended.lines))*44*leading
	} else {
		middleH = 36 + amount.size*0.76
		if len(desc.lines) > 0 {
			middleH += 34 + float32(len(desc.lines))*34*leading
		}
	}
	top := (footLine-60-(badgeH+rowH+middleH))/2 + 20

	if card.Badge != "" {
		label := p.set(card.Badge, bold, 22, 400, 1)
		w := label.width() + 40
		x := (layoutWidth - w) / 2
		p.shape(brand.TestFrame, func(z *lawh.Path) { z.RoundRect(x, top, w, 44, 22) })
		p.centered(label, top+30, brand.TestFrameForeground)
		top += badgeH
	}

	rowW := float32(circle) + 18 + name.width()
	rowX := (layoutWidth - rowW) / 2
	cx := p.mirror(rowX, circle)
	p.shape(over(0.14), func(z *lawh.Path) { z.Circle(cx+circle/2, top+circle/2, circle/2) })
	p.shape(over(0.10), func(z *lawh.Path) { z.Circle(cx+circle/2, top+circle/2, circle/2-2) })
	p.text(initial, cx+(circle-initial.width())/2, top+circle/2+11, white)
	p.text(name, p.mirror(rowX+circle+18, name.width()), top+circle/2+13, white)
	top += rowH

	if card.Ended != "" {
		p.centered(ended, top+40+44, over(0.85))
		return
	}

	baseline := top + 36 + amount.size*0.76
	total := amount.width() + gap + currency.width()
	start := (layoutWidth - total) / 2
	p.text(amount, p.mirror(start, amount.width()), baseline, white)
	p.text(currency, p.mirror(start+amount.width()+gap, currency.width()), baseline, over(0.72))
	if len(desc.lines) > 0 {
		p.centered(desc, baseline+34+34, over(0.66))
	}
}

func (r *Renderer) footer(p page) error {
	muted := over(0.55)
	if p.card.Pay != "" && p.card.Ended == "" {
		pay := p.set(p.card.Pay, r.fonts.Regular, 24, 460, 1)
		lockX := p.mirror(side, 18)
		p.shape(muted, func(z *lawh.Path) { lock(z, lockX, footLine-19) })
		p.text(pay, p.mirror(side+30, pay.width()), footLine+8, muted)
	}
	footer := p.set(p.card.Footer, r.fonts.Regular, 24, 460, 1)
	footerX := layoutWidth - side - footer.width()
	p.text(footer, p.mirror(footerX, footer.width()), footLine+8, muted)
	return brand.Mark(p.Canvas, p.mirror(footerX-42, 30), footLine-17, 30, over(0.12), white)
}

func lock(z *lawh.Path, x, y float32) {
	z.RoundRect(x, y+9, 18, 13, 3)
	z.Arc(x+9, y+9, 7.5, 180, 360)
	z.Arc(x+9, y+9, 4.5, 360, 180)
	z.Close()
}

func initialOf(name string) string {
	for _, r := range strings.TrimSpace(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return ""
}
