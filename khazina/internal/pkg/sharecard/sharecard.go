package sharecard

import (
	"fmt"
	"image/color"

	"github.com/fidraq/fidraq/khazina/internal/pkg/brand"
	"github.com/fidraq/fidraq/khazina/internal/pkg/lawh"
)

const (
	width       = 1200
	height      = 630
	pixelScale  = 2
	Width       = width * pixelScale
	Height      = height * pixelScale
	edge        = 80
	dot         = 150
	room        = width - edge*2
	titleLines  = 3
	addressSize = 26
)

var titleSizes = []float32{76, 68, 60, 54, 48}

type Card struct {
	Lang    string `json:"lang"`
	Title   string `json:"title"`
	Kicker  string `json:"kicker,omitempty"`
	Body    string `json:"body,omitempty"`
	Address string `json:"address"`
}

type run struct {
	lines   []lawh.Line
	style   lawh.Text
	fill    color.RGBA
	leading float32
	gap     float32
}

func (r run) fits() bool {
	for _, l := range r.lines {
		if l.Width() > room {
			return false
		}
	}
	return true
}

func stacked(runs []run) float32 {
	var total float32
	for i, r := range runs {
		total += float32(len(r.lines)) * r.style.Size * r.leading
		if i > 0 {
			total += r.gap
		}
	}
	return total
}

type sheet struct {
	Card
	fonts   brand.Fonts
	rtl     bool
	logo    brand.Logo
	tall    float32
	address lawh.Line
	small   lawh.Text
	kicker  *run
}

func (s *sheet) pick(en, ar float32) float32 {
	if s.rtl {
		return ar
	}
	return en
}

func (s *sheet) place(l lawh.Line) float32 {
	if s.rtl {
		return width - edge - l.Width()
	}
	return edge
}

func Render(c Card) ([]byte, error) {
	s, err := prepare(c)
	if err != nil {
		return nil, err
	}
	runs, err := s.layout()
	if err != nil {
		return nil, err
	}
	return s.draw(runs)
}

func prepare(c Card) (*sheet, error) {
	if c.Lang != "en" && c.Lang != "ar" {
		return nil, fmt.Errorf("the share card language %q is not en or ar", c.Lang)
	}
	fonts, err := brand.LoadFonts()
	if err != nil {
		return nil, err
	}
	for _, part := range []struct{ name, text string }{{"title", c.Title}, {"section name", c.Kicker}, {"description", c.Body}, {"address", c.Address}} {
		if r, missing := fonts.Medium.Missing(part.text); missing {
			return nil, fmt.Errorf("the share card fonts cannot draw %q in the %s %q: use letters from the Latin or Arabic alphabet", string(r), part.name, part.text)
		}
	}
	logo, err := brand.Wordmark(c.Lang)
	if err != nil {
		return nil, err
	}
	s := &sheet{Card: c, fonts: fonts, rtl: c.Lang == "ar", logo: logo}
	s.tall = s.pick(48, 66)
	s.address = lawh.Text{Family: fonts.Medium, Size: addressSize, Lang: "en"}.Line(c.Address)
	if s.address.Width() > room {
		return nil, fmt.Errorf("the share card address %q is too long to fit", c.Address)
	}
	s.small = lawh.Text{Family: fonts.Medium, Size: 30, RTLScale: 1.1, RTL: s.rtl, Lang: c.Lang}
	if c.Kicker != "" {
		s.kicker = &run{lines: []lawh.Line{s.small.Line(c.Kicker)}, style: s.small, fill: brand.Primary, leading: s.pick(1.3, 1.6)}
		if !s.kicker.fits() {
			return nil, fmt.Errorf("the share card section name %q is wider than the card: shorten it", c.Kicker)
		}
	}
	return s, nil
}

func (s *sheet) ceiling() float32 {
	return edge + s.tall + 48
}

func (s *sheet) floor() float32 {
	return height - edge - addressSize - 40
}

type plan struct {
	runs     []run
	overflow bool
	crowded  bool
}

func (s *sheet) plan(size float32) plan {
	style := lawh.Text{Family: s.fonts.Semibold, Size: size, RTL: s.rtl, Lang: s.Lang}
	if !s.rtl {
		style.Tracking = -0.022
	}
	title := run{lines: style.Balance(s.Title, room), style: style, fill: brand.Foreground, leading: s.pick(1.1, 1.35), gap: s.pick(14, 10)}
	var runs []run
	if s.kicker != nil {
		runs = append(runs, *s.kicker)
	}
	runs = append(runs, title)
	if s.Body != "" {
		runs = append(runs, run{lines: s.small.Balance(s.Body, room), style: s.small, fill: brand.MutedForeground, leading: s.pick(1.45, 1.75), gap: 28})
	}
	p := plan{runs: runs, crowded: len(title.lines) > titleLines}
	for _, r := range runs {
		p.overflow = p.overflow || !r.fits()
	}
	return p
}

func (s *sheet) layout() ([]run, error) {
	var p plan
	for _, size := range titleSizes {
		p = s.plan(size)
		if !p.overflow && !p.crowded && s.floor()-stacked(p.runs) >= s.ceiling() {
			return p.runs, nil
		}
	}
	reason := "the title and the description together are taller than the card"
	switch {
	case p.overflow:
		reason = "a single word in the title or the description is wider than the card"
	case p.crowded:
		reason = fmt.Sprintf("the title needs more than %d lines even at %gpx", titleLines, titleSizes[len(titleSizes)-1])
	}
	hint := "Shorten the title."
	if s.Body != "" {
		hint = "Shorten the title or the description."
	}
	return nil, fmt.Errorf("the share card for %q does not fit: %s. %s", s.Title, reason, hint)
}

func (s *sheet) draw(runs []run) ([]byte, error) {
	canvas := lawh.NewCanvas(width, height, pixelScale, brand.Background)
	var corner lawh.Path
	corner.Circle(s.pick(width, 0), 0, dot)
	canvas.Fill(&corner, brand.Brand)
	if err := s.logo.Draw(canvas, s.pick(edge, width-edge-s.logo.Width(s.tall)), edge, s.tall, brand.Foreground); err != nil {
		return nil, err
	}
	y := s.floor() - stacked(runs)
	for i, r := range runs {
		if i > 0 {
			y += r.gap
		}
		for _, l := range r.lines {
			baseline := y + r.style.Size*(r.leading*0.5+0.36)
			y += r.style.Size * r.leading
			canvas.Text(l, s.place(l), baseline, r.fill)
		}
	}
	canvas.Text(s.address, s.place(s.address), height-edge, brand.MutedForeground)
	return canvas.PNG()
}
