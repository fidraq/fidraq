package server

import (
	"encoding/json"
	"html"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	checkoutpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1/checkoutv1connect"
	activitypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/activity/v1"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacev1connect"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1/paymentsv1connect"
)

var checkoutData = regexp.MustCompile(`(?s)<script id="checkout-data" type="application/json">(.*?)</script>`)

type page struct {
	status int
	header http.Header
	body   string
}

func (p page) data(t *testing.T) map[string]any {
	t.Helper()
	m := checkoutData.FindStringSubmatch(p.body)
	require.Len(t, m, 2, "the page hands its script its data")
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(m[1]), &out))
	return out
}

func (a *api) visit(method, path string, headers map[string]string, form url.Values) page {
	a.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(a.ctx, method, a.url+path, body)
	require.NoError(a.t, err)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("X-Forwarded-For", "212.26.0.1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	require.NoError(a.t, err)
	defer func() { require.NoError(a.t, res.Body.Close()) }()
	raw, err := io.ReadAll(res.Body)
	require.NoError(a.t, err)
	return page{status: res.StatusCode, header: res.Header, body: string(raw)}
}

func (a *api) secretOf(cs *paymentspbv1.CheckoutSession) string {
	a.t.Helper()
	if cs.ClientSecret != "" {
		return cs.ClientSecret
	}
	p := a.visit(http.MethodGet, "/c/"+cs.Id, map[string]string{"X-Forwarded-For": "198.51.100.77"}, nil)
	require.Equal(a.t, http.StatusOK, p.status)
	secret, ok := p.data(a.t)["clientSecret"].(string)
	require.True(a.t, ok, "the hosted page hands its script the client secret")
	cs.ClientSecret = secret
	return secret
}

func (a *api) pay(cs *paymentspbv1.CheckoutSession, token string, o gatewaytest.Outcome) *checkoutpbv1.Attempt {
	a.t.Helper()
	a.fake.WillForToken(token, o)
	attempt, err := a.checkout.CreateAttempt(a.asCustomer(a.secretOf(cs)), attemptRequest(cs.PaymentIntent.Id, token))
	require.NoError(a.t, err)
	return attempt
}

func TestTheCheckoutPageShowsTheSessionWithoutCallingTheGateway(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()

	got := a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil)

	require.Equal(t, http.StatusOK, got.status)
	require.Contains(t, got.body, "Order 1001")
	require.Contains(t, got.body, `<bdi data-field="amount">12.500 BHD</bdi>`)
	require.Contains(t, got.body, `lang="en" dir="ltr"`)
	data := got.data(t)
	require.Equal(t, "pay", data["screen"])
	require.Equal(t, cs.Id, data["sessionId"])
	require.True(t, strings.HasPrefix(data["clientSecret"].(string), cs.Id+"_secret_"), "the hosted page is the session's own page, so it drives fidraq.js with the secret")
	require.Equal(t, false, data["embedded"])
	require.Equal(t, 0, a.fake.Prepares(), "a link preview or crawler costs no gateway call")
	frame := regexp.MustCompile(`<iframe data-fidraq-element src="([^"]*)"`).FindStringSubmatch(got.body)
	require.Len(t, frame, 2, "the card frame starts loading with the page's own first answer")
	require.Equal(t, "/c/"+cs.Id+"/element?lang=en&amp;theme=device", frame[1], "the frame's address names only the session, never its secret")
}

func TestEveryCheckoutPageIsLockedDown(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	link := a.link(true)

	checkout := a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil)
	require.NotContains(t, checkout.header.Get("Content-Security-Policy"), "gateway.fidraq.test", "the page itself never runs gateway code; only the element frame does")
	element := a.visit(http.MethodGet, "/c/"+cs.Id+"/element", nil, nil)
	csp := element.header.Get("Content-Security-Policy")
	require.Contains(t, csp, "script-src 'self' https://gateway.fidraq.test;", "the element frame runs scripts only from us and the gateway's own host")
	require.Contains(t, csp, "connect-src 'self' https://gateway.fidraq.test;")
	require.Contains(t, csp, "frame-ancestors 'self'", "a hosted session's element sits only inside our own page")
	require.Equal(t, "SAMEORIGIN", element.header.Get("X-Frame-Options"))
	require.Contains(t, element.body, `<link rel="preload" as="script" href="https://gateway.fidraq.test/hosted-fields.js">`, "the element starts fetching the gateway's card script with its own first response")
	require.Contains(t, element.body, `"scripts":["https://gateway.fidraq.test/hosted-fields.js"]`, "the element runs the gateway's script as soon as it arrives, without waiting for its own calls")
	require.NotContains(t, checkout.body, `rel="preload"`, "the page itself never asks for gateway code")

	for name, got := range map[string]page{
		"checkout":  checkout,
		"link":      a.visit(http.MethodGet, "/l/"+link.Id, nil, nil),
		"not found": a.visit(http.MethodGet, "/c/cs_short", nil, nil),
	} {
		csp := got.header.Get("Content-Security-Policy")
		require.Contains(t, csp, "default-src 'none'", name)
		require.Contains(t, csp, "frame-src 'self' https:", name)
		require.Contains(t, csp, "frame-ancestors 'none'", name)
		require.Contains(t, csp, "form-action 'self' https:", name)
		require.Contains(t, csp, "base-uri 'none'", name)
		require.Equal(t, "same-origin", got.header.Get("Referrer-Policy"), "%s: the session id in the URL never leaks to the gateway or the bank", name)
		require.Equal(t, "no-store", got.header.Get("Cache-Control"), name)
		require.Equal(t, "DENY", got.header.Get("X-Frame-Options"), name)
		require.Equal(t, "nosniff", got.header.Get("X-Content-Type-Options"), name)
		require.Equal(t, "camera=(), microphone=(), geolocation=()", got.header.Get("Permissions-Policy"), name)
	}
	require.NotContains(t, a.visit(http.MethodGet, "/l/"+link.Id, nil, nil).header.Get("Content-Security-Policy"), "gateway.fidraq.test", "the link page loads no gateway script")
}

func TestTheLinkPreviewShowsOnlyInsideTheDashboard(t *testing.T) {
	a := newAPI(t, 30)

	preview := a.visit(http.MethodGet, "/l/preview?lang=ar", nil, nil)
	require.Equal(t, http.StatusOK, preview.status)
	csp := preview.header.Get("Content-Security-Policy")
	require.Contains(t, csp, "frame-ancestors https://dashboard.fidraq.test;", "only the dashboard can frame the preview, so no other site can dress it up")
	require.Contains(t, csp, "script-src 'self';", "the preview runs only our own script")
	require.Empty(t, preview.header.Get("X-Frame-Options"), "X-Frame-Options cannot name the dashboard; the policy decides")
	require.Contains(t, preview.body, `data-preview-origin="https://dashboard.fidraq.test"`, "the script accepts values only from the dashboard's origin")
	require.Contains(t, preview.body, `dir="rtl"`)
	require.Contains(t, preview.body, `&#34;BHD&#34;:&#34;د.ب.`, "the preview names the currency the way the checkout does")
	require.Contains(t, preview.body, `<button class="button primary" type="submit" data-pay disabled>`, "the preview shows the link's own Pay button, which does nothing")
	require.Contains(t, preview.body, `data-template="ادفع {amount}"`, "the preview's script writes the draft's amount into the button")
	require.NotContains(t, preview.body, "checkout-data", "the preview never runs the checkout, so it can open nothing")
	require.NotContains(t, preview.body, "<input", "the details are asked in the payment element, which a preview has none of")

	posted := a.visit(http.MethodPost, "/l/preview", nil, nil)
	require.NotEqual(t, http.StatusOK, posted.status, "nothing can be opened through the preview")
}

