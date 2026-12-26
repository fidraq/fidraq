package lawh

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type op struct {
	kind byte
	pts  [6]float32
}

type Path struct {
	ops        []op
	started    bool
	x0, y0     float32
	x, y       float32
	minX, minY float32
	maxX, maxY float32
	hasPoint   bool
}

func (p *Path) see(pts ...float32) {
	for i := 0; i+1 < len(pts); i += 2 {
		if !p.hasPoint {
			p.minX, p.maxX, p.minY, p.maxY = pts[i], pts[i], pts[i+1], pts[i+1]
			p.hasPoint = true
		}
		p.minX, p.maxX = min(p.minX, pts[i]), max(p.maxX, pts[i])
		p.minY, p.maxY = min(p.minY, pts[i+1]), max(p.maxY, pts[i+1])
	}
}

func (p *Path) add(kind byte, pts ...float32) {
	o := op{kind: kind}
	copy(o.pts[:], pts)
	p.ops = append(p.ops, o)
	p.see(pts...)
	if n := len(pts); n >= 2 {
		p.x, p.y = pts[n-2], pts[n-1]
	}
}

func (p *Path) MoveTo(x, y float32) {
	p.add('M', x, y)
	p.started, p.x0, p.y0 = true, x, y
}

func (p *Path) LineTo(x, y float32) {
	if !p.started {
		p.MoveTo(x, y)
		return
	}
	p.add('L', x, y)
}

func (p *Path) QuadTo(ax, ay, x, y float32) {
	if !p.started {
		p.MoveTo(p.x, p.y)
	}
	p.add('Q', ax, ay, x, y)
}

func (p *Path) CubeTo(ax, ay, bx, by, x, y float32) {
	if !p.started {
		p.MoveTo(p.x, p.y)
	}
	p.add('C', ax, ay, bx, by, x, y)
}

func (p *Path) Close() {
	if !p.started {
		return
	}
	p.add('Z')
	p.started = false
	p.x, p.y = p.x0, p.y0
}

func (p *Path) Arc(cx, cy, r, from, to float32) {
	p.ellipse(float64(cx), float64(cy), float64(r), float64(r), 0, float64(from)*math.Pi/180, float64(to-from)*math.Pi/180)
}

func (p *Path) ellipse(cx, cy, rx, ry, phi, start, sweep float64) {
	cos, sin := math.Cos(phi), math.Sin(phi)
	at := func(a float64) (float64, float64) {
		x, y := rx*math.Cos(a), ry*math.Sin(a)
		return cx + x*cos - y*sin, cy + x*sin + y*cos
	}
	tangent := func(a float64) (float64, float64) {
		x, y := -rx*math.Sin(a), ry*math.Cos(a)
		return x*cos - y*sin, x*sin + y*cos
	}
	x, y := at(start)
	p.LineTo(float32(x), float32(y))
	steps := int(math.Ceil(math.Abs(sweep) / (math.Pi / 2)))
	step := sweep / float64(max(steps, 1))
	k := 4.0 / 3 * math.Tan(step/4)
	for i := range steps {
		a0 := start + float64(i)*step
		a1 := a0 + step
		x0, y0 := at(a0)
		x1, y1 := at(a1)
		dx0, dy0 := tangent(a0)
		dx1, dy1 := tangent(a1)
		p.CubeTo(float32(x0+k*dx0), float32(y0+k*dy0), float32(x1-k*dx1), float32(y1-k*dy1), float32(x1), float32(y1))
	}
}

func (p *Path) Circle(cx, cy, r float32) {
	p.MoveTo(cx+r, cy)
	p.Arc(cx, cy, r, 0, 360)
	p.Close()
}

func (p *Path) RoundRect(x, y, w, h, r float32) {
	p.MoveTo(x+r, y)
	p.Arc(x+w-r, y+r, r, 270, 360)
	p.Arc(x+w-r, y+h-r, r, 0, 90)
	p.Arc(x+r, y+h-r, r, 90, 180)
	p.Arc(x+r, y+r, r, 180, 270)
	p.Close()
}

type Transform struct {
	Scale float32
	X, Y  float32
}

func (m Transform) at(x, y float64) (float32, float32) {
	return m.X + float32(x)*m.Scale, m.Y + float32(y)*m.Scale
}

