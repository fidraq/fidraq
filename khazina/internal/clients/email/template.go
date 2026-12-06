package email

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"net/url"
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
	magicLinkHTML = htmltemplate.Must(htmltemplate.ParseFS(files, "templates/magic_link.html"))
	magicLinkText = texttemplate.Must(texttemplate.ParseFS(files, "templates/magic_link.txt"))
)

type Template struct {
	Subject string
	HTML    string
	Text    string
}

type Templates interface {
	MagicLink(lang language.Tag, token string, validFor time.Duration) (*Template, error)
}

type magicLinkCopy struct {
	dir      string
	subject  string
	heading  string
	intro    string
	button   string
	expiry   string
	minutes  map[plural.Form]string
	fallback string
	ignore   string
	signOff  string
}

var magicLinkCopies = map[language.Base]magicLinkCopy{
	base(language.English): {
		dir:     "ltr",
		subject: "Your Fidraq sign-in link",
		heading: "Sign in to Fidraq",
		intro:   "Use the button below to sign in. If you don't have an account yet, this creates one.",
		button:  "Sign in",
		expiry:  "The link works once and expires in %s. Asking for a new link cancels this one.",
		minutes: map[plural.Form]string{
			plural.One:   "1 minute",
			plural.Other: "{n} minutes",
		},
		fallback: "If the button doesn't work, open this link:",
		ignore:   "If you didn't ask to sign in, you can ignore this email.",
		signOff:  "The Fidraq team",
	},
	base(language.Arabic): {
		dir:     "rtl",
		subject: "رابط تسجيل الدخول إلى Fidraq",
		heading: "تسجيل الدخول إلى Fidraq",
		intro:   "استخدم الزر أدناه لتسجيل الدخول. إن لم يكن لديك حساب بعد، فسيُنشئ لك حسابًا.",
		button:  "تسجيل الدخول",
		expiry:  "يعمل الرابط مرة واحدة وتنتهي صلاحيته بعد %s. طلب رابط جديد يلغي هذا الرابط.",
		minutes: map[plural.Form]string{
			plural.Zero:  "{n} دقيقة",
			plural.One:   "دقيقة واحدة",
			plural.Two:   "دقيقتين",
			plural.Few:   "{n} دقائق",
			plural.Many:  "{n} دقيقة",
			plural.Other: "{n} دقيقة",
		},
		fallback: "إن لم يعمل الزر، فافتح هذا الرابط:",
		ignore:   "إن لم تطلب تسجيل الدخول، فيمكنك تجاهل هذه الرسالة.",
		signOff:  "فريق Fidraq",
	},
}

type magicLinkPage struct {
	Lang     string
	Dir      string
	Align    string
	Subject  string
	Heading  string
	Intro    string
	Button   string
	Link     string
	Expiry   string
	Fallback string
	Ignore   string
	SignOff  string
}

type templates struct {
	dashboardURL string
}

func NewTemplates(dashboardURL string) Templates {
	return &templates{dashboardURL: dashboardURL}
}

func (t *templates) MagicLink(lang language.Tag, token string, validFor time.Duration) (*Template, error) {
	tag := language.English
	words := magicLinkCopies[base(tag)]
	if w, ok := magicLinkCopies[base(lang)]; ok {
		tag, words = lang, w
	}
	link, err := url.Parse(t.dashboardURL)
	if err != nil {
		return nil, fmt.Errorf("parse dashboard url: %w", err)
	}
	link = link.JoinPath("magic-link")
	link.RawQuery = url.Values{"token": {token}}.Encode()

	align := "left"
	if words.dir == "rtl" {
		align = "right"
	}
	page := magicLinkPage{
		Lang:     base(tag).String(),
		Dir:      words.dir,
		Align:    align,
		Subject:  words.subject,
		Heading:  words.heading,
		Intro:    words.intro,
		Button:   words.button,
		Link:     link.String(),
		Expiry:   fmt.Sprintf(words.expiry, words.inMinutes(tag, int(validFor.Minutes()))),
		Fallback: words.fallback,
		Ignore:   words.ignore,
		SignOff:  words.signOff,
	}
	var html, text bytes.Buffer
	if err := magicLinkHTML.Execute(&html, page); err != nil {
		return nil, fmt.Errorf("render magic link email: %w", err)
	}
	if err := magicLinkText.Execute(&text, page); err != nil {
		return nil, fmt.Errorf("render magic link email text: %w", err)
	}
	return &Template{Subject: words.subject, HTML: html.String(), Text: text.String()}, nil
}

func (c magicLinkCopy) inMinutes(tag language.Tag, n int) string {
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