var (
	firstScreen = regexp.MustCompile(`(?s)(<div class="payment-element".*?)</div><button`)
	boxLabel    = regexp.MustCompile(`<span class="label">([^<]*)</span>`)
)

func firstScreenOf(t *testing.T, body string) (string, []string) {
	t.Helper()
	found := firstScreen.FindStringSubmatch(body)
	require.Len(t, found, 2, "the page draws its payment element's first screen")
	var labels []string
	for _, m := range boxLabel.FindAllStringSubmatch(found[1], -1) {
		labels = append(labels, m[1])
	}
	return found[1], labels
}

func TestTheLinkPreviewDrawsTheBoxesTheLinkPageDraws(t *testing.T) {
	a := newAPI(t, 30)
	const (
		off      = paymentspbv1.CustomerFields_OFF
		optional = paymentspbv1.CustomerFields_OPTIONAL
		required = paymentspbv1.CustomerFields_REQUIRED
	)
	asked := map[paymentspbv1.CustomerFields_Requirement]string{off: "off", optional: "optional", required: "required"}
	for _, c := range []struct {
		name   string
		lang   string
		fields *paymentspbv1.CustomerFields
		want   []string
	}{
		{"what a link asks when the merchant picks nothing", "en", &paymentspbv1.CustomerFields{}, []string{"Email", "Card information", "Name on card"}},
		{"email, no name", "en", &paymentspbv1.CustomerFields{Email: required, Phone: off, Name: off}, []string{"Email", "Card information"}},
		{"phone and name", "en", &paymentspbv1.CustomerFields{Email: off, Phone: required}, []string{"Phone number", "Card information", "Name on card"}},
		{"email and phone", "en", &paymentspbv1.CustomerFields{Email: required, Phone: required}, []string{"Email", "Phone number", "Card information", "Name on card"}},
		{"both optional, name optional", "en", &paymentspbv1.CustomerFields{Email: optional, Phone: optional, Name: optional}, []string{"Email", "Phone number", "Card information", "Name on card"}},
		{"no contact and no name", "en", &paymentspbv1.CustomerFields{Email: off, Phone: off, Name: off}, []string{"Card information"}},
		{"phone and name in Arabic", "ar", &paymentspbv1.CustomerFields{Email: off, Phone: required}, []string{"رقم الهاتف", "بيانات البطاقة", "الاسم على البطاقة"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			link, err := a.links.CreatePaymentLink(a.asMerchant(), &paymentspbv1.CreatePaymentLinkRequest{
				AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "5.000", CurrencyCode: "BHD", Description: "Gym month", CustomerFields: c.fields,
			})
			require.NoError(t, err)
			query := url.Values{"lang": {c.lang}}
			for name, r := range map[string]paymentspbv1.CustomerFields_Requirement{"name": c.fields.Name, "email": c.fields.Email, "phone": c.fields.Phone} {
				if r != paymentspbv1.CustomerFields_REQUIREMENT_UNSPECIFIED {
					query.Set(name, asked[r])
				}
			}

			real := a.visit(http.MethodGet, "/l/"+link.Id+"?lang="+c.lang, nil, nil)
			preview := a.visit(http.MethodGet, "/l/preview?"+query.Encode(), nil, nil)

			require.Equal(t, http.StatusOK, preview.status)
			realScreen, realLabels := firstScreenOf(t, real.body)
			previewScreen, previewLabels := firstScreenOf(t, preview.body)
			require.Equal(t, c.want, realLabels, "the link page draws every box the link asks for")
			require.Equal(t, c.want, previewLabels, "the preview shows the merchant every box the customer will see")
			require.Equal(t, realScreen, previewScreen, "the preview's first screen is the link page's own, box for box")
			require.Contains(t, previewScreen, `<div class="cells"><span class="cell number">`, "the card number, expiry and security code are drawn as the card frame's own cells")
			require.Regexp(t, `<body[^>]*data-theme="device"`, preview.body, "the preview follows the device's light or dark look, as the link page does")
			for _, never := range []string{"/assets/v1/hosted.js", "/assets/v1/fidraq.js", "checkout-data", "data-fidraq-element"} {
				require.NotContains(t, preview.body, never, "the preview never loads the checkout or the card form, so it opens nothing and calls no gateway")
			}
		})
	}

	for _, bad := range []string{"name=maybe", "email=REQUIRED", "phone=1"} {
		got := a.visit(http.MethodGet, "/l/preview?"+bad, nil, nil)
		require.Equal(t, http.StatusUnprocessableEntity, got.status, "%s: a preview only takes what a link can ask", bad)
		require.Contains(t, got.header.Get("Content-Security-Policy"), "frame-ancestors https://dashboard.fidraq.test;", "%s: the refusal still shows inside the dashboard instead of a blocked frame", bad)
	}
}

func TestTheCheckoutSpeaksTheCustomersLanguage(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()

	arabic := a.visit(http.MethodGet, "/c/"+cs.Id, map[string]string{"Accept-Language": "ar-SA,ar;q=0.9"}, nil)
	require.Contains(t, arabic.body, `lang="ar" dir="rtl"`)
	require.Contains(t, arabic.body, "ادفع \u206812.500 د.ب.\u200f\u2069")
	require.Equal(t, "ar", arabic.header.Get("Content-Language"))
	require.Equal(t, "ar", arabic.data(t)["lang"])
	require.Contains(t, arabic.body, `<link rel="preload" as="font" type="font/woff2" href="/assets/v1/plex-arabic-400.woff2" crossorigin="anonymous">`, "the Arabic page fetches its font with the page")
	require.Contains(t, arabic.header.Get("Content-Security-Policy"), "font-src 'self'")
	font := a.visit(http.MethodGet, "/assets/v1/plex-arabic-600.woff2", nil, nil)
	require.Equal(t, http.StatusOK, font.status)
	require.Equal(t, "font/woff2", font.header.Get("Content-Type"))
	for _, frame := range []string{"/element", "/challenge"} {
		framed := a.visit(http.MethodGet, "/c/"+cs.Id+frame+"?lang=ar", nil, nil)
		require.Contains(t, framed.body, `lang="ar" dir="rtl"`, frame)
		require.NotContains(t, framed.body, `as="font"`, "%s: a frame inside the page leaves the line to the card fields; the page already fetches the font", frame)
	}
	english := a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=en", nil, nil)
	require.NotContains(t, english.body, "plex-arabic", "English pages never pay for the Arabic font")
	require.Contains(t, arabic.body, `href="/c/`+cs.Id+`?lang=en"`, "the switch offers the other language")

	chosen := a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=en", map[string]string{"Accept-Language": "ar"}, nil)
	require.Contains(t, chosen.body, `lang="en"`, "a language picked on the page beats the browser's")
	require.Equal(t, "en", chosen.header.Get("Content-Language"))
}

func TestTheCheckoutShowsHowTheSessionEnded(t *testing.T) {
	a := newAPI(t, 30)

	paid := a.hostedSession()
	a.pay(paid, "tok-paid", gatewaytest.Approve)
	got := a.visit(http.MethodGet, "/c/"+paid.Id, nil, nil)
	require.Equal(t, "paid", got.data(t)["screen"])
	require.Contains(t, got.body, "\u206812.500 BHD\u2069 paid to")

	canceled := a.hostedSession()
	_, err := a.sessions.CancelCheckoutSession(a.asMerchant(), &paymentspbv1.CancelCheckoutSessionRequest{CheckoutSessionId: canceled.Id})
	require.NoError(t, err)
	require.Equal(t, "session_canceled", a.visit(http.MethodGet, "/c/"+canceled.Id, nil, nil).data(t)["screen"])

	expired := a.hostedSession()
	id, err := publicid.Decode(publicid.Session, expired.Id)
	require.NoError(t, err)
	_, err = a.db.Exec(a.ctx, "UPDATE checkout_sessions SET expires_at = now() - interval '1 minute' WHERE id = $1", id)
	require.NoError(t, err)
	require.Equal(t, "session_expired", a.visit(http.MethodGet, "/c/"+expired.Id, nil, nil).data(t)["screen"])
}