func (p *Path) SVG(d string, m Transform) error {
	s := &svgPen{svgScanner: svgScanner{d: d}, path: p, m: m}
	for {
		s.space()
		if s.done() {
			return nil
		}
		if c := s.d[s.i]; strings.IndexByte("MmLlHhVvQqTtCcSsAaZz", c) >= 0 {
			s.cmd = c
			s.i++
		} else if s.cmd == 0 {
			return fmt.Errorf("the SVG path %q does not start with a command", d)
		} else if s.cmd|0x20 == 'z' {
			return fmt.Errorf("the SVG path %q has numbers after a z, which takes none", d)
		}
		if err := s.step(); err != nil {
			return err
		}
	}
}

type svgPen struct {
	svgScanner
	path         *Path
	m            Transform
	cmd, last    byte
	x, y         float64
	startX       float64
	startY       float64
	ctrlX, ctrlY float64
	reopen       bool
}

func (s *svgPen) point() (float64, float64, error) {
	x, y, err := s.pair()
	if s.cmd >= 'a' {
		x, y = x+s.x, y+s.y
	}
	return x, y, err
}

func (s *svgPen) coord(rel float64) (float64, error) {
	v, err := s.number()
	if s.cmd >= 'a' {
		v += rel
	}
	return v, err
}

func (s *svgPen) step() error {
	kind := s.cmd | 0x20
	if s.reopen && kind != 'z' && kind != 'm' {
		s.path.MoveTo(s.m.at(s.startX, s.startY))
	}
	s.reopen = kind == 'z'
	var err error
	switch kind {
	case 'z':
		s.path.Close()
		s.x, s.y = s.startX, s.startY
	case 'm':
		if s.x, s.y, err = s.point(); err == nil {
			s.startX, s.startY = s.x, s.y
			s.path.MoveTo(s.m.at(s.x, s.y))
			s.cmd = 'L' | (s.cmd & 0x20)
		}
	case 'l':
		if s.x, s.y, err = s.point(); err == nil {
			s.path.LineTo(s.m.at(s.x, s.y))
		}
	case 'h':
		if s.x, err = s.coord(s.x); err == nil {
			s.path.LineTo(s.m.at(s.x, s.y))
		}
	case 'v':
		if s.y, err = s.coord(s.y); err == nil {
			s.path.LineTo(s.m.at(s.x, s.y))
		}
	case 'q', 't':
		err = s.quad(kind)
	case 'c', 's':
		err = s.cube(kind)
	case 'a':
		err = s.arc()
	}
	if err != nil {
		return err
	}
	s.last = kind
	if kind != 'q' && kind != 't' && kind != 'c' && kind != 's' {
		s.ctrlX, s.ctrlY = s.x, s.y
	}
	return nil
}

func (s *svgPen) reflected(kind byte, pair ...byte) (float64, float64, error) {
	if kind == pair[0] {
		return s.point()
	}
	if s.last == pair[0] || s.last == pair[1] {
		return 2*s.x - s.ctrlX, 2*s.y - s.ctrlY, nil
	}
	return s.x, s.y, nil
}

func (s *svgPen) quad(kind byte) error {
	ax, ay, err := s.reflected(kind, 'q', 't')
	if err != nil {
		return err
	}
	x, y, err := s.point()
	if err != nil {
		return err
	}
	s.ctrlX, s.ctrlY, s.x, s.y = ax, ay, x, y
	qx, qy := s.m.at(ax, ay)
	ex, ey := s.m.at(x, y)
	s.path.QuadTo(qx, qy, ex, ey)
	return nil
}

func (s *svgPen) cube(kind byte) error {
	ax, ay, err := s.reflected(kind, 'c', 's')
	if err != nil {
		return err
	}
	bx, by, err := s.point()
	if err != nil {
		return err
	}
	x, y, err := s.point()
	if err != nil {
		return err
	}
	s.ctrlX, s.ctrlY, s.x, s.y = bx, by, x, y
	p1x, p1y := s.m.at(ax, ay)
	p2x, p2y := s.m.at(bx, by)
	ex, ey := s.m.at(x, y)
	s.path.CubeTo(p1x, p1y, p2x, p2y, ex, ey)
	return nil
}

