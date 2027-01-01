package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	checkoutpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

func (a *api) addDomain(name string, env paymentspbv1.Environment) *paymentspbv1.PaymentMethodDomain {
	a.t.Helper()
	d, err := a.domains.CreatePaymentMethodDomain(a.asMerchant(), &paymentspbv1.CreatePaymentMethodDomainRequest{
		AccountId:           a.accountID(),
		Environment:         env,
		PaymentMethodDomain: &paymentspbv1.PaymentMethodDomain{DomainName: name},
	})
	require.NoError(a.t, err)
	return d
}

func (a *api) embeddedSession() *paymentspbv1.CheckoutSession {
	a.t.Helper()
	return a.sessionIn(paymentspbv1.CheckoutSession_EMBEDDED_PAGE, "https://shop.example/thanks?session={CHECKOUT_SESSION_ID}")
}

func frameAncestors(p page) string {
	for _, part := range strings.Split(p.header.Get("Content-Security-Policy"), ";") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(part), "frame-ancestors "); ok {
			return value
		}
	}
	return ""
}

func TestOnlyTheClientSecretOpensACheckout(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.session()
	get := func(token string) error {
		_, err := a.checkout.GetCheckout(a.asCustomer(token), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
		return err
	}
	other := a.session()
	_, mac, _ := strings.Cut(other.ClientSecret, "_secret_")

	require.NoError(t, get(cs.ClientSecret))
	for name, token := range map[string]string{
		"the bare session id, which merchants log and send around": cs.Id,
		"another session's signature on this id":                   cs.Id + "_secret_" + mac,
		"a secret with its last character changed":                 cs.ClientSecret[:len(cs.ClientSecret)-1] + "x",
	} {
		got := explain(t, get(token))
		require.Equal(t, connect.CodeUnauthenticated, got.code, name)
		require.Equal(t, "SESSION_TOKEN_INVALID", got.reason, name)
	}
	_, err := a.checkout.GetCheckout(a.asCustomer(other.ClientSecret), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.Equal(t, connect.CodeNotFound, code(t, err), "one session's secret never reaches another session")
}

func TestBrowsersReachTheCheckoutAPIOnlyFromFidraqsOwnPages(t *testing.T) {
	a := newAPI(t, 30)
	a.addDomain("shop.example", paymentspbv1.Environment_TEST)
	cs := a.session()
	from := func(origin string) error {
		ctx := with(a.ctx, a.customer(cs.ClientSecret, map[string]string{"Origin": origin}))
		_, err := a.checkout.GetCheckout(ctx, &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
		return err
	}

	require.NoError(t, from("https://checkout.fidraq.test"), "the element frame calls from our own origin")
	got := explain(t, from("https://shop.example"))
	require.Equal(t, connect.CodePermissionDenied, got.code, "even a registered site goes through the element frame, never straight to the API")
	require.Equal(t, "ORIGIN_NOT_ALLOWED", got.reason)
	require.Equal(t, connect.CodePermissionDenied, code(t, from("https://thief.example")))
	require.NoError(t, a.checkoutCall(cs.ClientSecret), "a server holding the secret works without an Origin, like any API client")
}

func (a *api) checkoutCall(secret string) error {
	_, err := a.checkout.GetCheckout(a.asCustomer(secret), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: strings.SplitN(secret, "_secret_", 2)[0]})
	return err
}

func TestEachModeHasItsOwnPage(t *testing.T) {
	a := newAPI(t, 30)
	hosted, embedded, elements := a.hostedSession(), a.embeddedSession(), a.session()

	require.Equal(t, http.StatusOK, a.visit(http.MethodGet, "/c/"+hosted.Id, nil, nil).status)
	require.Equal(t, http.StatusNotFound, a.visit(http.MethodGet, "/e/"+hosted.Id, nil, nil).status)
	require.Equal(t, http.StatusOK, a.visit(http.MethodGet, "/e/"+embedded.Id, nil, nil).status)
	require.Equal(t, http.StatusNotFound, a.visit(http.MethodGet, "/c/"+embedded.Id, nil, nil).status, "an embedded session never opens as a page anyone with its id can load")
	require.Equal(t, http.StatusNotFound, a.visit(http.MethodGet, "/c/"+elements.Id, nil, nil).status)
	require.Equal(t, http.StatusNotFound, a.visit(http.MethodGet, "/e/"+elements.Id, nil, nil).status)

	framed := a.visit(http.MethodGet, "/e/"+embedded.Id, nil, nil)
	page := framed.data(t)
	require.Nil(t, page["clientSecret"], "the embedded page gets its secret from fidraq.js on the merchant's page, never from its URL")
	require.Equal(t, true, page["embedded"])
	require.NotContains(t, framed.body, "<iframe", "a frame inside the merchant's frame starts before the stylesheet and Chromium lays the page out unstyled, so the script adds the card form")
	require.Equal(t, "/c/"+embedded.Id+"/element?lang=en", page["element"])
	element := a.visit(http.MethodGet, "/c/"+elements.Id+"/element", nil, nil)
	require.NotContains(t, element.body, elements.ClientSecret[len(elements.Id):], "the element frame waits for its secret from the parent")
}

func TestOnlyRegisteredDomainsCanFrameTheCheckout(t *testing.T) {
	a := newAPI(t, 30)
	embedded, elements := a.embeddedSession(), a.session()

	require.Equal(t, "'none'", frameAncestors(a.visit(http.MethodGet, "/e/"+embedded.Id, nil, nil)), "closed until the merchant adds a domain")
	require.Equal(t, "'none'", frameAncestors(a.visit(http.MethodGet, "/c/"+elements.Id+"/element", nil, nil)))
	require.Equal(t, "'self'", frameAncestors(a.visit(http.MethodGet, "/c/"+embedded.Id+"/element", nil, nil)), "inside the embedded page only")

	shop := a.addDomain("shop.example", paymentspbv1.Environment_TEST)
	a.addDomain("localhost", paymentspbv1.Environment_TEST)
	a.addDomain("live.example", paymentspbv1.Environment_LIVE)

	embeddedPage := a.visit(http.MethodGet, "/e/"+embedded.Id, nil, nil)
	require.Equal(t, http.StatusOK, embeddedPage.status, embeddedPage.body)
	require.Equal(t, "http://localhost:* https://localhost:* https://shop.example", frameAncestors(embeddedPage), "live domains never count in test mode")
	require.Empty(t, embeddedPage.header.Get("X-Frame-Options"), "X-Frame-Options cannot name sites; the policy decides")
	require.Equal(t, "'self' http://localhost:* https://localhost:* https://shop.example", frameAncestors(a.visit(http.MethodGet, "/c/"+embedded.Id+"/element", nil, nil)))
	require.Equal(t, "http://localhost:* https://localhost:* https://shop.example", frameAncestors(a.visit(http.MethodGet, "/c/"+elements.Id+"/element", nil, nil)))
	require.Equal(t, "http://localhost:* https://localhost:* https://shop.example", frameAncestors(a.visit(http.MethodGet, "/c/"+elements.Id+"/challenge", nil, nil)), "the bank's window opens over the merchant's page")

	_, err := a.domains.UpdatePaymentMethodDomain(a.asMerchant(), &paymentspbv1.UpdatePaymentMethodDomainRequest{
		PaymentMethodDomainId: shop.Id,
		PaymentMethodDomain:   &paymentspbv1.PaymentMethodDomain{Enabled: proto.Bool(false)},
		UpdateMask:            &fieldmaskpb.FieldMask{Paths: []string{"enabled"}},
	})
	require.NoError(t, err)
	require.Equal(t, "http://localhost:* https://localhost:*", frameAncestors(a.visit(http.MethodGet, "/c/"+elements.Id+"/element", nil, nil)), "a turned off domain stops framing at once")
}

func TestTheBanksReturnSendsAFramedCustomerBackToTheMerchant(t *testing.T) {
	for name, c := range map[string]struct {
		mode      paymentspbv1.CheckoutSession_UiMode
		ancestors string
	}{
		"embedded": {paymentspbv1.CheckoutSession_EMBEDDED_PAGE, "'self' https://shop.example"},
		"elements": {paymentspbv1.CheckoutSession_ELEMENTS, "https://shop.example"},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAPI(t, 30)
			a.addDomain("shop.example", paymentspbv1.Environment_TEST)
			cs := a.sessionIn(c.mode, "https://shop.example/thanks?session={CHECKOUT_SESSION_ID}")
			a.fake.WillForToken("tok-3ds", gatewaytest.ChallengeThenApprove)
			attempt, err := a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, "tok-3ds"))
			require.NoError(t, err)

			got := a.visit(http.MethodGet, "/c/"+cs.Id+"/attempts/"+attempt.Id+"/return", nil, nil)

			require.Contains(t, got.body, `data-target="https://shop.example/thanks?session=`+cs.Id+`"`, "opened as a whole page, the return lands on the merchant's return_url")
			require.Equal(t, c.ancestors, frameAncestors(got))
		})
	}
}