func TestTheCheckoutSaysSoWhenItCannotTakeCards(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	open := sharedImage(t, a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil))
	_, err := a.gateways.DeactivateGateway(a.asMerchant(), &gatewaypbv1.DeactivateGatewayRequest{GatewayId: publicid.Encode(publicid.Gateway, a.gateway.ID)})
	require.NoError(t, err)

	got := a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil)

	require.Equal(t, "unavailable", got.data(t)["screen"])
	require.Contains(t, got.body, `<meta property="og:title" content="Test mode: `+"\u2068"+`Card payments to `+"\u2068"+`Test Account`+"\u2069"+` aren&#39;t available right now`+"\u2069"+`">`, "the preview says cards cannot be taken, like the page")
	require.NotEqual(t, open, sharedImage(t, got), "the picture of a checkout that cannot take cards is not the picture of one that can")
	require.NotContains(t, got.body, "data-fidraq-element", "no card form to start when cards cannot be taken")
	element := a.visit(http.MethodGet, "/c/"+cs.Id+"/element", nil, nil)
	require.NotContains(t, element.header.Get("Content-Security-Policy"), "gateway.fidraq.test", "no gateway, no gateway scripts")
	require.NotContains(t, element.body, `rel="preload"`, "no gateway, nothing to fetch ahead")
}

func TestTheMerchantsDetailsAreLockedAndEverythingIsEscaped(t *testing.T) {
	a := newAPI(t, 30)
	cs, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "3.000", CurrencyCode: "BHD",
		Description:     "Tea & <b>cakes</b>",
		CustomerDetails: &paymentspbv1.CustomerDetails{Name: "Saleh <script>alert(1)</script>"},
		Ttl:             durationpb.New(time.Hour),
	})
	require.NoError(t, err)

	got := a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil)
	element := a.visit(http.MethodGet, "/c/"+cs.Id+"/element", nil, nil)

	require.Contains(t, got.body, "Tea &amp; &lt;b&gt;cakes&lt;/b&gt;")
	require.NotContains(t, got.body, "<input", "the hosted page asks nothing itself; its payment element does, as on any merchant's page")
	require.NotContains(t, element.body, "<script>alert(1)")
	require.Regexp(t, `name="name" value="Saleh &lt;script&gt;alert\(1\)&lt;/script&gt;" readonly data-locked`, element.body, "what the merchant fixed is read-only")
	require.Regexp(t, `name="email" value="" autocomplete="email"`, element.body, "what the merchant left empty is the customer's to fill")
	require.Contains(t, element.body, `"fields":["email"]`, "the element tells fidraq.js which details the customer types; a locked one is the merchant's own")
}

func TestAMissingOrBrokenSessionIsNotFound(t *testing.T) {
	a := newAPI(t, 30)

	for _, path := range []string{"/c/cs_short", "/c/" + publicid.Encode(publicid.Session, a.account.ID), "/c/pi_0000000000000000000000"} {
		got := a.visit(http.MethodGet, path, nil, nil)
		require.Equal(t, http.StatusNotFound, got.status, path)
		require.Contains(t, got.body, "This payment page isn&#39;t available", path)
		require.Contains(t, got.body, `class="fd-stray"`, path)
	}
}

func TestTheBanksReturnContinuesTheAttemptOnce(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	attempt := a.pay(cs, "tok-3ds", gatewaytest.ChallengeThenApprove)
	attemptID, err := publicid.Decode(publicid.Attempt, attempt.Id)
	require.NoError(t, err)

	got := a.visit(http.MethodPost, "/c/"+cs.Id+"/attempts/"+attempt.Id+"/return", nil, url.Values{"gatewayRecommendation": {"PROCEED"}})

	require.Equal(t, http.StatusOK, got.status)
	require.Equal(t, 1, a.fake.Continues(attemptID), "the return asks the gateway once and trusts nothing it was posted")
	require.Equal(t, 1, a.fake.Captures(attemptID))
	require.Contains(t, got.body, `data-target="/c/`+cs.Id+`"`, "opened as a whole page, the return goes back to the hosted page")
	require.Contains(t, got.header.Get("Content-Security-Policy"), "frame-ancestors 'self'", "the return runs inside the challenge window on our own page")
	paid, err := a.checkout.GetAttempt(a.asCustomer(a.secretOf(cs)), &checkoutpbv1.GetAttemptRequest{AttemptId: attempt.Id})
	require.NoError(t, err)
	require.Equal(t, checkoutpbv1.Attempt_SUCCEEDED, paid.State)

	again := a.visit(http.MethodGet, "/c/"+cs.Id+"/attempts/"+attempt.Id+"/return", nil, nil)
	require.Equal(t, http.StatusOK, again.status)
	require.Equal(t, 1, a.fake.Captures(attemptID), "a second return never captures twice")
}

func TestTheReturnDecidesFromTheGatewayNotFromWhatWasPosted(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	attempt := a.pay(cs, "tok-3ds-fails", gatewaytest.ChallengeFails)
	attemptID, err := publicid.Decode(publicid.Attempt, attempt.Id)
	require.NoError(t, err)

	got := a.visit(http.MethodPost, "/c/"+cs.Id+"/attempts/"+attempt.Id+"/return", nil, url.Values{"gatewayRecommendation": {"PROCEED"}, "result": {"SUCCESS"}})

	require.Equal(t, http.StatusOK, got.status)
	require.Equal(t, 0, a.fake.Captures(attemptID), "a forged PROCEED moves no money")
	failed, err := a.checkout.GetAttempt(a.asCustomer(a.secretOf(cs)), &checkoutpbv1.GetAttemptRequest{AttemptId: attempt.Id})
	require.NoError(t, err)
	require.Equal(t, checkoutpbv1.Attempt_FAILED, failed.State)
}

func TestAReturnOverTheLimitLeavesTheAttemptForTheCheckoutToContinue(t *testing.T) {
	a := newAPI(t, 1)
	cs := a.session()
	attempt := a.pay(cs, "tok-3ds", gatewaytest.ChallengeThenApprove)
	attemptID, err := publicid.Decode(publicid.Attempt, attempt.Id)
	require.NoError(t, err)

	got := a.visit(http.MethodPost, "/c/"+cs.Id+"/attempts/"+attempt.Id+"/return", map[string]string{"X-Forwarded-For": "212.26.0.9"}, url.Values{})

	require.Equal(t, http.StatusOK, got.status, "the page still tells the checkout the bank is done")
	require.Contains(t, got.body, `data-attempt="`+attempt.Id+`"`)
	require.Equal(t, 0, a.fake.Continues(attemptID))
	waiting, err := a.checkout.GetAttempt(a.asCustomer(a.secretOf(cs)), &checkoutpbv1.GetAttemptRequest{AttemptId: attempt.Id})
	require.NoError(t, err)
	require.Equal(t, checkoutpbv1.Attempt_PROCESSING, waiting.State, "the return is kept, nothing is decided without the gateway; the checkout continues it")
}

func TestAReturnForAnotherSessionsAttemptDoesNothing(t *testing.T) {
	a := newAPI(t, 30)
	mine := a.hostedSession()
	attempt := a.pay(mine, "tok-3ds", gatewaytest.ChallengeThenApprove)
	attemptID, err := publicid.Decode(publicid.Attempt, attempt.Id)
	require.NoError(t, err)
	other := a.hostedSession()

	got := a.visit(http.MethodPost, "/c/"+other.Id+"/attempts/"+attempt.Id+"/return", nil, url.Values{})

	require.Equal(t, http.StatusOK, got.status, "the page still tells the frame to refresh")
	require.Equal(t, 0, a.fake.Continues(attemptID))
}

