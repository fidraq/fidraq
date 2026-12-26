package lawh

import (
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/go-text/typesetting/bidi"
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/segmenter"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

type Text struct {
	Family   *Family
	Size     float32
	RTLScale float32
	Tracking float32
	RTL      bool
	Lang     string
}

type Line struct {
	glyphs []glyph
	width  float32
}

type glyph struct {
	outline *font.GlyphOutline
	x, y    float32
	scale   float32
}

func (l Line) Width() float32 {
	return l.width
}

func (l Line) Empty() bool {
	return len(l.glyphs) == 0
}

type piece struct {
	start, end int
	face       int
	level      bidi.Level
}

func (t Text) itemize(runes []rune) []piece {
	base := bidi.LeftToRight
	if t.RTL {
		base = bidi.RightToLeft
	}
	var para bidi.Paragraph
	runs := para.Segment(runes, base)
	faces := make([]int, len(runes))
	var seg segmenter.Segmenter
	seg.Init(runes)
	for it := seg.GraphemeIterator(); it.Next(); {
		g := it.Grapheme()
		face := t.Family.pick(g.Text[0])
		for i := range g.Text {
			faces[g.Offset+i] = face
		}
	}
	var pieces []piece
	for i := range runs.NumRuns() {
		run := runs.Run(i)
		for at := run.Start; at < run.End; at++ {
			if last := len(pieces) - 1; last >= 0 && pieces[last].end == at && pieces[last].level == run.Level && pieces[last].face == faces[at] {
				pieces[last].end++
				continue
			}
			pieces = append(pieces, piece{start: at, end: at + 1, face: faces[at], level: run.Level})
		}
	}
	return visual(pieces)
}

func visual(pieces []piece) []piece {
	if len(pieces) == 0 {
		return pieces
	}
	high, lowOdd := bidi.Level(0), bidi.Level(127)
	for _, p := range pieces {
		high = max(high, p.level)
		if p.level%2 == 1 {
			lowOdd = min(lowOdd, p.level)
		}
	}
	for level := high; level >= lowOdd && level > 0; level-- {
		for i := 0; i < len(pieces); {
			if pieces[i].level < level {
				i++
				continue
			}
			j := i
			for j < len(pieces) && pieces[j].level >= level {
				j++
			}
			slices.Reverse(pieces[i:j])
			i = j
		}
	}
	return pieces
}

func scriptOf(runes []rune) language.Script {
	for _, r := range runes {
		if s := language.LookupScript(r); s != language.Common && s != language.Inherited && s != language.Unknown {
			return s
		}
	}
	return language.Latin
}

func (t Text) Line(text string) Line {
	runes := []rune(text)
	pieces := t.itemize(runes)
	f := t.Family
	f.mu.Lock()
	defer f.mu.Unlock()
	var line Line
	x, lastTrack := float32(0), float32(0)
	for _, p := range pieces {
		face := f.faces[p.face]
		upem := float32(face.Upem())
		rtl := p.level%2 == 1
		dir := di.DirectionLTR
		size, track := t.Size, t.Tracking*t.Size
		if rtl {
			dir = di.DirectionRTL
			track = 0
			if t.RTLScale != 0 {
				size *= t.RTLScale
			}
		}
		scale := size / upem
		out := f.shaper.Shape(shaping.Input{
			Text:      runes,
			RunStart:  p.start,
			RunEnd:    p.end,
			Direction: dir,
			Face:      face,
			Size:      fixed.I(int(face.Upem())),
			Script:    scriptOf(runes[p.start:p.end]),
			Language:  language.NewLanguage(t.Lang),
		})
		for _, g := range out.Glyphs {
			line.glyphs = append(line.glyphs, glyph{
				outline: f.outline(p.face, g.GlyphID),
				x:       x + units(g.XOffset)*scale,
				y:       -units(g.YOffset) * scale,
				scale:   scale,
			})
			x += units(g.Advance)*scale + track
			lastTrack = track
		}
	}
	line.width = x - lastTrack
	return line
}

func units(v fixed.Int26_6) float32 {
	return float32(v) / 64
}

func (t Text) wrap(words []string, width float32, split bool) []string {
	var lines []string
	for _, word := range words {
		if last := len(lines) - 1; last >= 0 && t.Line(lines[last]+" "+word).Width() <= width {
			lines[last] += " " + word
			continue
		}
		if split && t.Line(word).Width() > width {
			lines = append(lines, t.split(word, width)...)
			continue
		}
		lines = append(lines, word)
	}
	return lines
}

func graphemes(text string) []string {
	runes := []rune(text)
	var seg segmenter.Segmenter
	seg.Init(runes)
	var out []string
	for it := seg.GraphemeIterator(); it.Next(); {
		out = append(out, string(it.Grapheme().Text))
	}
	return out
}

func (t Text) split(word string, width float32) []string {
	var lines []string
	current := ""
	for _, g := range graphemes(word) {
		if current != "" && t.Line(current+g).Width() > width {
			lines = append(lines, current)
			current = ""
		}
		current += g
	}
	return append(lines, current)
}

func (t Text) lines(texts []string) []Line {
	out := make([]Line, len(texts))
	for i, s := range texts {
		out[i] = t.Line(s)
	}
	return out
}

func (t Text) Wrap(text string, width float32) []Line {
	return t.lines(t.wrap(strings.Fields(text), width, false))
}

func (t Text) Balance(text string, width float32) []Line {
	words := strings.Fields(text)
	lines := t.wrap(words, width, false)
	if len(lines) < 2 {
		return t.lines(lines)
	}
	low, high := width/2, width
	for high-low > 2 {
		middle := (low + high) / 2
		if len(t.wrap(words, middle, false)) > len(lines) {
			low = middle
		} else {
			high = middle
		}
	}
	return t.lines(t.wrap(words, high, false))
}

const ellipsis = "…"

func (t Text) Clamp(text string, width float32, maxLines int) []Line {
	if maxLines <= 0 {
		maxLines = math.MaxInt
	}
	var kept []string
	cut := false
	for paragraph := range strings.SplitSeq(text, "\n") {
		words := strings.FieldsFunc(paragraph, unicode.IsSpace)
		if len(words) == 0 {
			continue
		}
		if len(kept) == maxLines {
			cut = true
			break
		}
		lines := t.wrap(words, width, true)
		if room := maxLines - len(kept); len(lines) > room {
			lines, cut = lines[:room], true
		}
		kept = append(kept, lines...)
	}
	if cut && len(kept) > 0 {
		kept[len(kept)-1] = t.shorten(kept[len(kept)-1], width)
	}
	return t.lines(kept)
}

func (t Text) shorten(line string, width float32) string {
	words := strings.Fields(line)
	for len(words) > 1 && t.Line(strings.Join(words, " ")+ellipsis).Width() > width {
		words = words[:len(words)-1]
	}
	parts := graphemes(strings.Join(words, " "))
	for len(parts) > 0 && t.Line(strings.Join(parts, "")+ellipsis).Width() > width {
		parts = parts[:len(parts)-1]
	}
	return strings.TrimRightFunc(strings.Join(parts, ""), unicode.IsSpace) + ellipsis
}
