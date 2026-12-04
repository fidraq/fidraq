package payments_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/store"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

type recorderWorld struct {
	db      testutil.TestDB
	q       *store.Queries
	tags    gateway.Tags
	intent  store.PaymentIntent
	hits    *atomic.Int32
	server  *httptest.Server
	handler http.HandlerFunc
}

func newRecorderWorld(t *testing.T) *recorderWorld {
	db := testutil.SetupIsolatedDB(t)
	s := seed.New(t, db.Pool)
	account := s.Account()
	gw := s.Gateway(account.ID, store.EnvironmentSandbox)
	intent := s.PaymentIntent(account.ID, store.EnvironmentSandbox)
	attempt := s.Attempt(intent, gw.ID)

	w := &recorderWorld{
		db:     db,
		q:      store.New(db.Pool),
		intent: intent,
		hits:   &atomic.Int32{},
		tags: gateway.Tags{
			AccountID:   account.ID,
			Environment: gateway.EnvironmentSandbox,
			GatewayID:   gw.ID,
			IntentID:    &intent.ID,
			AttemptID:   &attempt.ID,
		},
	}
	w.handler = func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		rw.Header().Set("X-Gateway-Trace", "trace-123")
		_, _ = rw.Write([]byte(`{"result":"SUCCESS"}`))
	}
	w.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.hits.Add(1)
		w.handler(rw, r)
	}))
	t.Cleanup(w.server.Close)
	return w
}

func (w *recorderWorld) client(redaction gateway.Redaction) *http.Client {
	return gateway.NewHTTPClient(payments.NewRequestLog(w.q), redaction, 5*time.Second, http.DefaultTransport)
}

type answer struct {
	status int
	body   string
}

func (w *recorderWorld) send(t *testing.T, c *http.Client, url, body string) (answer, error) {
	t.Helper()
	return w.do(t, c, w.tags, http.MethodPut, url, strings.NewReader(body))
}

func (w *recorderWorld) do(t *testing.T, c *http.Client, tags gateway.Tags, method, url string, body io.Reader) (answer, error) {
	t.Helper()
	ctx := gateway.WithTags(context.Background(), tags)
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	require.NoError(t, err)
	req.SetBasicAuth("merchant.TEST", "api-password")
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.Do(req)
	if err != nil {
		return answer{}, err
	}
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, resp.Body.Close())
	require.NoError(t, err)
	return answer{status: resp.StatusCode, body: string(b)}, nil
}

func (w *recorderWorld) rows(t *testing.T) []store.GatewayRequest {
	t.Helper()
	rows, err := w.q.ListGatewayRequestsForPaymentIntent(context.Background(), store.ListGatewayRequestsForPaymentIntentParams{PaymentIntentID: &w.intent.ID, PageSize: 100})
	require.NoError(t, err)
	return rows
}

func (w *recorderWorld) onlyRow(t *testing.T) store.GatewayRequest {
	t.Helper()
	rows := w.rows(t)
	require.Len(t, rows, 1)
	return rows[0]
}

func TestRecorderLogsTheCall(t *testing.T) {
	w := newRecorderWorld(t)

	got, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL+"/order/1/transaction/capture", `{"apiOperation":"PAY"}`)
	require.NoError(t, err)
	require.Equal(t, `{"result":"SUCCESS"}`, got.body)

	row := w.onlyRow(t)
	require.Equal(t, http.MethodPut, row.Method)
	require.Equal(t, w.server.URL+"/order/1/transaction/capture", row.URL)
	require.Equal(t, `{"apiOperation":"PAY"}`, *row.RequestBody)
	require.Equal(t, `{"result":"SUCCESS"}`, *row.ResponseBody)
	require.EqualValues(t, http.StatusOK, *row.HTTPStatus)
	require.Equal(t, w.tags.AccountID, row.AccountID)
	require.Equal(t, w.tags.GatewayID, row.GatewayID)
	require.Equal(t, store.EnvironmentSandbox, row.Environment)
	require.Equal(t, *w.tags.IntentID, *row.PaymentIntentID)
	require.Equal(t, *w.tags.AttemptID, *row.PaymentAttemptID)
	require.Nil(t, row.Error)
	require.NotNil(t, row.FinishedAt)
}