func TestAFailedTryLeavesTheSharedPictureOpen(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	before := ogImage.FindStringSubmatch(a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=en", nil, nil).body)
	require.Len(t, before, 2)
	attempt := a.pay(cs, "tok-3ds-fails", gatewaytest.ChallengeFails)
	a.visit(http.MethodPost, "/c/"+cs.Id+"/attempts/"+attempt.Id+"/return", nil, url.Values{})
	failed, err := a.checkout.GetAttempt(a.asCustomer(a.secretOf(cs)), &checkoutpbv1.GetAttemptRequest{AttemptId: attempt.Id})
	require.NoError(t, err)
	require.Equal(t, checkoutpbv1.Attempt_FAILED, failed.State)

	after := ogImage.FindStringSubmatch(a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=en", nil, nil).body)

	require.Equal(t, before, after, "a checkout that can still be paid is shared as open, picture and all")
}

func TestCheckoutPagesAreRateLimited(t *testing.T) {
	a := newAPI(t, 2)
	cs := a.hostedSession()

	for range 2 {
		require.Equal(t, http.StatusOK, a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil).status)
	}
	refused := a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil)

	require.Equal(t, http.StatusTooManyRequests, refused.status)
	require.Contains(t, refused.body, "Too many tries from your network")
}

func TestARefusedFrameTellsTheMerchantsPageWhy(t *testing.T) {
	a := newAPI(t, 2)
	cs := a.hostedSession()
	for range 2 {
		a.visit(http.MethodGet, "/c/"+cs.Id+"/element", nil, nil)
	}

	busy := a.visit(http.MethodGet, "/c/"+cs.Id+"/element", nil, nil)
	open := newAPI(t, 30)
	missing := open.visit(http.MethodGet, "/c/cs_0000000000000000000000/element", nil, nil)
	top := open.visit(http.MethodGet, "/c/cs_0000000000000000000000", nil, nil)

	require.Equal(t, http.StatusTooManyRequests, busy.status)
	require.Contains(t, busy.body, `data-refused="too_many_requests"`, "the frame names the reason, so fidraq.js does not blame the merchant's domains")
	require.Contains(t, busy.header.Get("Content-Security-Policy"), "frame-ancestors *", "a refusal holds nothing, so any page that framed the element may show it")
	require.Empty(t, busy.header.Get("X-Frame-Options"))
	require.Contains(t, busy.body, "/assets/v1/refused.js")
	require.Equal(t, http.StatusNotFound, missing.status)
	require.Contains(t, missing.body, `data-refused="not_found"`)
	require.Equal(t, "DENY", top.header.Get("X-Frame-Options"), "a page opened on its own still refuses framing")
	require.NotContains(t, top.body, "data-refused")
}

func TestOneSessionCannotUseUpItsNetworksLimit(t *testing.T) {
	a := newAPI(t, 2)
	busy, other := a.hostedSession(), a.hostedSession()

	for _, ip := range []string{"212.26.0.1", "212.26.0.2"} {
		require.Equal(t, http.StatusOK, a.visit(http.MethodGet, "/c/"+busy.Id, map[string]string{"X-Forwarded-For": ip}, nil).status)
	}
	require.Equal(t, http.StatusTooManyRequests, a.visit(http.MethodGet, "/c/"+busy.Id, map[string]string{"X-Forwarded-For": "212.26.0.3"}, nil).status, "a session is limited whatever network it comes from")
	require.Equal(t, http.StatusOK, a.visit(http.MethodGet, "/c/"+other.Id, map[string]string{"X-Forwarded-For": "212.26.0.3"}, nil).status, "a refused session spent nothing from its network")
}

func TestTwoTabsGetTheActiveAttemptInTheErrorTheScriptReads(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	first := a.pay(cs, "tok-3ds", gatewaytest.ChallengeThenApprove)
	body, err := protojson.Marshal(attemptRequest(cs.PaymentIntent.Id, "tok-second"))
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost, a.url+"/fidraq.checkout.v1.CheckoutService/CreateAttempt", strings.NewReader(string(body)))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	for name, value := range a.customer(a.secretOf(cs), nil) {
		req.Header.Set(name, value)
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, res.Body.Close()) }()

	var got struct {
		Code    string `json:"code"`
		Details []struct {
			Type  string `json:"type"`
			Debug struct {
				Attempt struct {
					ID    string `json:"id"`
					State string `json:"state"`
				} `json:"attempt"`
			} `json:"debug"`
		} `json:"details"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
	require.Equal(t, "failed_precondition", got.Code)
	found := false
	for _, d := range got.Details {
		if d.Type == "fidraq.checkout.v1.ActiveAttempt" {
			found = true
			require.Equal(t, first.Id, d.Debug.Attempt.ID)
			require.Equal(t, "REQUIRES_ACTION", d.Debug.Attempt.State)
		}
	}
	require.True(t, found, "the element frame finds the other tab's attempt in this detail's JSON")
}

func (a *api) link(active bool) *paymentspbv1.PaymentLink {
	a.t.Helper()
	link, err := a.links.CreatePaymentLink(a.asMerchant(), &paymentspbv1.CreatePaymentLinkRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "5.000", CurrencyCode: "BHD", Description: "Gym month",
	})
	require.NoError(a.t, err)
	if !active {
		link, err = a.links.UpdatePaymentLink(a.asMerchant(), &paymentspbv1.UpdatePaymentLinkRequest{
			PaymentLinkId: link.Id, PaymentLink: &paymentspbv1.PaymentLink{}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"active"}},
		})
		require.NoError(a.t, err)
	}
	return link
}

func TestALinkPageIsTheCheckoutAndCreatesNothing(t *testing.T) {
	a := newAPI(t, 30)
	link := a.link(true)

	got := a.visit(http.MethodGet, "/l/"+link.Id+"?lang=ar", nil, nil)

	require.Equal(t, http.StatusOK, got.status)
	require.Contains(t, got.body, "Gym month")
	require.Contains(t, got.body, `<form class="pay" data-pay-form novalidate>`, "the link page is the checkout's own page")
	require.Contains(t, got.body, `<button class="button primary" type="submit" data-pay disabled>`, "Pay waits for the card form")
	require.Contains(t, got.body, "<noscript>", "without scripts the page says why there is no card form")
	require.NotContains(t, got.body, "<iframe", "no session yet, so no card form to load")
	require.Contains(t, got.body, `<div class="payment-element" data-payment-element data-placeholder><div class="element-placeholder" aria-hidden="true"><div class="field"><span class="label">البريد الإلكتروني</span>`, "the page is drawn at its final size from the first paint, with the details the link asks")
	require.Regexp(t, `<div class="cells">.*</div></div><div class="field"><span class="label">الاسم على البطاقة</span>`, got.body, "the name the link asks for is its own field under the card, as in the element")
	require.NotContains(t, got.body, "<input", "the placeholder takes nothing; the payment element does")
	require.NotContains(t, got.body, `method="post"`)
	data := got.data(t)
	require.Equal(t, "pay", data["screen"])
	require.Equal(t, "/l/"+link.Id+"?lang=ar", data["link"], "the page's script opens the link itself, in the language chosen")
	require.NotContains(t, data, "sessionId")
	require.NotContains(t, data, "clientSecret")
	require.Contains(t, got.body, `<meta property="og:title"`, "chat apps still get the link's preview")
	sessions, err := a.sessions.ListCheckoutSessions(a.asMerchant(), &paymentspbv1.ListCheckoutSessionsRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST,
	})
	require.NoError(t, err)
	require.Empty(t, sessions.CheckoutSessions, "a WhatsApp preview, which runs no script, never creates a session")
}

func TestALinkWhoseMerchantCannotTakeCardsSaysSoBeforeAnyoneTriesToPay(t *testing.T) {
	a := newAPI(t, 30)
	link := a.link(true)
	open := a.visit(http.MethodGet, "/l/"+link.Id, nil, nil)
	_, err := a.gateways.DeactivateGateway(a.asMerchant(), &gatewaypbv1.DeactivateGatewayRequest{GatewayId: publicid.Encode(publicid.Gateway, a.gateway.ID)})
	require.NoError(t, err)

	got := a.visit(http.MethodGet, "/l/"+link.Id, nil, nil)

	require.Equal(t, http.StatusOK, got.status)
	require.Contains(t, got.body, `<h1 class="status-title">Card payments aren&#39;t available right now</h1>`, "the page says what the checkout it would open says")
	require.NotContains(t, got.body, "data-pay-form", "no Pay button that cannot work")
	require.NotContains(t, got.body, "checkout-data", "no script that would try to open the link")
	require.Contains(t, got.body, `<meta property="og:title" content="Test mode: `+"\u2068"+`Card payments to `+"\u2068"+`Test Account`+"\u2069"+` aren&#39;t available right now`+"\u2069"+`">`, "the preview says so too")
	require.NotEqual(t, sharedImage(t, open), sharedImage(t, got), "the picture changes with it")

	_, err = a.gateways.ActivateGateway(a.asMerchant(), &gatewaypbv1.ActivateGatewayRequest{GatewayId: publicid.Encode(publicid.Gateway, a.gateway.ID)})
	require.NoError(t, err)
	again := a.visit(http.MethodGet, "/l/"+link.Id, nil, nil)
	require.Contains(t, again.body, "data-pay-form", "the link takes cards again once the gateway is back")
	require.Equal(t, sharedImage(t, open), sharedImage(t, again))
}

