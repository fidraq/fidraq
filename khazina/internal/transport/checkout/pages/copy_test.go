package pages

import (
	"context"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

const failurePrefix = "failure_"

var (
	codeSources = []string{"assets/element.js", "assets/hosted.js", "../page.go"}
	scriptTexts = regexp.MustCompile(`\bt\(\s*"([a-z_]+)"`)
)

type usage struct {
	mu   sync.Mutex
	used map[string]bool
}

func strictCatalog(t *testing.T) (Catalog, *usage) {
	t.Helper()
	u := &usage{used: map[string]bool{}}
	c, err := LoadCatalog(func(lang language.Tag, key string, found bool) {
		if !found {
			t.Errorf("a %s page asked for the text %q, which its copy does not have", lang, key)
		}
		u.mu.Lock()
		u.used[key] = true
		u.mu.Unlock()
	})
	require.NoError(t, err)
	return c, u
}

func catalog(t *testing.T) Catalog {
	t.Helper()
	c, _ := strictCatalog(t)
	return c
}

func code(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	for _, name := range codeSources {
		raw, err := os.ReadFile(name)
		require.NoError(t, err)
		all.Write(raw)
	}
	return all.String()
}

func sorted(keys []string) []string {
	sort.Strings(keys)
	return keys
}

func everyPage(c Copy) []templ.Component {
	customer := Customer{Name: Field{Value: "Faisal", Locked: true}}
	summary := Summary{Merchant: "Gym", Amount: "5.000 BHD", Description: "Gym month", TestMode: true, OtherLanguage: "?lang=ar", Legal: Legal{Terms: Localized{En: "https://shop.example/terms", Ar: "https://shop.example/ar/terms"}, Privacy: Localized{En: "https://shop.example/privacy"}}}
	out := []templ.Component{
		ReturnPage(Return{Copy: c, Target: "/c/cs_x?attempt=att_x", AttemptID: "att_x"}),
		MessagePage(Message{Copy: c, Title: "title", Body: "body"}),
	}
	for _, screen := range []Screen{ScreenPay, ScreenPaid, ScreenSessionExpired, ScreenSessionCanceled, ScreenUnavailable} {
		for _, embedded := range []bool{false, true} {
			out = append(out, CheckoutPage(Checkout{Copy: c, Summary: summary, Screen: screen, Embedded: embedded, Data: map[string]any{}}))
		}
	}
	back := summary
	back.BackURL = "https://shop.example/orders/1042"
	out = append(out, CheckoutPage(Checkout{Copy: c, Summary: back, Screen: ScreenPay, Data: map[string]any{}}))
	asked := Customer{Name: Field{Ask: "required"}, Email: Field{Ask: "optional"}, Phone: Field{Ask: "required"}, Country: PhoneCountry{Region: "BH", Dial: "973"}}
	for _, shown := range []Customer{customer, asked} {
		out = append(out, ElementPage(Element{Copy: c, Brands: Brands(brandOrder), Customer: shown, Data: map[string]any{}}))
	}
	out = append(out, ChallengePage(Challenge{Copy: c}))
	for _, available := range []bool{true, false} {
		out = append(out, LinkPage(Link{Copy: c, Summary: summary, Available: available, Error: "error", Action: "/l/plink_x"}))
	}
	out = append(out, LinkPage(Link{Copy: c, Summary: Summary{Preview: true}, PreviewOrigin: "https://dashboard.fidraq.test"}))
	plain := summary
	plain.Description = ""
	out = append(out, CheckoutPage(Checkout{Copy: c, Summary: plain, Screen: ScreenPay, Data: map[string]any{}}))
	return out
}

func renderEveryPage(t *testing.T, c Catalog) {
	t.Helper()
	for _, tag := range i18n.Supported {
		for _, page := range everyPage(c.For(tag)) {
			require.NoError(t, page.Render(context.Background(), io.Discard))
		}
	}
}

func TestBothLanguagesSayTheSameThings(t *testing.T) {
	c := catalog(t)
	en, ar := c[language.English], c[language.Arabic]

	require.Equal(t, sorted(en.Keys()), sorted(ar.Keys()))
	for _, key := range en.Keys() {
		require.ElementsMatch(t, en.Placeholders(key), ar.Placeholders(key), key)
		require.NotEmpty(t, ar.T(key), key)
	}
}

func TestEveryFailureHasWordsForTheCustomer(t *testing.T) {
	for tag, texts := range catalog(t) {
		for _, code := range gateway.FailureCodes() {
			require.True(t, texts.Has(failurePrefix+string(code)), "%s has no text for %s", tag, code)
		}
	}
	require.Contains(t, code(t), "t(`"+failurePrefix+"${", "the script shows the failure's own text")
}

func TestEveryPageFindsEveryTextItAsksFor(t *testing.T) {
	c, _ := strictCatalog(t)
	renderEveryPage(t, c)
}

func TestTheScriptAsksOnlyForTextsThatExist(t *testing.T) {
	en := catalog(t)[language.English]
	for _, m := range scriptTexts.FindAllStringSubmatch(code(t), -1) {
		require.True(t, en.Has(m[1]), "the script asks for %q, which the copy does not have", m[1])
	}
}

func TestNoTextIsLeftOver(t *testing.T) {
	c, u := strictCatalog(t)
	renderEveryPage(t, c)
	source := code(t)

	for _, key := range c[language.English].Keys() {
		if u.used[key] || strings.HasPrefix(key, failurePrefix) || strings.Contains(source, `"`+key+`"`) {
			continue
		}
		t.Errorf("the copy has %q but no page or script uses it", key)
	}
}

func TestValuesInASentenceKeepTheirOwnDirection(t *testing.T) {
	ar := catalog(t)[language.Arabic]

	got := ar.F("pay", map[string]string{"amount": "5.000 BHD"})

	require.Equal(t, "ادفع \u20685.000 BHD\u2069", got, "a Latin amount inside Arabic is isolated, so it never reads as BHD 5.000")
}

var (
	textTables = regexp.MustCompile(`const (?:ERROR_TEXT|NEEDED) = \{([^}]*)\}`)
	quotedKey  = regexp.MustCompile(`"([a-z_]+)"`)
)

func TestEachScriptGetsEveryTextItAsksForAndNoMore(t *testing.T) {
	en := catalog(t)[language.English]
	for script, words := range map[string]Words{"assets/element.js": ElementTexts, "assets/hosted.js": HostedTexts} {
		raw, err := os.ReadFile(script)
		require.NoError(t, err)
		asked := map[string]bool{}
		for _, m := range scriptTexts.FindAllStringSubmatch(string(raw), -1) {
			asked[m[1]] = true
		}
		for _, table := range textTables.FindAllStringSubmatch(string(raw), -1) {
			for _, m := range quotedKey.FindAllStringSubmatch(table[1], -1) {
				if en.Has(m[1]) {
					asked[m[1]] = true
				}
			}
		}
		sent := en.Texts(words)
		for key := range asked {
			require.Contains(t, sent, key, "%s asks for %q but its page does not send it", script, key)
		}
		for _, key := range words.Keys {
			require.True(t, asked[key] || strings.Contains(string(raw), `"`+key+`"`), "%s is sent %q but never shows it", script, key)
		}
	}
	require.Len(t, en.Texts(ElementTexts), len(ElementTexts.Keys)+len(gateway.FailureCodes()), "the card frame gets one text per gateway failure")
}
