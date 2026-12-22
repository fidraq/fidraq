package pages

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

func TestEveryBrandWeShowHasItsMark(t *testing.T) {
	require.Len(t, Brands(brandOrder), len(brandOrder))
}

func TestNoMarkIsLeftOver(t *testing.T) {
	files, err := fs.Glob(brandFiles, "brands/*.svg")
	require.NoError(t, err)
	for _, f := range files {
		id := gateway.CardBrand(strings.TrimSuffix(strings.TrimPrefix(f, "brands/"), ".svg"))
		require.Contains(t, brandOrder, id, "%s is not shown for any brand", f)
	}
}

func TestOnlyTheBrandsTheGatewayTakesAreShown(t *testing.T) {
	got := Brands([]gateway.CardBrand{gateway.BrandMastercard, gateway.BrandVisa, gateway.BrandUATP, "some new card"})

	ids := []string{}
	for _, b := range got {
		ids = append(ids, b.ID)
	}
	require.Equal(t, []string{"visa", "mastercard"}, ids)
}

var unsafeInMark = regexp.MustCompile(`(?i)\sstyle=|<script|<style|\son[a-z]+=|href=|<foreignObject`)

func TestEveryMarkIsSafeToInlineUnderThePagePolicy(t *testing.T) {
	files, err := fs.Glob(brandFiles, "brands/*.svg")
	require.NoError(t, err)
	for _, f := range files {
		raw, err := brandFiles.ReadFile(f)
		require.NoError(t, err)
		require.Empty(t, unsafeInMark.FindString(string(raw)), "%s is inlined into the page, so it must not carry inline styles, scripts, handlers or links", f)
	}
}
