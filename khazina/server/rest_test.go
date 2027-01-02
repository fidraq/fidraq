package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"connectrpc.com/vanguard"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	rpcstatus "google.golang.org/genproto/googleapis/rpc/status"

	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

type envelopeCodec struct {
	*vanguard.JSONCodec
}

func (c envelopeCodec) UnmarshalRead(ctx context.Context, src io.Reader, msg any) error {
	failure, ok := msg.(*rpcstatus.Status)
	if !ok {
		return c.JSONCodec.UnmarshalRead(ctx, src, msg)
	}
	var body paymentspbv1.ErrorResponse
	if err := c.JSONCodec.UnmarshalRead(ctx, src, &body); err != nil {
		return err
	}
	failure.Code = int32(body.GetError().GetStatus())
	failure.Message = body.GetError().GetMessage()
	failure.Details = body.GetError().GetDetails()
	return nil
}

func restClient(t *testing.T, client *http.Client, url string) *connect.Client {
	t.Helper()
	transport, err := vanguard.NewTransport(client, url, vanguard.WithCodec(func(r connectproto.TypeResolver) vanguard.RESTCodec {
		return envelopeCodec{JSONCodec: vanguard.NewJSONCodec(r)}
	}))
	require.NoError(t, err)
	return connect.NewClient(transport)
}

type restAnswer struct {
	status int
	header http.Header
	raw    string
	body   map[string]any
}

func (r restAnswer) str(path ...string) string {
	var at any = r.body
	for _, p := range path {
		m, ok := at.(map[string]any)
		if !ok {
			return ""
		}
		at = m[p]
	}
	s, _ := at.(string)
	return s
}

type restError struct {
	reason    string
	field     string
	locale    string
	localized string
}

func (r restAnswer) problem() restError {
	var out restError
	failure, _ := r.body["error"].(map[string]any)
	details, _ := failure["details"].([]any)
	for _, d := range details {
		m, _ := d.(map[string]any)
		switch m["@type"] {
		case "type.googleapis.com/google.rpc.ErrorInfo":
			out.reason, _ = m["reason"].(string)
			meta, _ := m["metadata"].(map[string]any)
			out.field, _ = meta["field"].(string)
		case "type.googleapis.com/google.rpc.LocalizedMessage":
			out.locale, _ = m["locale"].(string)
			out.localized, _ = m["message"].(string)
		}
	}
	return out
}

func (a *api) rest(method, path string, headers map[string]string, body string) restAnswer {
	a.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(a.ctx, method, a.url+path, reader)
	require.NoError(a.t, err)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		for _, one := range strings.Split(v, "\x00") {
			req.Header.Add(k, one)
		}
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(a.t, err)
	defer func() { require.NoError(a.t, res.Body.Close()) }()
	raw, err := io.ReadAll(res.Body)
	require.NoError(a.t, err)
	out := restAnswer{status: res.StatusCode, header: res.Header, raw: string(raw)}
	if len(raw) > 0 && strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		require.NoError(a.t, json.Unmarshal(raw, &out.body), string(raw))
	}
	return out
}

func (a *api) raceBehind(callers int, hold func(tx pgx.Tx), call func(i int)) {
	a.t.Helper()
	var wg sync.WaitGroup
	defer wg.Wait()
	tx, err := a.deps.dbPool.Begin(a.ctx)
	require.NoError(a.t, err)
	defer func() { _ = tx.Rollback(a.ctx) }()
	hold(tx)
	for i := range callers {
		wg.Go(func() { call(i) })
	}
	require.Eventually(a.t, func() bool {
		var waiting int
		err := a.db.QueryRow(a.ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND (query LIKE '-- name: DeleteExpiredIdempotencyKey %' OR query LIKE '-- name: CreateIdempotencyKey %')").Scan(&waiting)
		return err == nil && waiting == callers
	}, 30*time.Second, 10*time.Millisecond, "every caller should wait behind the held idempotency key")
	require.NoError(a.t, tx.Rollback(a.ctx))
}

func bearer(secret string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + secret}
}

const restSession = `{"amount":"4.250","currencyCode":"BHD","description":"Order 1042"}`

