package linkimage

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"
	"unicode"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/language"
	"golang.org/x/image/vector"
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
	navy  = color.RGBA{0x13, 0x20, 0x3a, 0xff}
	white = color.RGBA{0xff, 0xff, 0xff, 0xff}
	amber = color.RGBA{0xf5, 0xb8, 0x3d, 0xff}
	ink   = color.RGBA{0x3d, 0x2c, 0x00, 0xff}
	red   = color.RGBA{0xe5, 0x48, 0x2c, 0xff}
)

func over(alpha float64) color.RGBA {
	mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*alpha + float64(b)*(1-alpha))) }
	return color.RGBA{mix(white.R, navy.R), mix(white.G, navy.G), mix(white.B, navy.B), 0xff}
}

type Renderer struct {
	mu      sync.Mutex
	regular family
	bold    family
	setter  setter
	z       *vector.Rasterizer
}

func NewRenderer() (*Renderer, error) {
	regular, err := loadFamily("400")
	if err != nil {
		return nil, err
	}
	bold, err := loadFamily("600")
	if err != nil {
		return nil, err
	}
	return &Renderer{regular: regular, bold: bold, z: vector.NewRasterizer(1, 1)}, nil
}

type canvas struct {
	img  *image.RGBA
	z    *vector.Rasterizer
	rtl  bool
	inks []color.RGBA
}

func (c *canvas) fill(col color.RGBA, path func(z *shape)) {
	c.inks = append(c.inks, col)
	var s shape
	path(&s)
	s.paint(c.img, c.z, col)
}

func (c *canvas) mirror(x, w float32) float32 {
	if c.rtl {
		return layoutWidth - x - w
	}
	return x
}

func (c *canvas) text(b block, x, baseline float32, col color.RGBA) {
	c.fill(col, func(z *shape) {
		for i, line := range b.lines {
			drawLine(z, line, x, baseline+float32(i)*b.size*1.35)
		}
	})
}

func (c *canvas) centered(b block, baseline float32, col color.RGBA) {
	c.fill(col, func(z *shape) {
		for i, line := range b.lines {
			drawLine(z, line, (layoutWidth-lineWidth(line))/2, baseline+float32(i)*b.size*1.35)
		}
	})
}

func (r *Renderer) Render(card Card) ([]byte, error) {
	c := r.draw(card)
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, indexed(c.img, c.inks)); err != nil {
		return nil, fmt.Errorf("encode the link image: %w", err)
	}
	return out.Bytes(), nil
}

func (r *Renderer) draw(card Card) *canvas {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setter.dir = di.DirectionLTR
	if card.RTL {
		r.setter.dir = di.DirectionRTL
	}
	r.setter.lang = language.NewLanguage(card.Language)
	c := &canvas{img: image.NewRGBA(image.Rect(0, 0, Width, Height)), z: r.z, rtl: card.RTL, inks: []color.RGBA{navy}}
	draw.Draw(c.img, c.img.Bounds(), image.NewUniform(navy), image.Point{}, draw.Src)

	r.body(c, card)
	r.footer(c, card)
	return c
}

func (r *Renderer) body(c *canvas, card Card) {
	const circle = 64
	name := r.setter.set(card.Merchant, r.bold, 38, maxAmount-circle-20, 1)
	initial := r.setter.set(initialOf(card.Merchant), r.bold, 30, circle, 1)

	var amount, currency, desc, ended block
	gap := float32(18)
	if card.Ended != "" {
		ended = r.setter.set(card.Ended, r.bold, 44, maxAmount, 2)
	} else {
		size := float32(132)
		for {
			amount = r.setter.set(card.Number, r.bold, size, 4*layoutWidth, 1)
			currency = r.setter.set(card.Currency, r.regular, size*0.46, 4*layoutWidth, 1)
			gap = size * 0.14
			if amount.width()+gap+currency.width() <= maxAmount || size <= 40 {
				break
			}
			size -= 4
		}
		if card.Description != "" {
			desc = r.setter.set(card.Description, r.regular, 34, 900, 2)
		}
	}

	badgeH := float32(0)
	if card.Badge != "" {
		badgeH = 44 + 28
	}
	rowH := float32(circle)
	var middleH float32
	if card.Ended != "" {
		middleH = 40 + float32(len(ended.lines))*44*1.35
	} else {
		middleH = 36 + amount.size*0.76
		if len(desc.lines) > 0 {
			middleH += 34 + float32(len(desc.lines))*34*1.35
		}
	}
	top := (footLine-60-(badgeH+rowH+middleH))/2 + 20

	if card.Badge != "" {
		label := r.setter.set(card.Badge, r.bold, 22, 400, 1)
		w := label.width() + 40
		x := (layoutWidth - w) / 2
		c.fill(amber, func(z *shape) { pill(z, x, top, w, 44) })
		c.centered(label, top+30, ink)
		top += badgeH
	}

	rowW := float32(circle) + 18 + name.width()
	rowX := (layoutWidth - rowW) / 2
	cx := c.mirror(rowX, circle)
	c.fill(over(0.14), func(z *shape) { disc(z, cx+circle/2, top+circle/2, circle/2) })
	c.fill(over(0.10), func(z *shape) { disc(z, cx+circle/2, top+circle/2, circle/2-2) })
	c.text(initial, cx+(circle-initial.width())/2, top+circle/2+11, white)
	c.text(name, c.mirror(rowX+circle+18, name.width()), top+circle/2+13, white)
	top += rowH

	if card.Ended != "" {
		c.centered(ended, top+40+44, over(0.85))
		return
	}

	baseline := top + 36 + amount.size*0.76
	total := amount.width() + gap + currency.width()
	start := (layoutWidth - total) / 2
	c.text(amount, c.mirror(start, amount.width()), baseline, white)
	c.text(currency, c.mirror(start+amount.width()+gap, currency.width()), baseline, over(0.72))
	if len(desc.lines) > 0 {
		c.centered(desc, baseline+34+34, over(0.66))
	}
}

