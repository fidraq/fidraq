package pages

import (
	"embed"
	"slices"

	"github.com/a-h/templ"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

//go:embed brands/*.svg
var brandFiles embed.FS

var brandOrder = []gateway.CardBrand{
	gateway.BrandVisa,
	gateway.BrandMastercard,
	gateway.BrandAmex,
	gateway.BrandDiscover,
	gateway.BrandJCB,
	gateway.BrandUnionPay,
	gateway.BrandDinersClub,
	gateway.BrandMaestro,
}

type Brand struct {
	ID   string
	Icon templ.Component
}

func Brands(accepted []gateway.CardBrand) []Brand {
	out := []Brand{}
	for _, b := range brandOrder {
		if !slices.Contains(accepted, b) {
			continue
		}
		svg, err := brandFiles.ReadFile("brands/" + string(b) + ".svg")
		if err != nil {
			continue
		}
		out = append(out, Brand{ID: string(b), Icon: templ.Raw(string(svg))})
	}
	return out
}
