package email

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"strconv"
	"strings"
	texttemplate "text/template"
	"time"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
)

//go:embed templates
var files embed.FS

var (
	signInCodeHTML = htmltemplate.Must(htmltemplate.ParseFS(files, "templates/sign_in_code.html"))
	signInCodeText = texttemplate.Must(texttemplate.ParseFS(files, "templates/sign_in_code.txt"))
)

type Template struct {
	Subject string
	HTML    string
	Text    string
}

type Templates interface {
	SignInCode(lang language.Tag, code string, validFor time.Duration) (*Template, error)
	WebhookTurnedOff(n WebhookTurnedOff) (*Template, error)
}

type signInCodeCopy struct {
	dir     string
	subject string
	heading string
	intro   string
	expiry  string
	minutes map[plural.Form]string
	ignore  string
	signOff string
}

var signInCodeCopies = map[language.Base]signInCodeCopy{
	base(language.English): {
		dir:     "ltr",
		subject: "Your Fidraq code is %s",
		heading: "Sign in to Fidraq",
		intro:   "Enter this code on the sign-in page. If you don't have an account yet, this creates one.",
		expiry:  "The code works once, only in the browser that asked for it, and expires in %s. Asking for a new code in the same browser cancels this one.",
		minutes: map[plural.Form]string{
			plural.One:   "1 minute",
			plural.Other: "{n} minutes",
		},
		ignore:  "If you didn't ask to sign in, you can ignore this email. Nobody can sign in without the code.",
		signOff: "The Fidraq team",
	},
	base(language.Arabic): {
		dir:     "rtl",
		subject: "رمز الدخول إلى فِضْرَق: %s",
		heading: "تسجيل الدخول إلى فِضْرَق",
		intro:   "يُدخَل هذا الرمز في صفحة تسجيل الدخول. وإن لم يكن هناك حساب بهذا البريد بعد، فسيُنشأ واحد.",
		expiry:  "يعمل الرمز مرة واحدة، وفي المتصفح الذي طلبه فقط، وتنتهي صلاحيته بعد %s. طلب رمز جديد من المتصفح نفسه يلغي هذا الرمز.",
		minutes: map[plural.Form]string{
			plural.Zero:  "{n} دقيقة",
			plural.One:   "دقيقة واحدة",
			plural.Two:   "دقيقتين",
			plural.Few:   "{n} دقائق",
			plural.Many:  "{n} دقيقة",
			plural.Other: "{n} دقيقة",
		},
		ignore:  "إن لم تطلب تسجيل الدخول، فيمكنك تجاهل هذه الرسالة. لا يمكن لأحد الدخول دون الرمز.",
		signOff: "فريق فِضْرَق",
	},
}

type signInCodePage struct {
	Lang    string
	Dir     string
	Align   string
	Subject string
	Heading string
	Intro   string
	Code    string
	Expiry  string
	Ignore  string
	SignOff string
}

type templates struct{}

func NewTemplates() Templates {
	return templates{}
}

func (templates) SignInCode(lang language.Tag, code string, validFor time.Duration) (*Template, error) {
	tag := language.English
	words := signInCodeCopies[base(tag)]
	if w, ok := signInCodeCopies[base(lang)]; ok {
		tag, words = lang, w
	}
	align := "left"
	if words.dir == "rtl" {
		align = "right"
	}
	subject := fmt.Sprintf(words.subject, code)
	page := signInCodePage{
		Lang:    base(tag).String(),
		Dir:     words.dir,
		Align:   align,
		Subject: subject,
		Heading: words.heading,
		Intro:   words.intro,
		Code:    code,
		Expiry:  fmt.Sprintf(words.expiry, words.inMinutes(tag, int(validFor.Minutes()))),
		Ignore:  words.ignore,
		SignOff: words.signOff,
	}
	var html, text bytes.Buffer
	if err := signInCodeHTML.Execute(&html, page); err != nil {
		return nil, fmt.Errorf("render sign-in code email: %w", err)
	}
	if err := signInCodeText.Execute(&text, page); err != nil {
		return nil, fmt.Errorf("render sign-in code email text: %w", err)
	}
	return &Template{Subject: subject, HTML: html.String(), Text: text.String()}, nil
}

func (c signInCodeCopy) inMinutes(tag language.Tag, n int) string {
	form := plural.Cardinal.MatchPlural(tag, n, 0, 0, 0, 0)
	pattern, ok := c.minutes[form]
	if !ok {
		pattern = c.minutes[plural.Other]
	}
	return strings.ReplaceAll(pattern, "{n}", strconv.Itoa(n))
}

func base(tag language.Tag) language.Base {
	b, _ := tag.Base()
	return b
}