func (a *api) openLink(path string, headers map[string]string) (page, map[string]string) {
	a.t.Helper()
	got := a.visit(http.MethodPost, path, headers, nil)
	require.Equal(a.t, "application/json", got.header.Get("Content-Type"), "the page's script reads the answer")
	require.Equal(a.t, "no-store", got.header.Get("Cache-Control"), "an answer with a session's secret is never kept")
	var answer map[string]string
	require.NoError(a.t, json.Unmarshal([]byte(got.body), &answer))
	return got, answer
}

func TestOpeningALinkGivesThePageANewCheckoutThatAsksTheLinksDetails(t *testing.T) {
	a := newAPI(t, 30)
	link, err := a.links.CreatePaymentLink(a.asMerchant(), &paymentspbv1.CreatePaymentLinkRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "5.000", CurrencyCode: "BHD", Description: "Gym month",
		CustomerFields: &paymentspbv1.CustomerFields{Email: paymentspbv1.CustomerFields_OFF, Phone: paymentspbv1.CustomerFields_REQUIRED},
	})
	require.NoError(t, err)

	got, opened := a.openLink("/l/"+link.Id+"?lang=ar", nil)

	require.Equal(t, http.StatusOK, got.status)
	session := opened["sessionId"]
	require.True(t, strings.HasPrefix(session, "cs_"))
	require.True(t, strings.HasPrefix(opened["clientSecret"], session+"_secret_"), "the page drives fidraq.js with the new session's secret")
	require.True(t, strings.HasPrefix(opened["key"], "pk_test_"))
	require.Equal(t, "/c/"+session+"?lang=ar", opened["url"], "the address the page moves to keeps the language the customer chose")
	require.Equal(t, "/c/"+session+"?lang=en", opened["otherLanguage"], "the language switch stays on this checkout instead of opening the link again")
	require.Equal(t, "/c/"+session+"/element?lang=ar&theme=device", opened["element"], "the card form follows the device's light or dark look, as on the checkout")

	reloaded := a.visit(http.MethodGet, opened["url"], nil, nil)
	require.Equal(t, http.StatusOK, reloaded.status)
	require.Equal(t, session, reloaded.data(t)["sessionId"], "a reload lands on the same session")
	require.Equal(t, opened["clientSecret"], reloaded.data(t)["clientSecret"])
	element := a.visit(http.MethodGet, "/c/"+session+"/element", nil, nil)
	require.Regexp(t, `name="phone" value="" autocomplete="tel" dir="ltr" required`, element.body, "the link's own choice of details is asked in the element")
	require.Regexp(t, `<option value="BH" data-dial="973" selected>\+973</option>`, element.body, "a dinar link's phone box starts at Bahrain")
	require.NotContains(t, element.body, `name="email"`)
	require.Contains(t, element.body, `"phoneScript":"/assets/v1/phone.js"`, "the picker's script comes after load, only where a phone is asked")
}

func TestAPhoneTheMerchantGaveShowsItsOwnCountryLocked(t *testing.T) {
	a := newAPI(t, 30)
	for e164, want := range map[string][2]string{
		"+966501234567": {"SA", "50 123 4567"},
		"+14165550123":  {"CA", "416-555-0123"},
		"+80012345678":  {"", "+80012345678"},
	} {
		cs, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
			AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "3.000", CurrencyCode: "BHD", Description: "Delivery",
			CustomerDetails: &paymentspbv1.CustomerDetails{Phone: e164},
			CustomerFields:  &paymentspbv1.CustomerFields{Phone: paymentspbv1.CustomerFields_REQUIRED},
			Ttl:             durationpb.New(time.Hour),
		})
		require.NoError(t, err)
		element := a.visit(http.MethodGet, "/c/"+cs.Id+"/element", nil, nil).body
		require.Regexp(t, `name="phone" value="`+regexp.QuoteMeta(want[1])+`" readonly data-locked`, element, e164)
		if want[0] != "" {
			require.Regexp(t, `name="phone_country" aria-label="Country code" dir="ltr" autocomplete="tel-country-code" disabled [^>]*><option value="`+want[0]+`"`, element, "%s: a fixed number shows its own country, locked like the number", e164)
		}
		require.Contains(t, element, `"phoneScript":"/assets/v1/phone.js"`, "a locked number still loads its flag")
	}
}

func TestALinkWithNoGatewayTellsThePayerNotTheMerchant(t *testing.T) {
	a := newAPI(t, 30)
	link := a.link(true)
	_, err := a.gateways.DeactivateGateway(a.asMerchant(), &gatewaypbv1.DeactivateGatewayRequest{GatewayId: publicid.Encode(publicid.Gateway, a.gateway.ID)})
	require.NoError(t, err)

	got, opened := a.openLink("/l/"+link.Id, nil)

	require.Equal(t, http.StatusConflict, got.status)
	require.Contains(t, opened["error"], "can't accept card payments at the moment")
	require.NotContains(t, opened["error"], "gateway", "a payer is never told to set up a gateway")
	require.Empty(t, opened["sessionId"])
}