func TestTheAPIAnswersOverREST(t *testing.T) {
	a := newAPI(t, 1000)
	key := bearer(a.key(developerpbv1.Environment_TEST))

	made := a.rest(http.MethodPost, "/v1/checkoutSessions", key, restSession)
	require.Equal(t, http.StatusOK, made.status, made.body)
	require.True(t, strings.HasPrefix(made.str("id"), "cs_"))
	require.Equal(t, "4.250", made.str("paymentIntent", "amount"))
	require.NotContains(t, made.body, "returnUrl", "fields without a value are left out, as over Connect")

	snake := a.rest(http.MethodPost, "/v1/checkoutSessions", key, `{"amount":"1.000","currency_code":"BHD","description":"Order 1043"}`)
	require.Equal(t, http.StatusOK, snake.status, "snake_case names are read too")

	intent := a.rest(http.MethodGet, "/v1/paymentIntents/"+made.str("paymentIntent", "id"), key, "")
	require.Equal(t, http.StatusOK, intent.status)
	require.Equal(t, made.str("paymentIntent", "id"), intent.str("id"))

	page := a.rest(http.MethodGet, "/v1/checkoutSessions?pageSize=1", key, "")
	require.Equal(t, http.StatusOK, page.status)
	require.Len(t, page.body["checkoutSessions"], 1)
	next := a.rest(http.MethodGet, "/v1/checkoutSessions?pageSize=1&pageToken="+page.str("nextPageToken"), key, "")
	require.Equal(t, http.StatusOK, next.status)
	first := page.body["checkoutSessions"].([]any)[0].(map[string]any)["id"]
	second := next.body["checkoutSessions"].([]any)[0].(map[string]any)["id"]
	require.NotEqual(t, first, second)

	canceled := a.rest(http.MethodPost, "/v1/checkoutSessions/"+made.str("id")+":cancel", key, "")
	require.Equal(t, http.StatusOK, canceled.status, "a custom method needs no body: %v", canceled.body)
	require.Equal(t, "CANCELED", canceled.str("state"))

	events := a.rest(http.MethodGet, "/v1/events", key, "")
	require.Equal(t, http.StatusOK, events.status)
	require.NotEmpty(t, events.body["events"])
}

func TestASecretKeyWorksAsABasicAuthUsername(t *testing.T) {
	a := newAPI(t, 1000)
	secret := a.key(developerpbv1.Environment_TEST)
	basic := func(userinfo string) map[string]string {
		return map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(userinfo))}
	}

	require.Equal(t, http.StatusOK, a.rest(http.MethodGet, "/v1/checkoutSessions", basic(secret+":"), "").status, "curl -u sk_test_…:")
	withPassword := a.rest(http.MethodGet, "/v1/checkoutSessions", basic(secret+":x"), "")
	require.Equal(t, http.StatusUnauthorized, withPassword.status)
	require.Equal(t, "API_KEY_REQUIRED", withPassword.problem().reason)
	none := a.rest(http.MethodGet, "/v1/checkoutSessions", nil, "")
	require.Equal(t, http.StatusUnauthorized, none.status)
	require.Equal(t, "API_KEY_REQUIRED", none.problem().reason)
}

