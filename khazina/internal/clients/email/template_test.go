package email

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func TestTheMagicLinkEmailIsInTheCallersLanguage(t *testing.T) {
	templates := NewTemplates("https://dashboard.fidraq.test/app/")

	en, err := templates.MagicLink(language.English, "tok-1", 15*time.Minute)
	require.NoError(t, err)
	require.Equal(t, "Your Fidraq sign-in link", en.Subject)
	require.Contains(t, en.HTML, `<html lang="en" dir="ltr">`)
	require.Contains(t, en.HTML, `href="https://dashboard.fidraq.test/app/magic-link?token=tok-1"`)
	require.Contains(t, en.Text, "https://dashboard.fidraq.test/app/magic-link?token=tok-1")
	require.Contains(t, en.Text, "expires in 15 minutes")

	ar, err := templates.MagicLink(language.Arabic, "tok-1", 15*time.Minute)
	require.NoError(t, err)
	require.Equal(t, "رابط تسجيل الدخول إلى Fidraq", ar.Subject)
	require.Contains(t, ar.HTML, `<html lang="ar" dir="rtl">`)
	require.Contains(t, ar.HTML, "text-align:right")
	require.Contains(t, ar.Text, "تنتهي صلاحيته بعد 15 دقيقة.")
	require.Contains(t, ar.Text, "https://dashboard.fidraq.test/app/magic-link?token=tok-1")
}

func TestTheMagicLinkEmailSaysTheLifetimeWithTheRightPlural(t *testing.T) {
	templates := NewTemplates("https://dashboard.fidraq.test")
	cases := []struct {
		lang    language.Tag
		minutes int
		want    string
	}{
		{language.English, 1, "expires in 1 minute."},
		{language.English, 30, "expires in 30 minutes."},
		{language.Arabic, 1, "بعد دقيقة واحدة."},
		{language.Arabic, 2, "بعد دقيقتين."},
		{language.Arabic, 3, "بعد 3 دقائق."},
		{language.Arabic, 10, "بعد 10 دقائق."},
		{language.Arabic, 11, "بعد 11 دقيقة."},
		{language.Arabic, 100, "بعد 100 دقيقة."},
	}
	for _, c := range cases {
		email, err := templates.MagicLink(c.lang, "tok", time.Duration(c.minutes)*time.Minute)
		require.NoError(t, err)
		require.Contains(t, email.Text, c.want, "%s, %d minutes", c.lang, c.minutes)
		require.NotContains(t, email.Text, "{n}")
		require.NotContains(t, email.Text, "%!")
	}
}

func TestTheMagicLinkEmailFallsBackToEnglish(t *testing.T) {
	email, err := NewTemplates("https://dashboard.fidraq.test").MagicLink(language.French, "tok", 15*time.Minute)
	require.NoError(t, err)
	require.Contains(t, email.HTML, `<html lang="en" dir="ltr">`)
	require.Equal(t, "Your Fidraq sign-in link", email.Subject)
}

func TestTheMagicLinkCannotBreakOutOfTheEmail(t *testing.T) {
	email, err := NewTemplates("https://dashboard.fidraq.test").MagicLink(language.English, `a&b"<script>`, 15*time.Minute)
	require.NoError(t, err)
	require.NotContains(t, email.HTML, "<script>")
	require.Contains(t, email.HTML, "token=a%26b%22%3Cscript%3E")
	require.Equal(t, 1, strings.Count(email.Text, "token=a%26b%22%3Cscript%3E"))
}
