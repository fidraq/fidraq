package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/i18n"
)

func TestTheRequestCarriesTheCallersLanguage(t *testing.T) {
	for header, want := range map[string]language.Tag{
		"ar-SA,ar;q=0.9": language.Arabic,
		"de-DE":          language.English,
		"":               language.English,
	} {
		var got language.Tag
		handler := Language(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = i18n.Language(r.Context())
		}))
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("Accept-Language", header)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		require.Equal(t, want, got, header)
		require.Equal(t, want.String(), rec.Header().Get("Content-Language"), header)
		require.Contains(t, rec.Header().Values("Vary"), "Accept-Language", header)
	}
}