func TestALinkOpensOnlyFromItsOwnPage(t *testing.T) {
	a := newAPI(t, 30)
	link := a.link(true)

	for name, headers := range map[string]map[string]string{
		"other origin":     {"Origin": "https://evil.example"},
		"cross-site fetch": {"Sec-Fetch-Site": "cross-site"},
	} {
		got, opened := a.openLink("/l/"+link.Id, headers)
		require.Equal(t, http.StatusForbidden, got.status, name)
		require.Empty(t, opened["sessionId"], name)
	}
	got, _ := a.openLink("/l/"+link.Id, map[string]string{"Origin": "https://checkout.fidraq.test"})
	require.Equal(t, http.StatusOK, got.status)
	got, _ = a.openLink("/l/"+link.Id, map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"})
	require.Equal(t, http.StatusOK, got.status, "a browser that sends Sec-Fetch-Site is trusted on it, whatever its Origin says")
}

func TestAnInactiveLinkSaysSo(t *testing.T) {
	a := newAPI(t, 30)
	link := a.link(false)

	got := a.visit(http.MethodGet, "/l/"+link.Id, nil, nil)

	require.Contains(t, got.body, "This payment link isn&#39;t available")
	require.NotContains(t, got.body, "data-pay-form")
	require.NotContains(t, got.body, "checkout-data", "nothing on the page tries to open it")
	refused, opened := a.openLink("/l/"+link.Id, nil)
	require.Equal(t, http.StatusConflict, refused.status, "a page opened before the link was turned off is refused too")
	require.NotEmpty(t, opened["error"])
	require.Empty(t, opened["sessionId"])
}

func TestOpeningLinksIsLimitedPerNetwork(t *testing.T) {
	a := newAPI(t, 2)
	link := a.link(true)

	for range 2 {
		got, _ := a.openLink("/l/"+link.Id, nil)
		require.Equal(t, http.StatusOK, got.status)
	}
	refused, opened := a.openLink("/l/"+link.Id, nil)

	require.Equal(t, http.StatusTooManyRequests, refused.status)
	require.Contains(t, opened["error"], "Too many tries from your network")
	require.Empty(t, opened["sessionId"])
}

func TestAssetsKeepOneAddressPerMajorVersion(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	got := a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil)
	require.Contains(t, got.body, `<script src="/assets/v1/hosted.js"`, "a page from any release finds its script on any pod during a rolling deploy")

	asset := a.visit(http.MethodGet, "/assets/v1/element.js", nil, nil)

	require.Equal(t, http.StatusOK, asset.status)
	require.Equal(t, "text/javascript; charset=utf-8", asset.header.Get("Content-Type"))
	require.Equal(t, "no-cache", asset.header.Get("Cache-Control"), "browsers revalidate, so a new release reaches them at once")
	require.Empty(t, asset.header.Get("Content-Language"), "a script is the same in every language")
	require.Equal(t, []string{"Accept-Encoding"}, asset.header.Values("Vary"))
	require.Equal(t, "en", a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil).header.Get("Content-Language"), "pages still say their language")

	page := a.visit(http.MethodGet, "/assets/v1/checkout.css", nil, nil)
	card := a.visit(http.MethodGet, "/assets/v1/element.css", nil, nil)
	require.Equal(t, "text/css; charset=utf-8", card.header.Get("Content-Type"))
	require.Contains(t, card.body, ".slot {")
	require.NotContains(t, card.body, ".button {", "the card frame does not download the page's styles")
	require.Contains(t, page.body, ".button {")
	require.NotContains(t, page.body, ".slot {", "the page does not download the card frame's styles")
	require.Contains(t, page.body, ".cells .expiry {", "the page and the card frame draw the card block from one set of rules, so the page's placeholder is the frame's exact shape")
	require.Contains(t, card.body, ".cells .expiry {")
	require.Contains(t, got.body, `href="/assets/v1/checkout.css"`)
	require.Contains(t, a.visit(http.MethodGet, "/c/"+cs.Id+"/element", nil, nil).body, `<link rel="stylesheet" href="/assets/v1/element.css">`)
	require.Contains(t, asset.body, "CheckoutService")
	etag := asset.header.Get("ETag")
	require.NotEmpty(t, etag)

	again := a.visit(http.MethodGet, "/assets/v1/element.js", map[string]string{"If-None-Match": etag}, nil)
	require.Equal(t, http.StatusNotModified, again.status, "an unchanged script costs a 304, not a download")
	require.Empty(t, again.body)
	require.Equal(t, http.StatusNotFound, a.visit(http.MethodGet, "/assets/v1/missing.js", nil, nil).status)
}

func TestTheReturnPageRemembersTheAttemptCameBack(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	attempt := a.pay(cs, "tok-3ds", gatewaytest.ChallengeThenApprove)

	got := a.visit(http.MethodGet, "/c/"+cs.Id+"/attempts/"+attempt.Id+"/return", nil, nil)

	require.Contains(t, got.body, `data-session="`+cs.Id+`"`, "the return script knows which checkout the attempt belongs to")
	require.Contains(t, got.body, `data-attempt="`+attempt.Id+`"`, "the return script records the attempt for the checkout, framed or not")
}

func TestHomeSumsUpTodayInTheViewersZone(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	a.pay(cs, "tok-home", gatewaytest.Approve)

	got, err := a.activity.GetActivitySummary(a.asMerchant(), &activitypbv1.GetActivitySummaryRequest{AccountId: a.accountID(), Environment: activitypbv1.Environment_TEST, TimeZone: "Pacific/Kiritimati"})
	require.NoError(t, err)
	require.Equal(t, "Pacific/Kiritimati", got.TimeZone)
	require.Len(t, got.Currencies, 1)
	bhd := got.Currencies[0]
	require.Equal(t, "BHD", bhd.CurrencyCode)
	require.Equal(t, cs.PaymentIntent.Amount, bhd.TodayAmount, "amounts are plain decimals with the currency's places")
	require.Equal(t, int32(1), bhd.TodayCount)
	require.Len(t, bhd.TodayHourlyAmounts, 24)
	require.Len(t, bhd.YesterdayHourlyAmounts, 24)
	require.Equal(t, "0.000", bhd.YesterdayAmount)
	kiritimati, err := time.LoadLocation("Pacific/Kiritimati")
	require.NoError(t, err)
	hour := time.Now().In(kiritimati).Hour()
	require.Equal(t, cs.PaymentIntent.Amount, bhd.TodayHourlyAmounts[hour], "the payment sits in this hour on the viewer's clock")

	_, err = a.activity.GetActivitySummary(a.asArabicMerchant(), &activitypbv1.GetActivitySummaryRequest{AccountId: a.accountID(), Environment: activitypbv1.Environment_TEST, TimeZone: "Riyadh"})
	problem := explain(t, err)
	require.Equal(t, connect.CodeInvalidArgument, problem.code)
	require.Equal(t, "TIME_ZONE_UNKNOWN", problem.reason)
	require.Contains(t, problem.localized, "Riyadh ليست منطقة زمنية معروفة")

	_, err = a.activity.GetActivitySummary(a.asMerchant(), &activitypbv1.GetActivitySummaryRequest{AccountId: a.accountID(), Environment: activitypbv1.Environment_TEST})
	require.Equal(t, "FIELD_REQUIRED", explain(t, err).reason)
}