func TestRecorderWritesTheRowBeforeSending(t *testing.T) {
	w := newRecorderWorld(t)
	var seen []store.GatewayRequest
	var seenErr error
	w.handler = func(rw http.ResponseWriter, _ *http.Request) {
		seen, seenErr = w.q.ListGatewayRequestsForPaymentIntent(context.Background(), store.ListGatewayRequestsForPaymentIntentParams{PaymentIntentID: &w.intent.ID, PageSize: 100})
		rw.WriteHeader(http.StatusOK)
	}

	_, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL, `{}`)
	require.NoError(t, err)

	require.NoError(t, seenErr)
	require.Len(t, seen, 1)
	require.Nil(t, seen[0].FinishedAt)
	require.NotNil(t, w.onlyRow(t).FinishedAt)
}

func TestRecorderLogsAGetWithoutABody(t *testing.T) {
	w := newRecorderWorld(t)

	_, err := w.do(t, w.client(gateway.Redaction{}), w.tags, http.MethodGet, w.server.URL+"/order/1", nil)
	require.NoError(t, err)

	row := w.onlyRow(t)
	require.Equal(t, http.MethodGet, row.Method)
	require.Nil(t, row.RequestBody)
}

func TestRecorderRedactsHeaders(t *testing.T) {
	w := newRecorderWorld(t)

	_, err := w.send(t, w.client(gateway.Redaction{AllowedHeaders: []string{"x-gateway-trace"}}), w.server.URL, `{}`)
	require.NoError(t, err)

	row := w.onlyRow(t)
	require.Contains(t, row.RequestHeaders, "Authorization: [redacted]\n")
	require.Contains(t, row.RequestHeaders, "Content-Type: application/json\n")
	require.NotContains(t, row.RequestHeaders, "api-password")
	require.NotContains(t, row.RequestHeaders, "bWVyY2hhbnQ")
	require.Contains(t, *row.ResponseHeaders, "X-Gateway-Trace: trace-123\n")
	require.Contains(t, *row.ResponseHeaders, "Content-Type: application/json\n")
}

func TestRecorderHidesHeadersNotAllowed(t *testing.T) {
	w := newRecorderWorld(t)

	_, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL, `{}`)
	require.NoError(t, err)

	require.Contains(t, *w.onlyRow(t).ResponseHeaders, "X-Gateway-Trace: [redacted]\n")
}

func TestRecorderRedactsTheURL(t *testing.T) {
	w := newRecorderWorld(t)
	var query string
	w.handler = func(_ http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
	}
	withSecrets := strings.Replace(w.server.URL, "http://", "http://user:pass@", 1) + "/session?apiKey=sk_live&order=42"

	_, err := w.send(t, w.client(gateway.Redaction{AllowedQuery: []string{"order"}}), withSecrets, `{}`)
	require.NoError(t, err)

	require.Equal(t, "apiKey=sk_live&order=42", query)
	logged := w.onlyRow(t).URL
	require.Equal(t, w.server.URL+"/session?apiKey=%5Bredacted%5D&order=42", logged)
	require.NotContains(t, logged, "pass")
	require.NotContains(t, logged, "sk_live")
}

func TestRecorderRedactsTheBody(t *testing.T) {
	w := newRecorderWorld(t)
	var received string
	w.handler = func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received = string(b)
	}
	redaction := gateway.Redaction{RequestBody: func(b []byte) []byte {
		return bytes.ReplaceAll(b, []byte("tok_secret"), []byte("[redacted]"))
	}}

	_, err := w.send(t, w.client(redaction), w.server.URL, `{"paymentToken":"tok_secret"}`)
	require.NoError(t, err)

	require.Equal(t, `{"paymentToken":"tok_secret"}`, received)
	require.Equal(t, `{"paymentToken":"[redacted]"}`, *w.onlyRow(t).RequestBody)
}

