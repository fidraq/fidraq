package lawh

import (
	"bytes"
	"fmt"
	"sync"
	"unicode"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/shaping"
)

type Font struct {
	font *font.Font
}

func ParseFont(data []byte) (*Font, error) {
	face, err := font.ParseTTF(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parse the font: %w", err)
	}
	return &Font{font: face.Font}, nil
}

func (f *Font) has(r rune) bool {
	_, ok := f.font.Cmap.Lookup(r)
	return ok
}

type Family struct {
	fonts    []*Font
	mu       sync.Mutex
	faces    []*font.Face
	shaper   shaping.HarfbuzzShaper
	outlines map[outlineKey]*font.GlyphOutline
}

type outlineKey struct {
	face  int
	glyph font.GID
}

func NewFamily(fonts ...*Font) *Family {
	faces := make([]*font.Face, len(fonts))
	for i, f := range fonts {
		faces[i] = font.NewFace(f.font)
	}
	return &Family{fonts: fonts, faces: faces, outlines: map[outlineKey]*font.GlyphOutline{}}
}

func (f *Family) pick(r rune) int {
	for i, font := range f.fonts {
		if font.has(r) {
			return i
		}
	}
	return 0
}

func invisible(r rune) bool {
	if r == '\t' || r == '\n' || r == '\r' || unicode.In(r, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
		return true
	}
	return unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r)
}

func (f *Family) Draws(r rune) bool {
	if invisible(r) {
		return true
	}
	for _, font := range f.fonts {
		if font.has(r) {
			return true
		}
	}
	return false
}

func (f *Family) Missing(text string) (rune, bool) {
	for _, r := range text {
		if !f.Draws(r) {
			return r, true
		}
	}
	return 0, false
}

func (f *Family) Drawable(text string) string {
	out := make([]rune, 0, len(text))
	for _, r := range text {
		if f.Draws(r) {
			out = append(out, r)
		}
	}
	return string(out)
}

func (f *Family) outline(face int, gid font.GID) *font.GlyphOutline {
	key := outlineKey{face, gid}
	if o, ok := f.outlines[key]; ok {
		return o
	}
	var o *font.GlyphOutline
	if data, ok := f.faces[face].GlyphData(gid).(font.GlyphOutline); ok && len(data.Segments) > 0 {
		o = &data
	}
	f.outlines[key] = o
	return o
}