func TestTheSessionsModeDecidesItsReturnURL(t *testing.T) {
	a := newAPI(t, 30)
	create := func(mode paymentspbv1.CheckoutSession_UiMode, returnURL string) error {
		_, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
			AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST,
			UiMode: mode, Amount: "1.000", CurrencyCode: "BHD", ReturnUrl: returnURL,
		})
		return err
	}

	require.NoError(t, create(paymentspbv1.CheckoutSession_UI_MODE_UNSPECIFIED, ""), "unset means a hosted page")
	for name, c := range map[string]struct {
		mode      paymentspbv1.CheckoutSession_UiMode
		returnURL string
		reason    string
	}{
		"a hosted page to a javascript address": {paymentspbv1.CheckoutSession_HOSTED_PAGE, "javascript:alert(1)", "RETURN_URL_INVALID"},
		"elements without one":                  {paymentspbv1.CheckoutSession_ELEMENTS, "", "RETURN_URL_REQUIRED"},
		"embedded without one":                  {paymentspbv1.CheckoutSession_EMBEDDED_PAGE, "", "RETURN_URL_REQUIRED"},
		"plain http on the internet":            {paymentspbv1.CheckoutSession_ELEMENTS, "http://shop.example/done", "RETURN_URL_INVALID"},
		"a javascript address":                  {paymentspbv1.CheckoutSession_ELEMENTS, "javascript:alert(1)", "RETURN_URL_INVALID"},
		"a relative address":                    {paymentspbv1.CheckoutSession_ELEMENTS, "/done", "RETURN_URL_INVALID"},
	} {
		got := explain(t, create(c.mode, c.returnURL))
		require.Equal(t, connect.CodeInvalidArgument, got.code, name)
		require.Equal(t, c.reason, got.reason, name)
	}
	require.NoError(t, create(paymentspbv1.CheckoutSession_ELEMENTS, "http://localhost:3000/done"), "local development works over http")
	require.NoError(t, create(paymentspbv1.CheckoutSession_HOSTED_PAGE, "https://shop.example/orders/{CHECKOUT_SESSION_ID}"), "a hosted page may send the customer back to the shop")
}