func TestASharedCheckoutLinkPreviewsTheBusinessAndAmountButNoCustomer(t *testing.T) {
	a := newAPI(t, 30)
	cs, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, UiMode: paymentspbv1.CheckoutSession_HOSTED_PAGE,
		Amount: "12.500", CurrencyCode: "BHD", Description: "Order 1001",
		CustomerDetails: &paymentspbv1.CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com", Phone: "+966501234567"},
	})
	require.NoError(t, err)

	english := a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=en", nil, nil)
	arabic := a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=ar", nil, nil)
	element := a.visit(http.MethodGet, "/c/"+cs.Id+"/element", nil, nil)

	require.Regexp(t, `<meta property="og:title" content="Test mode: [^"]*Pay [^"]*12\.500 BHD[^"]* to [^"]*Test Account[^"]*">`, english.body)
	require.Contains(t, english.body, `<meta property="og:description" content="Order 1001">`)
	require.Contains(t, english.body, `<meta property="og:site_name" content="Test Account">`)
	require.Regexp(t, `<meta property="og:title" content="وضع الاختبار: [^"]*ادفع [^"]+ إلى [^"]*Test Account[^"]*">`, arabic.body)
	require.Contains(t, arabic.body, `<meta property="og:locale" content="ar_SA">`)
	for _, page := range []string{english.body, arabic.body} {
		head := page[:strings.Index(page, "</head>")]
		for _, private := range []string{"Saleh", "abualbaqa.alrundi@example.com", "501234567"} {
			require.NotContains(t, head, private, "a link preview shows no customer details")
		}
	}
	require.NotContains(t, element.body, "og:title", "the card frame is never shared")

	found := regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`).FindStringSubmatch(english.body)
	require.Len(t, found, 2, "a checkout sent in a chat shows its picture too")
	image, err := url.Parse(html.UnescapeString(found[1]))
	require.NoError(t, err)
	require.Equal(t, "https://checkout.fidraq.test/c/"+cs.Id+"/image.png", image.Scheme+"://"+image.Host+image.Path)
	got := a.visit(http.MethodGet, image.RequestURI(), nil, nil)
	require.Equal(t, http.StatusOK, got.status)
	require.Equal(t, "image/png", got.header.Get("Content-Type"))
	_, err = png.Decode(strings.NewReader(got.body))
	require.NoError(t, err)

	head := a.visit(http.MethodHead, image.RequestURI(), nil, nil)
	require.Equal(t, http.StatusOK, head.status)
	require.Empty(t, head.body)
	require.Equal(t, got.header.Get("Content-Length"), head.header.Get("Content-Length"))

	_, err = a.sessions.CancelCheckoutSession(a.asMerchant(), &paymentspbv1.CancelCheckoutSessionRequest{CheckoutSessionId: cs.Id})
	require.NoError(t, err)
	canceled := regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`).FindStringSubmatch(a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=en", nil, nil).body)
	require.Len(t, canceled, 2)
	require.NotEqual(t, found[1], canceled[1], "a canceled checkout gets a new picture that says so")
	stale := a.visit(http.MethodGet, image.RequestURI(), map[string]string{"If-None-Match": got.header.Get("ETag")}, nil)
	require.Equal(t, http.StatusOK, stale.status, "the old picture is not confirmed once the checkout changed")
	require.NotEqual(t, got.header.Get("ETag"), stale.header.Get("ETag"))

	missing := a.visit(http.MethodGet, "/c/cs_nothing/image.png", nil, nil)
	require.Equal(t, http.StatusNotFound, missing.status)
	require.Equal(t, "text/plain; charset=utf-8", missing.header.Get("Content-Type"), "a picture address never answers with a web page")
}

var ogImage = regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`)

func sharedImage(t *testing.T, p page) string {
	t.Helper()
	found := ogImage.FindStringSubmatch(p.body)
	require.Len(t, found, 2, "the page names its picture for chat apps")
	return html.UnescapeString(found[1])
}

func TestAPaidCheckoutsPreviewSaysItWasPaid(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.hostedSession()
	before := sharedImage(t, a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=en", nil, nil))

	a.pay(cs, "tok-shared", gatewaytest.Approve)

	english := a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=en", nil, nil)
	arabic := a.visit(http.MethodGet, "/c/"+cs.Id+"?lang=ar", nil, nil)
	after := sharedImage(t, english)
	require.NotEqual(t, before, after, "paying changes the picture's address, so anyone sharing the page afterwards gets the paid picture")
	require.Contains(t, english.body, `<meta property="og:title" content="Test mode: `+"\u2068\u2068"+`12.500 BHD`+"\u2069"+` paid to `+"\u2068"+`Test Account`+"\u2069\u2069"+`">`)
	require.Contains(t, arabic.body, `<meta property="og:title" content="وضع الاختبار: `+"\u2068"+`تم دفع `+"\u2068"+`12.500 د.ب.`)
	require.Contains(t, english.body, `<meta property="og:description" content="Order 1001">`, "the paid preview still says what was bought")
	address, err := url.Parse(after)
	require.NoError(t, err)
	got := a.visit(http.MethodGet, address.RequestURI(), nil, nil)
	require.Equal(t, http.StatusOK, got.status)
	_, err = png.Decode(strings.NewReader(got.body))
	require.NoError(t, err)
}

func TestTheMerchantChoosesWhichDetailsTheCheckoutAsksFor(t *testing.T) {
	a := newAPI(t, 30)
	create := func(fields *paymentspbv1.CustomerFields) *paymentspbv1.CheckoutSession {
		cs, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
			AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, UiMode: paymentspbv1.CheckoutSession_HOSTED_PAGE,
			Amount: "3.000", CurrencyCode: "BHD", Description: "Delivery", CustomerFields: fields,
		})
		require.NoError(t, err)
		return cs
	}
	lean := create(nil)
	delivery := create(&paymentspbv1.CustomerFields{Phone: paymentspbv1.CustomerFields_REQUIRED, Email: paymentspbv1.CustomerFields_OPTIONAL})

	leanPage := a.visit(http.MethodGet, "/c/"+lean.Id+"/element", nil, nil).body
	deliveryPage := a.visit(http.MethodGet, "/c/"+delivery.Id+"/element", nil, nil).body

	require.Contains(t, leanPage, ">Email</label>")
	require.Contains(t, leanPage, "Name on card")
	require.NotContains(t, leanPage, `name="phone"`)
	require.NotContains(t, leanPage, `class="pill"`, "the lean page asks only for what it needs")
	require.Regexp(t, `name="phone" value="" autocomplete="tel" dir="ltr" required aria-describedby="phone-error"`, deliveryPage)
	require.Regexp(t, `name="email" value="" autocomplete="email" dir="ltr" aria-describedby="email-error" autocorrect="off" maxlength="320" spellcheck="false" id="field-email">\s*<span class="pill" aria-hidden="true">Optional`, deliveryPage)
	require.Contains(t, leanPage, `type="email" name="email" value="" autocomplete="email" dir="ltr" required aria-describedby="email-error" autocorrect="off" maxlength="320" spellcheck="false"`, "browsers offer the saved email and phones do not correct it")
	require.Contains(t, leanPage, `type="text" name="name" value="" autocomplete="cc-name" dir="auto" required aria-describedby="name-error" autocapitalize="words" autocorrect="off" maxlength="100" spellcheck="false"`, "the name on the card fills with the saved card and is never corrected")
	require.Equal(t, paymentspbv1.CustomerFields_REQUIRED, delivery.CustomerFields.Phone)
	require.Equal(t, paymentspbv1.CustomerFields_REQUIREMENT_UNSPECIFIED, lean.CustomerFields.Phone)

	tries := 0
	pay := func(cs *paymentspbv1.CheckoutSession, customer *checkoutpbv1.CustomerDetails) error {
		tries++
		token := "tok-fields-" + string(rune('a'+tries))
		r := attemptRequest(cs.PaymentIntent.Id, token)
		r.CustomerDetails = customer
		a.fake.WillForToken(token, gatewaytest.Approve)
		_, err := a.checkout.CreateAttempt(a.asCustomer(a.secretOf(cs)), r)
		return err
	}
	noEmail := explain(t, pay(lean, &checkoutpbv1.CustomerDetails{Name: "Saleh Al-Rundi", Phone: "+966501234567"}))
	require.Equal(t, "CUSTOMER_EMAIL_REQUIRED", noEmail.reason, "by default the email is asked for and a phone does not stand in for it")
	require.Len(t, noEmail.violations, 1)
	require.Equal(t, "customer_details.email", noEmail.violations[0].GetField())
	twoLines := explain(t, pay(lean, &checkoutpbv1.CustomerDetails{Name: "Saleh\nAl-Rundi", Email: "abualbaqa.alrundi@example.com"}))
	require.Equal(t, "TEXT_NOT_ONE_LINE", twoLines.reason)
	require.Len(t, twoLines.violations, 1)
	require.Equal(t, "customer_details.name", twoLines.violations[0].GetField(), "a name on two lines is refused on the name box, like any other name problem")
	require.Equal(t, "CUSTOMER_NAME_REQUIRED", explain(t, pay(lean, &checkoutpbv1.CustomerDetails{Email: "abualbaqa.alrundi@example.com"})).reason)
	require.Equal(t, "CUSTOMER_PHONE_REQUIRED", explain(t, pay(delivery, &checkoutpbv1.CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com"})).reason)
	require.NoError(t, pay(delivery, &checkoutpbv1.CustomerDetails{Name: "Saleh Al-Rundi", Phone: "+966501234567"}))

	short := attemptRequest(lean.PaymentIntent.Id, "tok-fields-short")
	short.CustomerDetails = &checkoutpbv1.CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com", Phone: "05012"}
	_, err := a.checkout.CreateAttempt(a.asArabicCustomer(a.secretOf(lean)), short)
	refused := explain(t, err)
	require.Equal(t, "PHONE_INVALID", refused.reason)
	require.Equal(t, "ar", refused.locale)
	require.Len(t, refused.violations, 1, "the error names the box to fix")
	require.Equal(t, "customer_details.phone", refused.violations[0].GetField())
	require.Equal(t, "PHONE_INVALID", refused.violations[0].GetReason())
	require.Equal(t, refused.localized, refused.violations[0].GetLocalizedMessage().GetMessage())
	require.Contains(t, refused.violations[0].GetDescription(), "country code")

	local := attemptRequest(lean.PaymentIntent.Id, "tok-fields-local")
	local.CustomerDetails = &checkoutpbv1.CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com", Phone: "3600 1234"}
	a.fake.WillForToken("tok-fields-local", gatewaytest.Approve)
	_, err = a.checkout.CreateAttempt(a.asCustomer(a.secretOf(lean)), local)
	require.NoError(t, err)
	paid, err := a.sessions.GetCheckoutSession(a.asMerchant(), &paymentspbv1.GetCheckoutSessionRequest{CheckoutSessionId: lean.Id})
	require.NoError(t, err)
	require.Equal(t, "+97336001234", paid.PaymentIntent.CustomerDetails.GetPhone(), "a Bahraini dinar checkout reads a local number as Bahraini and keeps the full number")
}

func TestASharedPaymentLinkShowsAPictureOfWhatItAsksFor(t *testing.T) {
	a := newAPI(t, 30)
	link := a.link(true)

	shown := a.visit(http.MethodGet, "/l/"+link.Id+"?lang=ar", nil, nil)
	require.Equal(t, "max-age=31536000", shown.header.Get("Strict-Transport-Security"), "every address is https, so browsers are told to stay on it")
	found := regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`).FindStringSubmatch(shown.body)
	require.Len(t, found, 2, "the page names its picture for chat apps")
	image, err := url.Parse(html.UnescapeString(found[1]))
	require.NoError(t, err)
	require.Equal(t, "https", image.Scheme, "chat apps only fetch pictures by a full https address")
	require.Equal(t, "checkout.fidraq.test", image.Host)
	require.Equal(t, "ar", image.Query().Get("lang"), "the picture speaks the page's language")
	require.Contains(t, shown.body, `<meta name="twitter:card" content="summary_large_image">`)

	got := a.visit(http.MethodGet, image.RequestURI(), nil, nil)
	require.Equal(t, http.StatusOK, got.status)
	require.Equal(t, "image/png", got.header.Get("Content-Type"))
	picture, err := png.Decode(strings.NewReader(got.body))
	require.NoError(t, err)
	require.NotEmpty(t, image.Query().Get("v"), "the address changes when the picture does")
	require.Equal(t, [2]int{2400, 1260}, [2]int{picture.Bounds().Dx(), picture.Bounds().Dy()}, "twice 1200 by 630, sharp on dense screens")
	require.Contains(t, shown.body, `<meta property="og:image:width" content="2400">`, "the page says the size the picture really is")
	require.Contains(t, shown.body, `<meta property="og:image:height" content="1260">`)
	require.Less(t, len(got.body), 300*1024)

	again := a.visit(http.MethodGet, image.RequestURI(), map[string]string{"If-None-Match": got.header.Get("ETag")}, nil)
	require.Equal(t, http.StatusNotModified, again.status, "a chat app asking again gets a short answer")

	ended := a.link(false)
	endedPage := a.visit(http.MethodGet, "/l/"+ended.Id, nil, nil)
	endedImage := regexp.MustCompile(`<meta property="og:image" content="([^"]+)">`).FindStringSubmatch(endedPage.body)
	require.Len(t, endedImage, 2, "a link that ended still has a picture, saying so")
	require.NotEqual(t, image.Query().Get("v"), html.UnescapeString(endedImage[1]))
}