func TestRecorderRedactsTheAnswer(t *testing.T) {
	w := newRecorderWorld(t)
	w.handler = func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write([]byte(`{"session":{"key":"k_secret"}}`))
	}
	redaction := gateway.Redaction{ResponseBody: func(b []byte) []byte {
		copy(b[bytes.Index(b, []byte("k_secret")):], "XXXXXXXX")
		return b
	}}

	got, err := w.send(t, w.client(redaction), w.server.URL, `{}`)
	require.NoError(t, err)

	require.Equal(t, `{"session":{"key":"k_secret"}}`, got.body)
	require.Equal(t, `{"session":{"key":"XXXXXXXX"}}`, *w.onlyRow(t).ResponseBody)
}

func TestRecorderKeepsAnHTMLErrorPage(t *testing.T) {
	w := newRecorderWorld(t)
	w.handler = func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		rw.WriteHeader(http.StatusBadGateway)
		_, _ = rw.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
	}

	got, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL, `{}`)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadGateway, got.status)

	row := w.onlyRow(t)
	require.EqualValues(t, http.StatusBadGateway, *row.HTTPStatus)
	require.Equal(t, "<html><body>502 Bad Gateway</body></html>", *row.ResponseBody)
}

func TestRecorderStoresBytesTextCannotHold(t *testing.T) {
	w := newRecorderWorld(t)
	w.handler = func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write([]byte("ok\x00\xffend"))
	}

	got, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL, `{}`)
	require.NoError(t, err)
	require.Equal(t, "ok\x00\xffend", got.body)

	row := w.onlyRow(t)
	require.NotNil(t, row.FinishedAt)
	require.Equal(t, "ok��end", *row.ResponseBody)
}

func TestRecorderRefusesAHugeResponse(t *testing.T) {
	w := newRecorderWorld(t)
	w.handler = func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write(bytes.Repeat([]byte("a"), 2<<20))
	}

	_, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL, `{}`)
	require.ErrorIs(t, err, gateway.ErrResponseTooLarge)

	row := w.onlyRow(t)
	require.Len(t, *row.ResponseBody, 1<<20)
	require.Contains(t, *row.Error, "larger than")
}

func TestRecorderDoesNotFollowRedirects(t *testing.T) {
	w := newRecorderWorld(t)
	w.handler = func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, "/elsewhere", http.StatusTemporaryRedirect)
	}

	got, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL+"/pay", `{"apiOperation":"PAY"}`)
	require.NoError(t, err)

	require.Equal(t, http.StatusTemporaryRedirect, got.status)
	require.EqualValues(t, 1, w.hits.Load())
	require.EqualValues(t, http.StatusTemporaryRedirect, *w.onlyRow(t).HTTPStatus)
}

func TestRecorderMarksAnUnreachableGatewayAsNotSent(t *testing.T) {
	w := newRecorderWorld(t)
	url := w.server.URL
	w.server.Close()

	_, err := w.send(t, w.client(gateway.Redaction{}), url, `{}`)
	require.ErrorIs(t, err, gateway.ErrNotSent)

	row := w.onlyRow(t)
	require.Nil(t, row.HTTPStatus)
	require.Contains(t, *row.Error, "connection refused")
	require.NotNil(t, row.FinishedAt)
}

func TestRecorderTreatsADroppedConnectionAsMaybeSent(t *testing.T) {
	w := newRecorderWorld(t)
	hijacked := make(chan error, 1)
	w.handler = func(rw http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(rw).Hijack()
		if err != nil {
			hijacked <- err
			return
		}
		hijacked <- conn.Close()
	}

	_, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL, `{"apiOperation":"PAY"}`)
	require.NoError(t, <-hijacked)
	require.Error(t, err)
	require.NotErrorIs(t, err, gateway.ErrNotSent)
	require.EqualValues(t, 1, w.hits.Load())
	require.NotNil(t, w.onlyRow(t).Error)
}

