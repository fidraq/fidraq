package pages

type Screen string

const (
	ScreenPay             Screen = "pay"
	ScreenAttempt         Screen = "attempt"
	ScreenPaid            Screen = "paid"
	ScreenSessionExpired  Screen = "session_expired"
	ScreenSessionCanceled Screen = "session_canceled"
	ScreenUnavailable     Screen = "unavailable"
)

type Assets struct {
	Style    string
	Checkout string
	Return   string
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

type Checkout struct {
	Copy          Copy
	Assets        Assets
	Merchant      string
	Description   string
	Amount        string
	Screen        Screen
	Customer      Customer
	Data          any
	OtherLanguage string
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
	Copy          Copy
	Assets        Assets
	Merchant      string
	Description   string
	Amount        string
	Available     bool
	Form          LinkForm
	Error         string
	Action        string
	OtherLanguage string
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