func TestPaymentMethodDomainsThroughTheAPI(t *testing.T) {
	a := newAPI(t, 30)
	create := func(name string, env paymentspbv1.Environment) (*paymentspbv1.PaymentMethodDomain, error) {
		return a.domains.CreatePaymentMethodDomain(a.asMerchant(), &paymentspbv1.CreatePaymentMethodDomainRequest{
			AccountId: a.accountID(), Environment: env,
			PaymentMethodDomain: &paymentspbv1.PaymentMethodDomain{DomainName: name},
		})
	}

	added, err := create(" Shop.Example.COM. ", paymentspbv1.Environment_TEST)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(added.Id, "pmd_"))
	require.Equal(t, "shop.example.com", added.DomainName, "stored the way browsers compare it")
	require.True(t, added.GetEnabled())
	arabic, err := create("متجر.example", paymentspbv1.Environment_TEST)
	require.NoError(t, err)
	require.Equal(t, "xn--pgbep1f.example", arabic.DomainName, "an Arabic domain is kept in the form browsers send")

	got := explain(t, func() error {
		_, err := create("shop.example.com", paymentspbv1.Environment_TEST)
		return err
	}())
	require.Equal(t, connect.CodeAlreadyExists, got.code)
	require.Equal(t, "DOMAIN_ALREADY_ADDED", got.reason)
	_, err = create("shop.example.com", paymentspbv1.Environment_LIVE)
	require.NoError(t, err, "each environment has its own domains")

	for _, bad := range []string{"https://shop.example.com", "shop.example.com/pay", "*.example.com", "192.168.1.10", "[::1]", "shop", "user@shop.example", "shop..example", "-shop.example"} {
		got := explain(t, func() error { _, err := create(bad, paymentspbv1.Environment_TEST); return err }())
		require.Equal(t, connect.CodeInvalidArgument, got.code, bad)
	}
	local := explain(t, func() error {
		_, err := create("localhost", paymentspbv1.Environment_LIVE)
		return err
	}())
	require.Equal(t, "DOMAIN_LOCALHOST_TEST_ONLY", local.reason)

	list, err := a.domains.ListPaymentMethodDomains(a.asMerchant(), &paymentspbv1.ListPaymentMethodDomainsRequest{AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST})
	require.NoError(t, err)
	require.Len(t, list.PaymentMethodDomains, 2)

	off, err := a.domains.UpdatePaymentMethodDomain(a.asMerchant(), &paymentspbv1.UpdatePaymentMethodDomainRequest{
		PaymentMethodDomainId: added.Id,
		PaymentMethodDomain:   &paymentspbv1.PaymentMethodDomain{Enabled: proto.Bool(false), DomainName: "other.example"},
		UpdateMask:            &fieldmaskpb.FieldMask{Paths: []string{"enabled"}},
	})
	require.NoError(t, err)
	require.False(t, off.GetEnabled())
	require.Equal(t, "shop.example.com", off.DomainName, "the name never changes; add another domain instead")
	_, err = a.domains.UpdatePaymentMethodDomain(a.asMerchant(), &paymentspbv1.UpdatePaymentMethodDomainRequest{
		PaymentMethodDomainId: added.Id,
		PaymentMethodDomain:   &paymentspbv1.PaymentMethodDomain{DomainName: "other.example"},
		UpdateMask:            &fieldmaskpb.FieldMask{Paths: []string{"domain_name"}},
	})
	require.Equal(t, connect.CodeInvalidArgument, code(t, err))

	stranger := a.stranger()
	_, err = a.domains.GetPaymentMethodDomain(stranger, &paymentspbv1.GetPaymentMethodDomainRequest{PaymentMethodDomainId: added.Id})
	require.Equal(t, connect.CodeNotFound, code(t, err), "another organization never sees an account's domains")
}

func TestFidraqJSHasOneAddressAnySiteCanLoad(t *testing.T) {
	a := newAPI(t, 30)

	got := a.visit(http.MethodGet, "/v1/fidraq.js", nil, nil)

	require.Equal(t, http.StatusOK, got.status)
	require.Equal(t, "text/javascript; charset=utf-8", got.header.Get("Content-Type"))
	require.Equal(t, "*", got.header.Get("Access-Control-Allow-Origin"), "merchants can load it with subresource integrity")
	require.Contains(t, got.body, "initCheckout")
	require.NotContains(t, strings.ToLower(got.body), "paymentsession", "the SDK never carries gateway code")

	types := a.visit(http.MethodGet, "/v1/fidraq.d.ts", nil, nil)
	require.Equal(t, http.StatusOK, types.status)
	require.Equal(t, "application/typescript; charset=utf-8", types.header.Get("Content-Type"))
	require.Contains(t, types.body, "initEmbeddedCheckout")
}

func (a *api) stranger() context.Context {
	a.t.Helper()
	_, user := a.seed.AccountWithOwner()
	return a.as(a.signIn(user.Email))
}
