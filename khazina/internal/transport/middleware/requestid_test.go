package middleware

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
)

func requestIDRouter(t *testing.T, more ...func(http.Handler) http.Handler) (*chi.Mux, *bytes.Buffer) {
	var logs bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logs)
	t.Cleanup(func() { log.Logger = previous })
	r := chi.NewRouter()
	r.Use(RequestID, ZeroLogger)
	r.Use(more...)
	r.Get("/things", func(w http.ResponseWriter, r *http.Request) {
		log.Ctx(r.Context()).Info().Msg("inside")
	})
	return r, &logs
}

func accessLines(t *testing.T, logs *bytes.Buffer) []map[string]any {
	var lines []map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var line map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &line))
		lines = append(lines, line)
	}
	return lines
}

func TestEveryResponseCarriesOurOwnRequestIDAndEveryLogLineOfItToo(t *testing.T) {
	r, logs := requestIDRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/things", nil)
	req.Header.Set("X-Request-Id", "req_0000000000000000000000")
	res := httptest.NewRecorder()

	r.ServeHTTP(res, req)

	id := res.Header().Get("Request-Id")
	require.Regexp(t, `^req_[0-9A-Za-z]{22}$`, id)
	require.NotEqual(t, "req_0000000000000000000000", id, "a caller cannot choose our request id")
	lines := accessLines(t, logs)
	require.Len(t, lines, 2)
	for _, line := range lines {
		require.Equal(t, id, line["req_id"])
		require.Equal(t, "req_0000000000000000000000", line["client_request_id"])
	}

	again := httptest.NewRecorder()
	r.ServeHTTP(again, httptest.NewRequest(http.MethodGet, "/things", nil))
	require.NotEqual(t, id, again.Header().Get("Request-Id"))
}

func TestAClientRequestIDIsLoggedOnlyWhenItIsShortAndPlain(t *testing.T) {
	cases := map[string][]string{
		"too long":       {strings.Repeat("a", 65)},
		"a space":        {"order 42"},
		"a quote":        {`order"42`},
		"two headers":    {"order-1", "order-2"},
		"an empty value": {""},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			r, logs := requestIDRouter(t)
			req := httptest.NewRequest(http.MethodGet, "/things", nil)
			for _, v := range values {
				req.Header.Add("X-Request-Id", v)
			}
			r.ServeHTTP(httptest.NewRecorder(), req)
			for _, line := range accessLines(t, logs) {
				require.NotContains(t, line, "client_request_id")
			}
		})
	}

	r, logs := requestIDRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/things", nil)
	req.Header.Set("X-Request-Id", strings.Repeat("a", 64))
	r.ServeHTTP(httptest.NewRecorder(), req)
	require.Equal(t, strings.Repeat("a", 64), accessLines(t, logs)[0]["client_request_id"])
}
