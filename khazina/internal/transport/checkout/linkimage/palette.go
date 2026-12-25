package linkimage

import (
	"cmp"
	"image"
	"image/color"
	"slices"
)

const paletteSize = 256

func indexed(img *image.RGBA, inks []color.RGBA) *image.Paletted {
	counts := map[color.RGBA]int{}
	for i := 0; i < len(img.Pix); i += 4 {
		counts[color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], 0xff}]++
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
		out.Pix[j] = index[color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], 0xff}]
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