func TestRESTErrorsKeepTheirReasonAndLanguage(t *testing.T) {
	a := newAPI(t, 1000)
	key := bearer(a.key(developerpbv1.Environment_TEST))
	arabic := map[string]string{"Authorization": key["Authorization"], "Accept-Language": "ar"}

	typo := a.rest(http.MethodPost, "/v1/checkoutSessions", key, `{"amount":"4.250","currencyCode":"BHD","description":"Order 1042","metdata":{"order_id":"1042"}}`)
	require.Equal(t, http.StatusBadRequest, typo.status, "a misspelt field is refused, never dropped")
	require.Equal(t, "FIELD_UNKNOWN", typo.problem().reason)
	require.Equal(t, "metdata", typo.problem().field)

	broken := a.rest(http.MethodPost, "/v1/checkoutSessions", arabic, `{"amount":`)
	require.Equal(t, http.StatusBadRequest, broken.status)
	require.Equal(t, "REQUEST_MALFORMED", broken.problem().reason)
	require.Equal(t, "ar", broken.problem().locale)

	huge := a.rest(http.MethodPost, "/v1/checkoutSessions", key, `{"description":"`+strings.Repeat("x", 70<<10)+`"}`)
	require.Equal(t, http.StatusBadRequest, huge.status, "too large is not a rate limit, so clients do not retry it")
	require.Equal(t, "REQUEST_TOO_LARGE", huge.problem().reason)

	invalid := a.rest(http.MethodPost, "/v1/checkoutSessions", arabic, `{"amount":"4.250","currencyCode":"bhd","description":"Order 1042"}`)
	require.Equal(t, http.StatusBadRequest, invalid.status)
	require.NotEmpty(t, invalid.problem().reason)
	require.Equal(t, "ar", invalid.problem().locale)

	query := a.rest(http.MethodGet, "/v1/checkoutSessions?pageSiz=1", key, "")
	require.Equal(t, http.StatusBadRequest, query.status)
	require.Equal(t, "FIELD_UNKNOWN", query.problem().reason)
	require.Equal(t, "pageSiz", query.problem().field)
	spoof := a.rest(http.MethodGet, "/v1/paymentIntents?states=a%20unknown%20field%20%22zz%22", key, "")
	require.Equal(t, http.StatusBadRequest, spoof.status)
	require.NotEqual(t, "FIELD_UNKNOWN", spoof.problem().reason, "a value that reads like the decoder's message never names a field")
	quoted := a.rest(http.MethodGet, `/v1/%22details%22`, arabic, "")
	require.Equal(t, http.StatusNotFound, quoted.status)
	require.Equal(t, "NOT_FOUND", quoted.problem().reason, "a path that spells details is still a route miss")
	require.Equal(t, "ar", quoted.problem().locale)
	route := a.rest(http.MethodGet, "/v1/nothing", arabic, "")
	require.Equal(t, http.StatusNotFound, route.status)
	require.Equal(t, "NOT_FOUND", route.problem().reason, "a path no method serves still answers with a reason")
	require.Equal(t, "ar", route.problem().locale)
	method := a.rest(http.MethodDelete, "/v1/checkoutSessions", key, "")
	require.Equal(t, http.StatusMethodNotAllowed, method.status)
	require.Equal(t, "METHOD_NOT_ALLOWED", method.problem().reason)
	require.Equal(t, "GET, POST", method.header.Get("Allow"))
	missing := a.rest(http.MethodGet, "/v1/checkoutSessions/cs_0000000000000000000000", key, "")
	require.Equal(t, http.StatusNotFound, missing.status)
	require.Equal(t, "NOT_FOUND", missing.problem().reason)
}

func TestAnIdempotencyKeyHeaderWorksLikeStripes(t *testing.T) {
	a := newAPI(t, 1000)
	secret := a.key(developerpbv1.Environment_TEST)
	keyed := func(key string) map[string]string {
		return map[string]string{"Authorization": "Bearer " + secret, "Idempotency-Key": key}
	}

	first := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed("order-1001"), restSession)
	require.Equal(t, http.StatusOK, first.status, first.body)
	again := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed("order-1001"), restSession)
	require.Equal(t, first.str("id"), again.str("id"), "any string works as a key, like an order id")

	other := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed("order-1001"), `{"amount":"5.000","currencyCode":"BHD","description":"Order 1042"}`)
	require.Equal(t, http.StatusConflict, other.status)
	require.Equal(t, "IDEMPOTENCY_KEY_REUSED", other.problem().reason)

	link := a.rest(http.MethodPost, "/v1/paymentLinks", keyed("order-1001"), restSession)
	require.Equal(t, http.StatusConflict, link.status, "a key made a session, so it cannot make a link")
	require.Equal(t, "IDEMPOTENCY_KEY_REUSED", link.problem().reason)

	field := uuid.NewString()
	both := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed(field), `{"amount":"4.250","currencyCode":"BHD","description":"Order 1042","idempotencyKey":"`+field+`"}`)
	require.Equal(t, http.StatusOK, both.status, "the same key in the header and the field is one key")
	shouted := a.rest(http.MethodPost, "/v1/checkoutSessions", map[string]string{"Authorization": "Bearer " + secret}, `{"amount":"4.250","currencyCode":"BHD","description":"Order 1042","idempotencyKey":"`+strings.ToUpper(field)+`"}`)
	require.Equal(t, both.str("id"), shouted.str("id"), "a UUID key in another case is the same key")
	differ := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed("order-1002"), `{"amount":"4.250","currencyCode":"BHD","description":"Order 1042","idempotencyKey":"`+uuid.NewString()+`"}`)
	require.Equal(t, http.StatusBadRequest, differ.status)
	require.Equal(t, "IDEMPOTENCY_KEYS_DIFFER", differ.problem().reason)

	for name, bad := range map[string]string{"too long": strings.Repeat("k", 256), "not ASCII": "طلب-1001"} {
		refused := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed(bad), restSession)
		require.Equal(t, http.StatusBadRequest, refused.status, name)
		require.Equal(t, "IDEMPOTENCY_HEADER_INVALID", refused.problem().reason, name)
	}

	twice := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed(field+"\x00"+field), `{"amount":"4.250","currencyCode":"BHD","description":"Order 1042","idempotencyKey":"`+field+`"}`)
	require.Equal(t, http.StatusBadRequest, twice.status, "the header is sent once, whatever the field says")
	require.Equal(t, "IDEMPOTENCY_HEADER_INVALID", twice.problem().reason)
	upper := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed(strings.ToUpper(field)), `{"amount":"4.250","currencyCode":"BHD","description":"Order 1042"}`)
	require.Equal(t, both.str("id"), upper.str("id"), "a UUID in the header is the same key in any case, as in the field")

	canceled := a.rest(http.MethodPost, "/v1/checkoutSessions/"+first.str("id")+":cancel", keyed("anything"), "")
	require.Equal(t, http.StatusOK, canceled.status, "on a call that is safe to repeat the header is ignored, as Stripe SDKs send it on every POST")
}