func TestAnswersThatAreDataCanNeverBeShownAsAPage(t *testing.T) {
	a := newAPI(t, 30)
	session := a.hostedSession()
	const (
		api       = "api.fidraq.test"
		checkout  = "checkout.fidraq.test"
		dashboard = "dashboard.fidraq.test"
	)
	type call struct{ name, method, host, path string }
	data := []call{
		{"the public API", http.MethodGet, api, "/v1/paymentIntents"},
		{"a Connect call, which the API host does not take", http.MethodPost, api, paymentsv1connect.PaymentIntentServiceListPaymentIntentsProcedure},
		{"the root of the API", http.MethodGet, api, "/"},
		{"an unknown address on the API", http.MethodGet, api, "/nothing-here"},
		{"a payment update", http.MethodPost, api, "/v1/gateways/gw_unknown/notifications"},
		{"the dashboard API", http.MethodPost, dashboard, dashboardAPIPath + workspacev1connect.WorkspaceServiceGetWorkspaceProcedure},
		{"the checkout API", http.MethodPost, checkout, checkoutv1connect.CheckoutServiceGetCheckoutProcedure},
		{"opening a payment link", http.MethodPost, checkout, "/l/plink_0000000000000000000000"},
	}
	files := []call{
		{"a stylesheet", http.MethodGet, checkout, "/assets/v1/checkout.css"},
		{"fidraq.js", http.MethodGet, checkout, "/v1/fidraq.js"},
		{"a link preview picture", http.MethodGet, checkout, "/c/" + session.Id + "/image.png"},
		{"the health check", http.MethodGet, api, "/health"},
	}
	for layout, router := range map[string]http.Handler{"one host": BuildRouter(a.deps), "three hosts": a.split()} {
		answer := func(c call) http.Header {
			req := httptest.NewRequest(c.method, c.path, strings.NewReader("{}"))
			req.Host = c.host
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Forwarded-For", "212.26.0.1")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			return rec.Header()
		}
		for _, c := range data {
			h, name := answer(c), layout+", "+c.name
			require.Contains(t, h.Get("Content-Type"), "json", name)
			require.Equal(t, "default-src 'none'; frame-ancestors 'none'", h.Get("Content-Security-Policy"), "%s: a browser that opens the answer runs and loads nothing", name)
			require.Equal(t, "DENY", h.Get("X-Frame-Options"), name)
			require.Equal(t, "nosniff", h.Get("X-Content-Type-Options"), name)
			require.Equal(t, "no-referrer", h.Get("Referrer-Policy"), name)
			require.Equal(t, "same-origin", h.Get("Cross-Origin-Resource-Policy"), "%s: another site cannot pull the answer in as a script or a picture", name)
			require.Equal(t, "no-store", h.Get("Cache-Control"), "%s: no browser or proxy keeps payment data", name)
			require.Equal(t, "max-age=31536000", h.Get("Strict-Transport-Security"), name)
		}
		for _, c := range files {
			h, name := answer(c), layout+", "+c.name
			require.Equal(t, "nosniff", h.Get("X-Content-Type-Options"), "%s: a browser never guesses another type for it", name)
			require.NotEqual(t, "no-store", h.Get("Cache-Control"), "%s: the rule for data never reaches files a browser may keep", name)
			require.NotEqual(t, "same-origin", h.Get("Cross-Origin-Resource-Policy"), "%s: shops and link previews load it from other sites", name)
		}
		outside := httptest.NewRequest(http.MethodGet, "/v1/paymentIntents", nil)
		outside.Host = "elsewhere.test"
		rec := httptest.NewRecorder()
		a.split().ServeHTTP(rec, outside)
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"), "%s: an unknown host", layout)
	}
}