func TestRecorderSendsWhenTheLogIsSlow(t *testing.T) {
	w := newRecorderWorld(t)
	ctx := context.Background()
	lock, err := w.db.Pool.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Rollback(ctx) })
	_, err = lock.Exec(ctx, "LOCK TABLE gateway_requests IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)

	started := time.Now()
	got, err := w.send(t, w.client(gateway.Redaction{}), w.server.URL, `{}`)
	require.NoError(t, err)
	elapsed := time.Since(started)

	require.Equal(t, http.StatusOK, got.status)
	require.EqualValues(t, 1, w.hits.Load())
	require.GreaterOrEqual(t, elapsed, 2*time.Second)
	require.Less(t, elapsed, 4*time.Second)
	require.NoError(t, lock.Rollback(ctx))
	require.Empty(t, w.rows(t))
}

func TestRecorderNeverRedactsWhatIsSent(t *testing.T) {
	w := newRecorderWorld(t)
	var received string
	w.handler = func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received = string(b)
	}
	inPlace := gateway.Redaction{RequestBody: func(b []byte) []byte {
		copy(b[bytes.Index(b, []byte("tok_secret")):], "XXXXXXXXXX")
		return b
	}}

	_, err := w.send(t, w.client(inPlace), w.server.URL, `{"paymentToken":"tok_secret"}`)
	require.NoError(t, err)

	require.Equal(t, `{"paymentToken":"tok_secret"}`, received)
	require.Equal(t, `{"paymentToken":"XXXXXXXXXX"}`, *w.onlyRow(t).RequestBody)
}

func TestRecorderTimesOutASlowGatewayAsMaybeSent(t *testing.T) {
	w := newRecorderWorld(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	w.handler = func(_ http.ResponseWriter, _ *http.Request) {
		<-release
	}
	c := gateway.NewHTTPClient(payments.NewRequestLog(w.q), gateway.Redaction{}, 200*time.Millisecond, http.DefaultTransport)

	_, err := w.send(t, c, w.server.URL, `{"apiOperation":"PAY"}`)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, gateway.ErrNotSent)
	require.NotNil(t, w.onlyRow(t).Error)
}

func TestRecorderTimesOutAStuckHandshakeAsNotSent(t *testing.T) {
	w := newRecorderWorld(t)
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = silent.Close() })
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	c := gateway.NewHTTPClient(payments.NewRequestLog(w.q), gateway.Redaction{}, 200*time.Millisecond, http.DefaultTransport)

	_, err = w.send(t, c, "https://"+silent.Addr().String()+"/pay", `{"apiOperation":"PAY"}`)
	require.ErrorIs(t, err, gateway.ErrNotSent)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotNil(t, w.onlyRow(t).Error)
}

func TestRecorderRefusesBadTags(t *testing.T) {
	w := newRecorderWorld(t)
	intentID := *w.tags.IntentID
	cases := map[string]gateway.Tags{
		"empty":                  {},
		"no gateway":             {AccountID: w.tags.AccountID, Environment: gateway.EnvironmentSandbox},
		"unknown environment":    {AccountID: w.tags.AccountID, GatewayID: w.tags.GatewayID, Environment: "staging"},
		"attempt without intent": {AccountID: w.tags.AccountID, GatewayID: w.tags.GatewayID, Environment: gateway.EnvironmentSandbox, AttemptID: &intentID},
	}
	for name, tags := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := w.do(t, w.client(gateway.Redaction{}), tags, http.MethodPut, w.server.URL, strings.NewReader(`{}`))
			require.ErrorIs(t, err, gateway.ErrUntagged)
			require.ErrorIs(t, err, gateway.ErrNotSent)
		})
	}
	require.EqualValues(t, 0, w.hits.Load())
	require.Empty(t, w.rows(t))
}

func TestRecorderRefusesAnUntaggedRequest(t *testing.T) {
	w := newRecorderWorld(t)
	req, err := http.NewRequest(http.MethodGet, w.server.URL, nil)
	require.NoError(t, err)

	resp, err := w.client(gateway.Redaction{}).Do(req)
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}
	require.ErrorIs(t, err, gateway.ErrUntagged)
	require.EqualValues(t, 0, w.hits.Load())
}
