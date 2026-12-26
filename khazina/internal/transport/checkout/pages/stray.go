package pages

import (
	_ "embed"

	"github.com/a-h/templ"
)

var (
	//go:embed stray/en.svg
	strayEnglish string
	//go:embed stray/ar.svg
	strayArabic string
)

func strayPicture(c Copy) templ.Component {
	if c.Arabic() {
		return templ.Raw(strayArabic)
	}
	return templ.Raw(strayEnglish)
}