func TestAnIdempotencyKeyIsFreeAgainAfter24Hours(t *testing.T) {
	a := newAPI(t, 1000)
	secret := a.key(developerpbv1.Environment_TEST)
	keyed := map[string]string{"Authorization": "Bearer " + secret, "Idempotency-Key": "order-1001"}
	age := func() {
		_, err := a.db.Exec(a.ctx, "UPDATE idempotency_keys SET created_at = created_at - interval '25 hours', expires_at = expires_at - interval '25 hours'")
		require.NoError(t, err)
	}

	first := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed, restSession)
	require.Equal(t, http.StatusOK, first.status)
	age()
	later := a.rest(http.MethodPost, "/v1/checkoutSessions", keyed, `{"amount":"5.000","currencyCode":"BHD","description":"Order 1001, second try"}`)
	require.Equal(t, http.StatusOK, later.status, "a day later the shop can make a new session for the same order: %v", later.body)
	require.NotEqual(t, first.str("id"), later.str("id"))

	age()
	srv := a.server()
	const tries = 8
	ids := make([]string, tries)
	errs := make([]error, tries)
	a.raceBehind(tries, func(tx pgx.Tx) {
		_, err := tx.Exec(a.ctx, "SELECT key FROM idempotency_keys WHERE key = 'order-1001' FOR UPDATE")
		require.NoError(t, err)
	}, func(i int) {
		cs, err := srv.sessions.CreateCheckoutSession(with(a.ctx, keyed), &paymentspbv1.CreateCheckoutSessionRequest{Amount: "6.000", CurrencyCode: "BHD", Description: "Order 1001, third try"})
		errs[i] = err
		if err == nil {
			ids[i] = cs.Id
		}
	})
	for i := range tries {
		require.NoError(t, errs[i])
		require.Equal(t, ids[0], ids[i], "retries that all reached the expired key at once still make one session")
	}
	require.NotEqual(t, later.str("id"), ids[0])
	var sessions int
	require.NoError(t, a.db.QueryRow(a.ctx, "SELECT count(*) FROM checkout_sessions").Scan(&sessions))
	require.Equal(t, 3, sessions)
}

func TestRESTSharesTheHostWithItsNeighbours(t *testing.T) {
	a := newAPI(t, 1000)

	script := a.rest(http.MethodGet, "/v1/fidraq.js", nil, "")
	require.Equal(t, http.StatusOK, script.status, "fidraq.js still answers next to the REST API on one host")
	notice := a.rest(http.MethodPost, "/v1/gateways/gw_0000000000000000000000/notifications", nil, "{}")
	require.NotEqual(t, "API_KEY_REQUIRED", notice.problem().reason, "MPGS sends no API key")
	other := a.rest(http.MethodPost, "/v1/gateways/gw_0000000000000000000000/refunds", nil, "{}")
	require.Equal(t, http.StatusNotFound, other.status, "only the notification path is open without a key")
	require.Equal(t, "NOT_FOUND", other.problem().reason)
}
