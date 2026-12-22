package email

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func TestTheSignInCodeEmailIsInTheCallersLanguage(t *testing.T) {
	en, err := NewTemplates().SignInCode(language.English, "042917", 10*time.Minute)
	require.NoError(t, err)
	require.Equal(t, "Your Fidraq code is 042917", en.Subject)
	require.Contains(t, en.HTML, `<html lang="en" dir="ltr">`)
	require.Contains(t, en.HTML, ">042917</p>")
	require.Contains(t, en.Text, "042917")
	require.Contains(t, en.Text, "expires in 10 minutes")

	ar, err := NewTemplates().SignInCode(language.Arabic, "042917", 10*time.Minute)
	require.NoError(t, err)
	require.Equal(t, "رمز الدخول إلى فِضْرَق: 042917", ar.Subject)
	require.Contains(t, ar.HTML, `<html lang="ar" dir="rtl">`)
	require.Contains(t, ar.HTML, "text-align:right")
	require.Contains(t, ar.Text, "تنتهي صلاحيته بعد 10 دقائق.")
}

func TestTheSignInCodeEmailSaysTheLifetimeWithTheRightPlural(t *testing.T) {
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
		{language.Arabic, 11, "بعد 11 دقيقة."},
		{language.Arabic, 100, "بعد 100 دقيقة."},
	}
	for _, c := range cases {
		email, err := NewTemplates().SignInCode(c.lang, "123456", time.Duration(c.minutes)*time.Minute)
		require.NoError(t, err)
		require.Contains(t, email.Text, c.want, "%s, %d minutes", c.lang, c.minutes)
		require.NotContains(t, email.Text, "{n}")
		require.NotContains(t, email.Text, "%!")
	}
}

func TestTheSignInCodeEmailFallsBackToEnglish(t *testing.T) {
	email, err := NewTemplates().SignInCode(language.French, "123456", 10*time.Minute)
	require.NoError(t, err)
	require.Contains(t, email.HTML, `<html lang="en" dir="ltr">`)
	require.Equal(t, "Your Fidraq code is 123456", email.Subject)
}
