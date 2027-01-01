package linkimage

import (
	"fmt"
	"image/color"
	"math"

	"github.com/fidraq/fidraq/khazina/internal/pkg/brand"
	"github.com/fidraq/fidraq/khazina/internal/pkg/lawh"
)

const (
	layoutWidth  = 1200
	layoutHeight = 630
	pixelScale   = 2

	Width  = layoutWidth * pixelScale
	Height = layoutHeight * pixelScale

	side    = 80
	top     = 60
	bottom  = layoutHeight - 60
	room    = layoutWidth - 2*side
	leading = 1.35
	capHigh = 0.7

	rowSize      = 38
	badgeSize    = 26
	poweredSize  = 24
	wordmarkHigh = 30
	amountMost   = 216
	amountLeast  = 60
	detailSize   = 34
	messageSize  = 40
	markSize     = 60
	haloWidth    = markSize * 10 / 56
	messageGap   = 24
)

type Tone string

const (
	Open        Tone = "open"
	Paid        Tone = "paid"
	Unavailable Tone = "unavailable"
	Final       Tone = "final"
)

type Card struct {
	Merchant    string
	Whole       string
	Fraction    string
	Currency    string
	Description string
	Pay         string
	Tone        Tone
	Icon        brand.Icon
	Message     string
	Badge       string
	Powered     string
	RTL         bool
	Language    string
}

func mix(fg, bg color.RGBA, alpha float64) color.RGBA {
	m := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*alpha + float64(b)*(1-alpha))) }
	return color.RGBA{m(fg.R, bg.R), m(fg.G, bg.G), m(fg.B, bg.B), 0xff}
}

var (
	paper     = brand.Background
	ink       = brand.Foreground
	muted     = mix(ink, paper, 0.6)
	faint     = mix(ink, paper, 0.4)
	pale      = mix(ink, paper, 0.25)
	badgeFill = mix(brand.TestFrame, paper, 0.3)
	badgeInk  = mix(brand.Warning, ink, 0.8)
)

type look struct {
	digits, dot, currency, message color.RGBA
	fill, glyph, halo              color.RGBA
}

func status(disc, glyph, digits, currency, message color.RGBA) look {
	return look{digits: digits, dot: disc, currency: currency, message: message, fill: disc, glyph: glyph, halo: mix(disc, paper, 0.15)}
}

