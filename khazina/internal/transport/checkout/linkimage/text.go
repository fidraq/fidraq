package linkimage

import (
	"bytes"
	"embed"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

//go:embed fonts/*.woff
var fontFiles embed.FS

type family struct {
	latin  *font.Face
	arabic *font.Face
}

func (f family) ResolveFace(r rune) *font.Face {
	if unicode.Is(unicode.Arabic, r) {
		return f.arabic
	}
	if _, ok := f.latin.NominalGlyph(r); ok {
		return f.latin
	}
	if _, ok := f.arabic.NominalGlyph(r); ok {
		return f.arabic
	}
	return f.latin
}

func loadFamily(weight string) (family, error) {
	latin, err := loadFace("plex-arabic-latin-" + weight + ".woff")
	if err != nil {
		return family{}, err
	}
	arabic, err := loadFace("plex-arabic-arabic-" + weight + ".woff")
	if err != nil {
		return family{}, err
	}
	return family{latin: latin, arabic: arabic}, nil
}

func loadFace(name string) (*font.Face, error) {
	b, err := fontFiles.ReadFile("fonts/" + name)
	if err != nil {
		return nil, fmt.Errorf("read the font %s: %w", name, err)
	}
	face, err := font.ParseTTF(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("parse the font %s: %w", name, err)
	}
	return face, nil
}

type setter struct {
	shaper  shaping.HarfbuzzShaper
	seg     shaping.Segmenter
	wrapper shaping.LineWrapper
	dir     di.Direction
	lang    language.Language
}

type block struct {
	lines []shaping.Line
	size  float32
}

func px(v fixed.Int26_6) float32 {
	return float32(v) / 64
}

func (s *setter) runs(text string, fam family, size float32) []shaping.Output {
	runes := []rune(text)
	in := shaping.Input{Text: runes, RunStart: 0, RunEnd: len(runes), Direction: s.dir, Size: fixed.Int26_6(size * 64), Language: s.lang}
	var out []shaping.Output
	for _, part := range s.seg.Split(in, fam) {
		out = append(out, s.shaper.Shape(part))
	}
	return out
}

func (f family) draws(r rune) bool {
	if unicode.IsSpace(r) || unicode.Is(unicode.Bidi_Control, r) {
		return true
	}
	if _, ok := f.latin.NominalGlyph(r); ok {
		return true
	}
	_, ok := f.arabic.NominalGlyph(r)
	return ok
}

func (f family) drawable(text string) string {
	return strings.Map(func(r rune) rune {
		if f.draws(r) {
			return r
		}
		return -1
	}, text)
}

func (s *setter) set(text string, fam family, size, width float32, maxLines int) block {
	var paragraphs []string
	for _, p := range strings.Split(fam.drawable(text), "\n") {
		if p = strings.TrimSpace(p); p != "" {
			paragraphs = append(paragraphs, p)
		}
	}
	var kept []shaping.Line
	for i, p := range paragraphs {
		left := 0
		if maxLines > 0 {
			left = maxLines - len(kept)
			if left <= 0 {
				break
			}
		}
		kept = append(kept, s.paragraph(p, fam, size, width, left, i < len(paragraphs)-1)...)
	}
	return block{lines: kept, size: size}
}

func (s *setter) paragraph(text string, fam family, size, width float32, maxLines int, continues bool) []shaping.Line {
	runes := []rune(text)
	cfg := shaping.WrapConfig{Direction: s.dir, TruncateAfterLines: maxLines, TextContinues: continues && maxLines > 0}
	if maxLines > 0 {
		ellipsis := s.runs("…", fam, size)
		if len(ellipsis) == 1 {
			cfg.Truncator = ellipsis[0]
		}
	}
	lines, _ := s.wrapper.WrapParagraphF(cfg, fixed.Int26_6(width*64), runes, shaping.NewSliceIterator(s.runs(text, fam, size)))
	kept := make([]shaping.Line, 0, len(lines))
	for _, line := range lines {
		runs := make(shaping.Line, len(line))
		for i, run := range line {
			run.Glyphs = slices.Clone(run.Glyphs)
			runs[i] = run
		}
		trimTrailingSpace(runs, runes)
		slices.SortFunc(runs, func(a, b shaping.Output) int { return int(a.VisualIndex - b.VisualIndex) })
		kept = append(kept, runs)
	}
	return kept
}

func trimTrailingSpace(line shaping.Line, runes []rune) {
	end := 0
	for _, run := range line {
		end = max(end, run.Runes.Offset+run.Runes.Count)
	}
	start := end
	for start > 0 && unicode.IsSpace(runes[start-1]) {
		start--
	}
	if start == end {
		return
	}
	for i := range line {
		run := &line[i]
		kept := run.Glyphs[:0]
		for _, g := range run.Glyphs {
			if g.TextIndex() >= start && g.TextIndex() < end {
				run.Advance -= g.Advance
				continue
			}
			kept = append(kept, g)
		}
		run.Glyphs = kept
	}
}

func lineWidth(line shaping.Line) float32 {
	var w fixed.Int26_6
	for _, run := range line {
		w += run.Advance
	}
	return px(w)
}

func (b block) width() float32 {
	var w float32
	for _, line := range b.lines {
		w = max(w, lineWidth(line))
	}
	return w
}

func drawLine(z *shape, line shaping.Line, x, baseline float32) {
	pen := x
	for _, run := range line {
		scale := px(run.Size) / float32(run.Face.Upem())
		for _, g := range run.Glyphs {
			outline, ok := run.Face.GlyphData(g.GlyphID).(font.GlyphOutline)
			if ok {
				gx := pen + px(g.XOffset)
				gy := baseline - px(g.YOffset)
				trace(z, outline, gx, gy, scale)
			}
			pen += px(g.Advance)
		}
	}
}

func trace(z *shape, outline font.GlyphOutline, x, y, scale float32) {
	at := func(p ot.SegmentPoint) (float32, float32) {
		return x + p.X*scale, y - p.Y*scale
	}
	for _, seg := range outline.Segments {
		switch seg.Op {
		case ot.SegmentOpMoveTo:
			z.MoveTo(at(seg.Args[0]))
		case ot.SegmentOpLineTo:
			z.LineTo(at(seg.Args[0]))
		case ot.SegmentOpQuadTo:
			ax, ay := at(seg.Args[0])
			bx, by := at(seg.Args[1])
			z.QuadTo(ax, ay, bx, by)
		case ot.SegmentOpCubeTo:
			ax, ay := at(seg.Args[0])
			bx, by := at(seg.Args[1])
			cx, cy := at(seg.Args[2])
			z.CubeTo(ax, ay, bx, by, cx, cy)
		}
	}
	z.ClosePath()
}