func (r *Renderer) footer(c *canvas, card Card) {
	muted := over(0.55)
	if card.Pay != "" && card.Ended == "" {
		pay := r.setter.set(card.Pay, r.regular, 24, 460, 1)
		lockX := c.mirror(side, 18)
		c.fill(muted, func(z *shape) { lock(z, lockX, footLine-19) })
		c.text(pay, c.mirror(side+30, pay.width()), footLine+8, muted)
	}
	brand := r.setter.set(card.Footer, r.regular, 24, 460, 1)
	brandX := layoutWidth - side - brand.width()
	c.text(brand, c.mirror(brandX, brand.width()), footLine+8, muted)
	markX := c.mirror(brandX-42, 30)
	r.mark(c, markX, footLine-17, 30)
}

func (r *Renderer) mark(c *canvas, x, y, size float32) {
	s := size / 100
	c.fill(over(0.12), func(z *shape) { roundRect(z, x, y, size, size, 23*s) })
	at := func(px, py float32) (float32, float32) {
		return x + (50+0.15*(px-560))*s, y + (50+0.15*(py-325))*s
	}
	rect := func(z *shape, x0, y0, x1, y1 float32) {
		z.MoveTo(at(x0, y0))
		z.LineTo(at(x1, y0))
		z.LineTo(at(x1, y1))
		z.LineTo(at(x0, y1))
		z.ClosePath()
	}
	c.fill(white, func(z *shape) {
		rect(z, 446, 248, 514, 512)
		rect(z, 400, 258, 597, 322)
		rect(z, 652, 252, 720, 512)
		hook := polar(556, 248)
		z.MoveTo(at(hook(110, 180)))
		for a := float64(180); a <= 308; a += 4 {
			z.LineTo(at(hook(110, a)))
		}
		z.LineTo(at(hook(42, 308)))
		for a := float64(308); a >= 180; a -= 4 {
			z.LineTo(at(hook(42, a)))
		}
		z.ClosePath()
	})
	dx, dy := at(686, 180)
	c.fill(red, func(z *shape) { disc(z, dx, dy, 42*0.15*s) })
}

func polar(cx, cy float32) func(r float32, deg float64) (float32, float32) {
	return func(r float32, deg float64) (float32, float32) {
		rad := deg * math.Pi / 180
		return cx + r*float32(math.Cos(rad)), cy + r*float32(math.Sin(rad))
	}
}

func disc(z *shape, cx, cy, r float32) {
	at := polar(cx, cy)
	z.MoveTo(at(r, 0))
	for a := float64(3); a < 360; a += 3 {
		z.LineTo(at(r, a))
	}
	z.ClosePath()
}

func roundRect(z *shape, x, y, w, h, r float32) {
	corner := func(cx, cy float32, from float64) {
		at := polar(cx, cy)
		for a := from; a <= from+90; a += 6 {
			z.LineTo(at(r, a))
		}
	}
	z.MoveTo(x+r, y)
	corner(x+w-r, y+r, 270)
	corner(x+w-r, y+h-r, 0)
	corner(x+r, y+h-r, 90)
	corner(x+r, y+r, 180)
	z.ClosePath()
}

func pill(z *shape, x, y, w, h float32) {
	roundRect(z, x, y, w, h, h/2)
}

func lock(z *shape, x, y float32) {
	roundRect(z, x, y+9, 18, 13, 3)
	at := polar(x+9, y+9)
	z.MoveTo(at(7.5, 180))
	for a := float64(180); a <= 360; a += 6 {
		z.LineTo(at(7.5, a))
	}
	z.LineTo(at(4.5, 360))
	for a := float64(360); a >= 180; a -= 6 {
		z.LineTo(at(4.5, a))
	}
	z.ClosePath()
}

func initialOf(name string) string {
	for _, r := range strings.TrimSpace(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return ""
}