func lookOf(t Tone) (look, error) {
	switch t {
	case Open:
		return look{digits: ink, dot: brand.Brand, currency: muted}, nil
	case Paid:
		return status(brand.StatusPaid, brand.StatusPaidForeground, ink, muted, brand.StatusPaid), nil
	case Unavailable:
		return status(brand.StatusUnavailable, brand.StatusUnavailableForeground, pale, pale, ink), nil
	case Final:
		return status(brand.StatusFinal, brand.StatusFinalForeground, pale, pale, ink), nil
	}
	return look{}, fmt.Errorf("a link image has no look for the tone %q", t)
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

func (p page) style(family *lawh.Family, size float32, rtl bool) lawh.Text {
	return lawh.Text{Family: family, Size: size, RTL: rtl, Lang: p.card.Language}
}

func (p page) set(text string, family *lawh.Family, size, width float32, maxLines int) block {
	return block{lines: p.style(family, size, p.card.RTL).Clamp(family.Drawable(text), width, maxLines), size: size}
}

func (p page) mirror(x, w float32) float32 {
	if p.card.RTL {
		return layoutWidth - x - w
	}
	return x
}

func (p page) text(b block, x, baseline float32, col color.RGBA) {
	for i, l := range b.lines {
		p.Text(l, p.mirror(x, l.Width()), baseline+float32(i)*b.size*leading, col)
	}
}

func (p page) shape(col color.RGBA, draw func(*lawh.Path)) {
	var path lawh.Path
	draw(&path)
	p.Fill(&path, col)
}

func (r *Renderer) Render(card Card) ([]byte, error) {
	logo, err := brand.Wordmark(card.Language)
	if err != nil {
		return nil, err
	}
	l, err := lookOf(card.Tone)
	if err != nil {
		return nil, err
	}
	p := page{Canvas: lawh.NewCanvas(layoutWidth, layoutHeight, pixelScale, paper), card: card}
	if err := r.header(p, logo); err != nil {
		return nil, err
	}
	lowest, err := r.footer(p, l)
	if err != nil {
		return nil, err
	}
	r.amount(p, l, top+rowSize*leading, lowest)
	return p.PNG()
}

func (r *Renderer) header(p page, logo brand.Logo) error {
	card := p.card
	middle := float32(top) + rowSize*leading/2
	powered := p.set(card.Powered, r.fonts.Regular, poweredSize, room/3, 1)
	mark := logo.Width(wordmarkHigh)
	brandW := powered.width() + 12 + mark
	start := float32(layoutWidth - side - brandW)
	p.text(powered, start, middle+poweredSize*capHigh/2, faint)
	if err := logo.Draw(p.Canvas, p.mirror(start+powered.width()+12, mark), middle-wordmarkHigh/2, wordmarkHigh, ink); err != nil {
		return err
	}

	var badge block
	badgeW := float32(0)
	if card.Badge != "" {
		badge = p.set(card.Badge, r.fonts.Semibold, badgeSize, room/3, 1)
		badgeW = badge.width() + 36
	}
	nameRoom := room - brandW - 40
	if badgeW > 0 {
		nameRoom -= badgeW + 18
	}
	name := p.set(card.Merchant, r.fonts.Semibold, rowSize, nameRoom, 1)
	p.text(name, side, middle+rowSize*capHigh/2, ink)
	if badgeW > 0 {
		x := side + name.width() + 18
		h := float32(badgeSize*leading + 6)
		p.shape(badgeFill, func(z *lawh.Path) { z.RoundRect(p.mirror(x, badgeW), middle-h/2, badgeW, h, h/2) })
		p.text(badge, x+18, middle+badgeSize*capHigh/2, badgeInk)
	}
	return nil
}

func (r *Renderer) footer(p page, l look) (float32, error) {
	card := p.card
	if card.Tone == Open {
		text := card.Description
		if text == "" {
			text = card.Pay
		}
		detail := p.set(text, r.fonts.Regular, detailSize, room, 2)
		last := float32(bottom) - detailSize*0.28
		first := last - float32(len(detail.lines)-1)*detailSize*leading
		p.text(detail, side, first, muted)
		return first - detailSize*capHigh - 40, nil
	}
	middle := float32(bottom) - markSize/2
	cx := p.mirror(side, markSize) + markSize/2
	p.shape(l.halo, func(z *lawh.Path) { z.Circle(cx, middle, markSize/2+haloWidth) })
	p.shape(l.fill, func(z *lawh.Path) { z.Circle(cx, middle, markSize/2) })
	if err := brand.DrawIcon(p.Canvas, card.Icon, cx-markSize/4, middle-markSize/4, markSize/2, l.glyph); err != nil {
		return 0, err
	}
	message := p.set(card.Message, r.fonts.Semibold, messageSize, room-markSize-messageGap, 1)
	p.text(message, side+markSize+messageGap, middle+messageSize*capHigh/2, l.message)
	return middle - markSize/2 - haloWidth - 40, nil
}

type amountRun struct {
	whole, fraction, currency lawh.Line
	size, dot, gap, margin    float32
}

func (a amountRun) digits() float32 {
	w := a.whole.Width() + a.dot + a.margin
	if a.fraction.Empty() {
		return w
	}
	return w + a.margin + a.fraction.Width()
}

func (a amountRun) width() float32 {
	return a.digits() + a.gap + a.currency.Width()
}

func (r *Renderer) measure(p page, size float32) amountRun {
	card := p.card
	digits := lawh.Text{Family: r.fonts.Semibold, Size: size, Tracking: -0.02, Lang: card.Language}
	return amountRun{
		whole:    digits.Line(card.Whole),
		fraction: digits.Line(card.Fraction),
		currency: p.style(r.fonts.Medium, size*0.3, card.RTL).Line(r.fonts.Medium.Drawable(card.Currency)),
		size:     size,
		dot:      size * 0.15,
		gap:      size * 0.12,
		margin:   size * 0.06,
	}
}

func (r *Renderer) amount(p page, l look, upper, lower float32) {
	a := r.measure(p, amountMost)
	for a.width() > room && a.size > amountLeast {
		a = r.measure(p, a.size-4)
	}
	baseline := (upper+lower)/2 + a.size*capHigh/2
	digitsX := p.mirror(side, a.digits())
	currencyX := side + a.digits() + a.gap
	x := digitsX
	p.Text(a.whole, x, baseline, l.digits)
	x += a.whole.Width() + a.margin
	dotX := x
	p.shape(l.dot, func(z *lawh.Path) { z.Circle(dotX+a.dot/2, baseline-a.size*0.02-a.dot/2, a.dot/2) })
	x += a.dot + a.margin
	p.Text(a.fraction, x, baseline, l.digits)
	p.Text(a.currency, p.mirror(currencyX, a.currency.Width()), baseline, l.currency)
}
