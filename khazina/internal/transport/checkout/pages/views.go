package pages

import (
	"fmt"
	"strconv"

	"github.com/a-h/templ"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/pkg/brand"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/linkimage"
)

var (
	shareWidth  = strconv.Itoa(linkimage.Width)
	shareHeight = strconv.Itoa(linkimage.Height)
	iconBox     = fmt.Sprintf("0 0 %d %d", brand.IconGrid, brand.IconGrid)
)

type Screen string

const (
	ScreenPay             Screen = "pay"
	ScreenPaid            Screen = "paid"
	ScreenSessionExpired  Screen = "session_expired"
	ScreenSessionCanceled Screen = "session_canceled"
	ScreenUnavailable     Screen = "unavailable"
	ScreenLinkUnavailable Screen = "link_unavailable"
	ScreenExhausted       Screen = "exhausted"
	ScreenFailed          Screen = "failed"
)

type Look struct {
	Tone  linkimage.Tone
	Icon  brand.Icon
	Title string
	Body  string
	Share string
}

var looks = map[Screen]Look{
	ScreenPay:             {Tone: linkimage.Open, Share: "share_title"},
	ScreenPaid:            {Tone: linkimage.Paid, Icon: brand.IconCheck, Title: "paid_title", Body: "paid_body", Share: "share_title_paid"},
	ScreenSessionExpired:  {Tone: linkimage.Final, Icon: brand.IconHourglass, Title: "session_expired_title", Body: "session_expired_body", Share: "share_title_session_expired"},
	ScreenSessionCanceled: {Tone: linkimage.Final, Icon: brand.IconX, Title: "session_canceled_title", Body: "session_canceled_body", Share: "share_title_session_canceled"},
	ScreenUnavailable:     {Tone: linkimage.Unavailable, Icon: brand.IconProhibit, Title: "unavailable_title", Body: "unavailable_body", Share: "share_title_unavailable"},
	ScreenLinkUnavailable: {Tone: linkimage.Final, Icon: brand.IconLinkBreak, Title: "link_unavailable_title", Body: "link_unavailable_body", Share: "share_title_link_unavailable"},
	ScreenExhausted:       {Tone: linkimage.Final, Icon: brand.IconProhibit, Title: "exhausted_title", Body: "exhausted_body"},
	ScreenFailed:          {Tone: linkimage.Unavailable, Icon: brand.IconExclamation, Title: "failed_title"},
}

func (s Screen) Look() Look {
	return looks[s]
}

func (a Assets) ArabicFonts() []string {
	var out []string
	for _, name := range []string{"plex-arabic-400.woff2", "plex-arabic-600.woff2"} {
		if path, ok := a.Fonts[name]; ok {
			out = append(out, path)
		}
	}
	return out
}

type head struct {
	Title   string
	Style   string
	Scripts []string
	Fonts   []string
	Share   *Share
}

type Assets struct {
	Style     string
	CardStyle string
	Fidraq    string
	Types     string
	Hosted    string
	Element   string
	Challenge string
	Return    string
	Preview   string
	Refused   string
	Phone     string
	Phones    string
	Flags     string
	Fonts     map[string]string
}

type Field struct {
	Value  string
	Locked bool
	Ask    string
}

func (f Field) Shown() bool {
	return f.Locked || (f.Ask != "" && f.Ask != "off")
}

func (f Field) Required() bool {
	return f.Ask == "required"
}

func (f Field) Optional() bool {
	return !f.Locked && !f.Required()
}

type Customer struct {
	Name    Field
	Phone   Field
	Email   Field
	Country PhoneCountry
}

type PhoneCountry struct {
	Region string
	Dial   string
}

func (c Customer) Asked() []string {
	var out []string
	for _, f := range []struct {
		name  string
		field Field
	}{{"email", c.Email}, {"phone", c.Phone}, {"name", c.Name}} {
		if f.field.Shown() && !f.field.Locked {
			out = append(out, f.name)
		}
	}
	return out
}

