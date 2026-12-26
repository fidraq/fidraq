package lawh

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	ot "github.com/go-text/typesetting/font/opentype"
	"golang.org/x/image/vector"
)

type Canvas struct {
	img   *image.RGBA
	scale float32
	inks  []color.RGBA
	z     vector.Rasterizer
	mask  *image.Alpha
}

func NewCanvas(width, height int, scale float32, background color.RGBA) *Canvas {
	img := image.NewRGBA(image.Rect(0, 0, int(math.Round(float64(float32(width)*scale))), int(math.Round(float64(float32(height)*scale)))))
	draw.Draw(img, img.Bounds(), image.NewUniform(background), image.Point{}, draw.Src)
	return &Canvas{img: img, scale: scale, inks: []color.RGBA{background}}
}

func (c *Canvas) Image() *image.RGBA {
	return c.img
}

func (c *Canvas) Fill(p *Path, col color.RGBA) {
	c.inks = append(c.inks, col)
	if !p.hasPoint {
		return
	}
	s := c.scale
	full := image.Rect(int(math.Floor(float64(p.minX*s)))-1, int(math.Floor(float64(p.minY*s)))-1, int(math.Ceil(float64(p.maxX*s)))+1, int(math.Ceil(float64(p.maxY*s)))+1)
	area := full.Intersect(c.img.Bounds())
	if area.Empty() {
		return
	}
	ox, oy := float32(area.Min.X), float32(area.Min.Y)
	c.z.Reset(area.Dx(), area.Dy())
	c.z.DrawOp = draw.Src
	for _, o := range p.ops {
		q := o.pts
		switch o.kind {
		case 'M':
			c.z.MoveTo(q[0]*s-ox, q[1]*s-oy)
		case 'L':
			c.z.LineTo(q[0]*s-ox, q[1]*s-oy)
		case 'Q':
			c.z.QuadTo(q[0]*s-ox, q[1]*s-oy, q[2]*s-ox, q[3]*s-oy)
		case 'C':
			c.z.CubeTo(q[0]*s-ox, q[1]*s-oy, q[2]*s-ox, q[3]*s-oy, q[4]*s-ox, q[5]*s-oy)
		case 'Z':
			c.z.ClosePath()
		}
	}
	bounds := image.Rect(0, 0, area.Dx(), area.Dy())
	if c.mask == nil || !bounds.In(c.mask.Rect) {
		c.mask = image.NewAlpha(bounds)
	}
	c.z.Draw(c.mask, bounds, image.Opaque, image.Point{})
	draw.DrawMask(c.img, area, image.NewUniform(col), image.Point{}, c.mask, image.Point{}, draw.Over)
}

func (c *Canvas) Text(l Line, x, baseline float32, col color.RGBA) {
	var p Path
	for _, g := range l.glyphs {
		if g.outline != nil {
			trace(&p, g.outline.Segments, x+g.x, baseline+g.y, g.scale)
		}
	}
	c.Fill(&p, col)
}

func trace(p *Path, segments []ot.Segment, x, y, scale float32) {
	at := func(q ot.SegmentPoint) (float32, float32) {
		return x + q.X*scale, y - q.Y*scale
	}
	for _, seg := range segments {
		switch seg.Op {
		case ot.SegmentOpMoveTo:
			p.Close()
			p.MoveTo(at(seg.Args[0]))
		case ot.SegmentOpLineTo:
			p.LineTo(at(seg.Args[0]))
		case ot.SegmentOpQuadTo:
			ax, ay := at(seg.Args[0])
			bx, by := at(seg.Args[1])
			p.QuadTo(ax, ay, bx, by)
		case ot.SegmentOpCubeTo:
			ax, ay := at(seg.Args[0])
			bx, by := at(seg.Args[1])
			cx, cy := at(seg.Args[2])
			p.CubeTo(ax, ay, bx, by, cx, cy)
		}
	}
	p.Close()
}

func (c *Canvas) PNG() ([]byte, error) {
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, indexed(c.img, c.inks)); err != nil {
		return nil, fmt.Errorf("encode the PNG: %w", err)
	}
	return out.Bytes(), nil
}
