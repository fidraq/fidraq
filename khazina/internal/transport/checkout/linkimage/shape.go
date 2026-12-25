package linkimage

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

type op struct {
	kind byte
	pts  [6]float32
}

type shape struct {
	ops                    []op
	minX, minY, maxX, maxY float32
}

func (s *shape) see(xs ...float32) {
	for i := 0; i+1 < len(xs); i += 2 {
		if len(s.ops) == 1 && i == 0 {
			s.minX, s.maxX, s.minY, s.maxY = xs[0], xs[0], xs[1], xs[1]
		}
		s.minX, s.maxX = min(s.minX, xs[i]), max(s.maxX, xs[i])
		s.minY, s.maxY = min(s.minY, xs[i+1]), max(s.maxY, xs[i+1])
	}
}

func (s *shape) add(kind byte, xs ...float32) {
	for i := range xs {
		xs[i] *= pixelScale
	}
	o := op{kind: kind}
	copy(o.pts[:], xs)
	s.ops = append(s.ops, o)
	s.see(xs...)
}

func (s *shape) MoveTo(x, y float32)                 { s.add('M', x, y) }
func (s *shape) LineTo(x, y float32)                 { s.add('L', x, y) }
func (s *shape) QuadTo(ax, ay, x, y float32)         { s.add('Q', ax, ay, x, y) }
func (s *shape) CubeTo(ax, ay, bx, by, x, y float32) { s.add('C', ax, ay, bx, by, x, y) }
func (s *shape) ClosePath()                          { s.add('Z') }

func (s *shape) paint(img *image.RGBA, z *vector.Rasterizer, col color.Color) {
	if len(s.ops) == 0 {
		return
	}
	area := image.Rect(int(math.Floor(float64(s.minX)))-1, int(math.Floor(float64(s.minY)))-1, int(math.Ceil(float64(s.maxX)))+1, int(math.Ceil(float64(s.maxY)))+1).Intersect(img.Bounds())
	if area.Empty() {
		return
	}
	ox, oy := float32(area.Min.X), float32(area.Min.Y)
	z.Reset(area.Dx(), area.Dy())
	z.DrawOp = draw.Over
	for _, o := range s.ops {
		p := o.pts
		switch o.kind {
		case 'M':
			z.MoveTo(p[0]-ox, p[1]-oy)
		case 'L':
			z.LineTo(p[0]-ox, p[1]-oy)
		case 'Q':
			z.QuadTo(p[0]-ox, p[1]-oy, p[2]-ox, p[3]-oy)
		case 'C':
			z.CubeTo(p[0]-ox, p[1]-oy, p[2]-ox, p[3]-oy, p[4]-ox, p[5]-oy)
		case 'Z':
			z.ClosePath()
		}
	}
	z.Draw(img, area, image.NewUniform(col), image.Point{})
}