type Share struct {
	Site        string
	Title       string
	Description string
	Locale      string
	Image       string
}

func shareOf(c Copy, s Summary, screen Screen) *Share {
	if s.Preview || s.Merchant == "" {
		return nil
	}
	look := screen.Look()
	about := map[string]string{"amount": s.Amount, "merchant": s.Merchant}
	title := c.F(look.Share, about)
	if s.TestMode {
		title = c.F("share_title_test", map[string]string{"title": title})
	}
	description := s.Description
	switch {
	case look.Tone == linkimage.Unavailable, look.Tone == linkimage.Final:
		description = c.F(look.Body, about)
	case description != "":
	case look.Tone == linkimage.Paid:
		description = c.F(look.Body, about)
	default:
		description = c.T("share_description")
	}
	return &Share{Site: s.Merchant, Title: title, Description: description, Locale: c.T("share_locale"), Image: s.ShareImage}
}

type Summary struct {
	ShareImage    string
	Merchant      string
	Description   string
	Amount        string
	TestMode      bool
	OtherLanguage string
	Legal         Legal
	Preview       bool
	BackURL       string
}

type Checkout struct {
	Copy     Copy
	Assets   Assets
	Summary  Summary
	Screen   Screen
	Customer Customer
	Embedded bool
	Element  string
	Data     any
	Preview  *Preview
}

type Preview struct {
	Origin        string
	CurrencyNames string
}

type Element struct {
	Device   bool
	Copy     Copy
	Assets   Assets
	Brands   []Brand
	Preload  []string
	Customer Customer
	Data     any
}

type Challenge struct {
	Copy   Copy
	Assets Assets
}

func (c Checkout) shows(s Screen) bool {
	return c.Screen == s
}

type Link struct {
	Copy    Copy
	Assets  Assets
	Summary Summary
	Screen  Screen
}

type Return struct {
	Copy      Copy
	Assets    Assets
	Target    string
	SessionID string
	AttemptID string
}

type Message struct {
	Copy     Copy
	Assets   Assets
	Title    string
	Body     string
	Refused  string
	NotFound bool
	Legal    Legal
}

func direction(kind string) string {
	if kind == "tel" || kind == "email" {
		return "ltr"
	}
	return "auto"
}

const deviceTheme = "device"

func payTemplate(c Copy, s Summary) templ.Attributes {
	if !s.Preview {
		return nil
	}
	return templ.Attributes{"data-template": c.T("pay")}
}

func (c Checkout) summary() Summary {
	s := c.Summary
	s.Preview = c.Preview != nil
	return s
}

func (c Checkout) body() templ.Attributes {
	switch {
	case c.Preview != nil:
		return templ.Attributes{"data-theme": deviceTheme, "data-preview-origin": c.Preview.Origin, "data-currency-names": c.Preview.CurrencyNames}
	case c.Embedded:
		return templ.Attributes{"class": "embedded"}
	}
	return templ.Attributes{"data-theme": deviceTheme}
}

func messageBody(refused string) templ.Attributes {
	if refused == "" {
		return templ.Attributes{"class": "lone", "data-theme": deviceTheme}
	}
	return templ.Attributes{"class": "lone", "data-refused": refused}
}

func elementBody(device bool) templ.Attributes {
	if device {
		return templ.Attributes{"class": "element", "data-theme": deviceTheme}
	}
	return templ.Attributes{"class": "element"}
}

type Localized struct {
	En string
	Ar string
}

func (l Localized) In(tag language.Tag) string {
	if base, _ := tag.Base(); base.String() == "ar" && l.Ar != "" {
		return l.Ar
	}
	return l.En
}

type Legal struct {
	Terms   Localized
	Privacy Localized
}

func (l Legal) Shown() bool {
	return l.Terms.En != "" && l.Privacy.En != ""
}