func (s *svgPen) arc() error {
	var v [5]float64
	for i := range v {
		var err error
		if i == 3 || i == 4 {
			v[i], err = s.flag()
		} else {
			v[i], err = s.number()
		}
		if err != nil {
			return err
		}
	}
	x, y, err := s.point()
	if err != nil {
		return err
	}
	s.path.svgArc(s.m, s.x, s.y, v[0], v[1], v[2], v[3] != 0, v[4] != 0, x, y)
	s.x, s.y = x, y
	return nil
}

func (p *Path) svgArc(m Transform, x1, y1, rx, ry, angle float64, large, sweep bool, x2, y2 float64) {
	if x1 == x2 && y1 == y2 {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		p.LineTo(m.at(x2, y2))
		return
	}
	phi := angle * math.Pi / 180
	cos, sin := math.Cos(phi), math.Sin(phi)
	dx, dy := (x1-x2)/2, (y1-y2)/2
	xp, yp := cos*dx+sin*dy, -sin*dx+cos*dy
	if l := xp*xp/(rx*rx) + yp*yp/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	num := rx*rx*ry*ry - rx*rx*yp*yp - ry*ry*xp*xp
	den := rx*rx*yp*yp + ry*ry*xp*xp
	c := math.Sqrt(math.Max(0, num/den))
	if large == sweep {
		c = -c
	}
	cxp, cyp := c*rx*yp/ry, -c*ry*xp/rx
	cx := cos*cxp - sin*cyp + (x1+x2)/2
	cy := sin*cxp + cos*cyp + (y1+y2)/2
	angleOf := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
	}
	start := angleOf(1, 0, (xp-cxp)/rx, (yp-cyp)/ry)
	delta := angleOf((xp-cxp)/rx, (yp-cyp)/ry, (-xp-cxp)/rx, (-yp-cyp)/ry)
	if !sweep && delta > 0 {
		delta -= 2 * math.Pi
	} else if sweep && delta < 0 {
		delta += 2 * math.Pi
	}
	var arc Path
	arc.MoveTo(float32(x1), float32(y1))
	arc.ellipse(cx, cy, rx, ry, phi, start, delta)
	for _, o := range arc.ops[2:] {
		ax, ay := m.at(float64(o.pts[0]), float64(o.pts[1]))
		bx, by := m.at(float64(o.pts[2]), float64(o.pts[3]))
		ex, ey := m.at(float64(o.pts[4]), float64(o.pts[5]))
		p.CubeTo(ax, ay, bx, by, ex, ey)
	}
}

type svgScanner struct {
	d string
	i int
}

func (s *svgScanner) done() bool {
	return s.i >= len(s.d)
}

func (s *svgScanner) space() {
	for !s.done() && strings.IndexByte(" \t\r\n,", s.d[s.i]) >= 0 {
		s.i++
	}
}

func (s *svgScanner) number() (float64, error) {
	s.space()
	start := s.i
	if !s.done() && (s.d[s.i] == '-' || s.d[s.i] == '+') {
		s.i++
	}
	dot, digits := false, false
scan:
	for !s.done() {
		c := s.d[s.i]
		switch {
		case c >= '0' && c <= '9':
			digits = true
		case c == '.' && !dot:
			dot = true
		case (c == 'e' || c == 'E') && digits:
			s.i++
			if !s.done() && (s.d[s.i] == '-' || s.d[s.i] == '+') {
				s.i++
			}
			continue
		default:
			break scan
		}
		s.i++
	}
	v, err := strconv.ParseFloat(s.d[start:s.i], 64)
	if err != nil {
		return 0, fmt.Errorf("the SVG path has a bad number at %d: %q", start, s.d[start:min(start+12, len(s.d))])
	}
	return v, nil
}

func (s *svgScanner) flag() (float64, error) {
	s.space()
	if s.done() || (s.d[s.i] != '0' && s.d[s.i] != '1') {
		return 0, fmt.Errorf("the SVG path has a bad arc flag at %d", s.i)
	}
	s.i++
	return float64(s.d[s.i-1] - '0'), nil
}

func (s *svgScanner) pair() (float64, float64, error) {
	x, err := s.number()
	if err != nil {
		return 0, 0, err
	}
	y, err := s.number()
	return x, y, err
}
