package lawh

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"slices"
)

const paletteSize = 256

func indexed(img *image.RGBA, inks []color.RGBA) *image.Paletted {
	counts := map[color.RGBA]int{}
	for i := 0; i < len(img.Pix); i += 4 {
		counts[color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]}]++
	}
	colours := make([]color.RGBA, 0, len(counts))
	for c := range counts {
		colours = append(colours, c)
	}
	slices.SortFunc(colours, func(a, b color.RGBA) int {
		if n := cmp.Compare(counts[b], counts[a]); n != 0 {
			return n
		}
		return cmp.Compare(uint32(a.R)<<16|uint32(a.G)<<8|uint32(a.B), uint32(b.R)<<16|uint32(b.G)<<8|uint32(b.B))
	})
	var kept []color.RGBA
	index := make(map[color.RGBA]uint8, len(colours))
	keep := func(c color.RGBA) {
		if _, ok := index[c]; ok || len(kept) == paletteSize {
			return
		}
		index[c] = uint8(len(kept))
		kept = append(kept, c)
	}
	for _, ink := range inks {
		keep(ink)
	}
	if len(colours) > paletteSize && len(kept) > 1 {
		for _, c := range ramps(kept, paletteSize/2) {
			keep(c)
		}
	}
	for _, c := range colours {
		keep(c)
	}
	for _, c := range colours {
		if _, ok := index[c]; !ok {
			index[c] = nearest(kept, c)
		}
	}
	palette := make(color.Palette, len(kept))
	for i, c := range kept {
		palette[i] = c
	}
	out := image.NewPaletted(img.Bounds(), palette)
	for i, j := 0, 0; i < len(img.Pix); i, j = i+4, j+1 {
		out.Pix[j] = index[color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]}]
	}
	return out
}

func ramps(inks []color.RGBA, room int) []color.RGBA {
	background, others := inks[0], inks[1:]
	steps := room / len(others)
	var out []color.RGBA
	for step := 1; step <= steps; step++ {
		alpha := float64(step) / float64(steps+1)
		for _, ink := range others {
			mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*alpha + float64(b)*(1-alpha))) }
			out = append(out, color.RGBA{mix(ink.R, background.R), mix(ink.G, background.G), mix(ink.B, background.B), mix(ink.A, background.A)})
		}
	}
	return out
}

func nearest(palette []color.RGBA, c color.RGBA) uint8 {
	best, bestDistance := 0, -1
	for i, p := range palette {
		dr, dg, db := int(p.R)-int(c.R), int(p.G)-int(c.G), int(p.B)-int(c.B)
		if d := dr*dr + dg*dg + db*db; bestDistance < 0 || d < bestDistance {
			best, bestDistance = i, d
		}
	}
	return uint8(best)
}
