package pages

import "github.com/a-h/templ"

type Screen string

const (
	ScreenPay             Screen = "pay"
	ScreenPaid            Screen = "paid"
	ScreenSessionExpired  Screen = "session_expired"
	ScreenSessionCanceled Screen = "session_canceled"
	ScreenUnavailable     Screen = "unavailable"
)

type Assets struct {
	Style     string
	Fidraq    string
	Types     string
	Hosted    string
	Element   string
	Challenge string
	Return    string
	Preview   string
}

type Field struct {
	Value  string
	Locked bool
}

type Customer struct {
	Name  Field
	Phone Field
	Email Field
}

type Summary struct {
	Merchant      string
	Description   string
	Amount        string
	TestMode      bool
	OtherLanguage string
	Preview       bool
	BackURL       string
}

type Checkout struct {
	Copy     Copy
	Assets   Assets
	Summary  Summary
	Screen   Screen
	Customer Customer
	Brands   []Brand
	Embedded bool
	Data     any
}

type Element struct {
	Copy   Copy
	Assets Assets
	Brands []Brand
	Data   any
}

type Challenge struct {
	Copy   Copy
	Assets Assets
}

func (c Checkout) shows(s Screen) bool {
	return c.Screen == s
}

type LinkForm struct {
	Name  string
	Phone string
	Email string
}

type Link struct {
	Copy      Copy
	Assets    Assets
	Summary   Summary
	Available bool
	Form      LinkForm
	Error     string
	Action    string

	PreviewOrigin string
}

type Return struct {
	Copy      Copy
	Assets    Assets
	Target    string
	SessionID string
	AttemptID string
}

type Message struct {
	Copy   Copy
	Assets Assets
	Title  string
	Body   string
}

func direction(kind string) string {
	if kind == "tel" || kind == "email" {
		return "ltr"
	}
	return "auto"
}

func linkBody(previewOrigin string) templ.Attributes {
	if previewOrigin == "" {
		return nil
	}
	return templ.Attributes{"data-preview-origin": previewOrigin}
}

func bodyClass(embedded bool) templ.Attributes {
	if embedded {
		return templ.Attributes{"class": "embedded"}
	}
	return nil
}
