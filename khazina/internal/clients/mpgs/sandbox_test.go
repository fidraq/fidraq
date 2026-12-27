//go:build sandbox

package mpgs_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs/mpgstest"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
)

const (
	returnURL = "https://return.fidraq.test/back"
	amount    = "1.000"
	currency  = "BHD"
)

type sandbox struct {
	t   *testing.T
	ctx context.Context
	cfg mpgs.Config
	c   *mpgs.Client
}

func newSandbox(t *testing.T) *sandbox {
	t.Parallel()
	cfg := mpgstest.Config(t)
	c, err := mpgs.New(cfg, &http.Client{Timeout: 60 * time.Second})
	require.NoError(t, err)
	return &sandbox{t: t, ctx: context.Background(), cfg: cfg, c: c}
}

func (s *sandbox) session(card string, expiry mpgstest.Expiry) string {
	s.t.Helper()
	created, err := s.c.CreateSession(s.ctx)
	require.NoError(s.t, err)
	require.NoError(s.t, mpgstest.FillCard(s.ctx, s.cfg, created.Session.ID, card, expiry))
	return created.Session.ID
}

func (s *sandbox) initiate(order, session string) (mpgs.TransactionResponse, error) {
	return s.c.InitiateAuthentication(s.ctx, order, "auth", mpgs.InitiateAuthenticationRequest{
		Authentication: mpgs.InitiateAuthentication{Channel: "PAYER_BROWSER", Purpose: "PAYMENT_TRANSACTION"},
		Order:          mpgs.OrderRequest{Currency: currency},
		Session:        mpgs.SessionRef{ID: session},
	})
}

func (s *sandbox) authenticate(card string, expiry mpgstest.Expiry) (string, string, mpgs.TransactionResponse) {
	s.t.Helper()
	session := s.session(card, expiry)
	order, payer := s.authenticateSession(session)
	return order, session, payer
}

func (s *sandbox) authenticateSession(session string) (string, mpgs.TransactionResponse) {
	s.t.Helper()
	order := uuid.NewString()
	init, err := s.initiate(order, session)
	require.NoError(s.t, err)
	require.Equal(s.t, "SUCCESS", init.Result)
	require.Equal(s.t, "AUTHENTICATION_AVAILABLE", init.Transaction.AuthenticationStatus)
	require.Equal(s.t, "PROCEED", init.Response.GatewayRecommendation)

	payer, err := s.c.AuthenticatePayer(s.ctx, order, "auth", mpgs.AuthenticatePayerRequest{
		Authentication: mpgs.PayerRedirect{RedirectResponseURL: returnURL},
		Device: mpgs.Device{
			Browser:   "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
			IPAddress: mpgstest.PublicIP,
			BrowserDetails: mpgs.BrowserDetails{
				ChallengeWindowSize: "FULL_SCREEN", AcceptHeaders: "text/html", ColorDepth: 24,
				Language: "en-US", ScreenHeight: 1080, ScreenWidth: 1920, TimeZone: -180,
			},
		},
		Order:   mpgs.OrderRequest{Amount: amount, Currency: currency},
		Session: mpgs.SessionRef{ID: session},
	})
	require.NoError(s.t, err)
	return order, payer
}

func (s *sandbox) pay(order, session, transaction, ip string) (mpgs.TransactionResponse, error) {
	partial := false
	return s.c.Pay(s.ctx, order, transaction, mpgs.PayRequest{
		Authentication: mpgs.PayAuthentication{TransactionID: "auth"},
		Device:         &mpgs.PayDevice{IPAddress: ip},
		Order:          mpgs.OrderRequest{Amount: amount, Currency: currency, AcceptPartialAmount: &partial},
		Session:        mpgs.SessionRef{ID: session},
	})
}

func (s *sandbox) challenge(result mpgstest.ChallengeResult) mpgs.TransactionResponse {
	s.t.Helper()
	order, _, payer := s.authenticate(mpgstest.ChallengeCard, mpgstest.Approved)
	ch := payer.Authentication.Redirect.CustomizedHTML.ThreeDS2
	back, err := mpgstest.Challenge(s.ctx, ch.AcsURL, map[string]string{"creq": ch.CReq}, result, returnURL)
	require.NoError(s.t, err)
	require.Equal(s.t, order, back["order.id"])
	require.Equal(s.t, "auth", back["transaction.id"])
	after, err := s.c.RetrieveTransaction(s.ctx, order, "auth")
	require.NoError(s.t, err)
	return after
}

func minor(t *testing.T, n interface{ String() string }) money.MinorAmount {
	t.Helper()
	m, err := money.ParseDecimalString(n.String(), currency)
	require.NoError(t, err)
	return m
}

func apiError(t *testing.T, err error) *mpgs.APIError {
	t.Helper()
	var apiErr *mpgs.APIError
	require.ErrorAs(t, err, &apiErr)
	return apiErr
}

func TestSandboxSessionHoldsTheCardDetails(t *testing.T) {
	s := newSandbox(t)
	session := s.session(mpgstest.FrictionlessCard, mpgstest.Approved)

	got, err := s.c.RetrieveSession(s.ctx, session)
	require.NoError(t, err)

	card := got.SourceOfFunds.Provided.Card
	require.NotNil(t, card)
	require.Equal(t, "MASTERCARD", card.Brand)
	require.Equal(t, "512345xxxxxx2346", card.Number)
	require.Equal(t, mpgs.Expiry{Month: "1", Year: "39"}, card.Expiry)
	require.Equal(t, "DEBIT", card.FundingMethod)
	require.Equal(t, "xxx", card.SecurityCode, "the code itself never comes back, only that the session holds one")
}

func TestSandboxSessionShowsAMissingOrSpentSecurityCode(t *testing.T) {
	s := newSandbox(t)
	created, err := s.c.CreateSession(s.ctx)
	require.NoError(t, err)
	require.NoError(t, mpgstest.FillCardWithoutSecurityCode(s.ctx, s.cfg, created.Session.ID, mpgstest.FrictionlessCard, mpgstest.Approved))
	without, err := s.c.RetrieveSession(s.ctx, created.Session.ID)
	require.NoError(t, err)
	require.NotNil(t, without.SourceOfFunds.Provided.Card)
	require.Empty(t, without.SourceOfFunds.Provided.Card.SecurityCode)

	order, session, _ := s.authenticate(mpgstest.FrictionlessCard, mpgstest.Approved)
	paid, err := s.pay(order, session, "capture", mpgstest.PublicIP)
	require.NoError(t, err)
	require.Equal(t, "SUCCESS", paid.Result)
	spent, err := s.c.RetrieveSession(s.ctx, session)
	require.NoError(t, err)
	require.NotNil(t, spent.SourceOfFunds.Provided.Card)
	require.Empty(t, spent.SourceOfFunds.Provided.Card.SecurityCode, "a session that already paid keeps the card but not its code")
}

func TestSandboxEmptyAndUnknownSessions(t *testing.T) {
	s := newSandbox(t)
	created, err := s.c.CreateSession(s.ctx)
	require.NoError(t, err)

	empty, err := s.c.RetrieveSession(s.ctx, created.Session.ID)
	require.NoError(t, err)
	require.Nil(t, empty.SourceOfFunds.Provided.Card)

	_, err = s.c.RetrieveSession(s.ctx, "SESSION0002000000000000000000")
	require.True(t, apiError(t, err).InvalidRequest())
}

func TestSandboxMadaLocalBrand(t *testing.T) {
	s := newSandbox(t)
	got, err := s.c.RetrieveSession(s.ctx, s.session(mpgstest.MadaMastercard, mpgstest.Approved))
	require.NoError(t, err)
	require.Equal(t, "MADA_MASTERCARD", got.SourceOfFunds.Provided.Card.LocalBrand)

	init, err := s.initiate(uuid.NewString(), s.session(mpgstest.MadaMastercard, mpgstest.Approved))
	require.NoError(t, err)
	require.Equal(t, "FAILURE", init.Result)
	require.Equal(t, "AUTHENTICATION_NOT_SUPPORTED", init.Transaction.AuthenticationStatus)
}

func TestSandboxFrictionless(t *testing.T) {
	s := newSandbox(t)
	_, _, payer := s.authenticate(mpgstest.FrictionlessCard, mpgstest.Approved)

	require.Equal(t, "SUCCESS", payer.Result)
	require.Equal(t, "PROCEED", payer.Response.GatewayRecommendation)
	require.Equal(t, "AUTHENTICATION_SUCCESSFUL", payer.Transaction.AuthenticationStatus)
	require.Equal(t, "Y", payer.Authentication.ThreeDS2.TransactionStatus)
	require.NotEmpty(t, payer.Authentication.ThreeDS.AcsEci)
}

func TestSandboxChallengeIsPendingUntilAnswered(t *testing.T) {
	s := newSandbox(t)
	order, _, payer := s.authenticate(mpgstest.ChallengeCard, mpgstest.Approved)

	require.Equal(t, "PENDING", payer.Result)
	require.Equal(t, "AUTHENTICATION_PENDING", payer.Transaction.AuthenticationStatus)
	ch := payer.Authentication.Redirect.CustomizedHTML.ThreeDS2
	require.True(t, strings.HasPrefix(ch.AcsURL, "https://"))
	require.NotEmpty(t, ch.CReq)

	again, err := s.c.RetrieveTransaction(s.ctx, order, "auth")
	require.NoError(t, err)
	require.Equal(t, "AUTHENTICATION_PENDING", again.Transaction.AuthenticationStatus)
	require.Empty(t, again.Authentication.Redirect.CustomizedHTML.ThreeDS2.AcsURL)
}

func TestSandboxChallengeResults(t *testing.T) {
	for result, want := range map[mpgstest.ChallengeResult]struct {
		status            string
		transactionStatus string
	}{
		mpgstest.Authenticated:   {"AUTHENTICATION_SUCCESSFUL", "Y"},
		mpgstest.Unauthenticated: {"AUTHENTICATION_FAILED", "N"},
		mpgstest.Cancelled:       {"AUTHENTICATION_FAILED", "N"},
	} {
		t.Run(string(result), func(t *testing.T) {
			after := newSandbox(t).challenge(result)
			require.Equal(t, want.status, after.Transaction.AuthenticationStatus)
			require.Equal(t, want.transactionStatus, after.Authentication.ThreeDS2.TransactionStatus)
		})
	}
}

func TestSandboxPayOutcomes(t *testing.T) {
	for name, tc := range map[string]struct {
		expiry      mpgstest.Expiry
		result      string
		gatewayCode string
		captured    money.MinorAmount
	}{
		"approved":              {mpgstest.Approved, "SUCCESS", "APPROVED", 1000},
		"declined":              {mpgstest.Declined, "FAILURE", "DECLINED", 0},
		"expired card":          {mpgstest.ExpiredCard, "FAILURE", "EXPIRED_CARD", 0},
		"timed out":             {mpgstest.TimedOut, "FAILURE", "TIMED_OUT", 0},
		"acquirer system error": {mpgstest.AcquirerSystemError, "FAILURE", "ACQUIRER_SYSTEM_ERROR", 0},
		"unspecified failure":   {mpgstest.UnspecifiedFailure, "FAILURE", "UNSPECIFIED_FAILURE", 0},
		"unknown":               {mpgstest.Unknown, "FAILURE", "UNKNOWN", 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSandbox(t)
			order, session, _ := s.authenticate(mpgstest.FrictionlessCard, tc.expiry)

			paid, err := s.pay(order, session, "capture", mpgstest.PublicIP)
			require.NoError(t, err)
			read, err := s.c.RetrieveTransaction(s.ctx, order, "capture")
			require.NoError(t, err)

			for _, r := range []mpgs.TransactionResponse{paid, read} {
				require.Equal(t, tc.result, r.Result)
				require.Equal(t, tc.gatewayCode, r.Response.GatewayCode)
				require.Equal(t, tc.captured, minor(t, r.Order.TotalCapturedAmount))
				require.Equal(t, order, r.Order.ID)
				require.Equal(t, "capture", r.Transaction.ID)
				require.Equal(t, "PAYMENT", r.Transaction.Type)
				require.Equal(t, money.MinorAmount(1000), minor(t, r.Transaction.Amount))
				require.Equal(t, currency, r.Transaction.Currency)
			}
		})
	}
}

func TestSandboxPayWithoutAPublicIPIsBlocked(t *testing.T) {
	s := newSandbox(t)
	order, session, _ := s.authenticate(mpgstest.FrictionlessCard, mpgstest.Approved)

	paid, err := s.pay(order, session, "capture", "127.0.0.1")
	require.NoError(t, err)

	require.Equal(t, "FAILURE", paid.Result)
	require.Equal(t, "BLOCKED", paid.Response.GatewayCode)
	require.Zero(t, minor(t, paid.Order.TotalCapturedAmount))
}

func TestSandboxPayWithoutASecurityCodeIsRefusedUnprocessed(t *testing.T) {
	s := newSandbox(t)
	created, err := s.c.CreateSession(s.ctx)
	require.NoError(t, err)
	session := created.Session.ID
	require.NoError(t, mpgstest.FillCardWithoutSecurityCode(s.ctx, s.cfg, session, mpgstest.FrictionlessCard, mpgstest.Approved))
	order, _ := s.authenticateSession(session)

	_, err = s.pay(order, session, "capture", mpgstest.PublicIP)

	apiErr := apiError(t, err)
	require.Equal(t, http.StatusBadRequest, apiErr.HTTPStatus)
	require.True(t, apiErr.InvalidRequest())
	require.Equal(t, "sourceOfFunds.provided.card.securityCode", apiErr.Field)
	require.Equal(t, "MISSING", apiErr.ValidationType)
	_, err = s.c.RetrieveTransaction(s.ctx, order, "capture")
	require.True(t, apiError(t, err).InvalidRequest(), "nothing was processed, so there is no capture to read")
}

func TestSandboxMissingCaptureIsNotFound(t *testing.T) {
	s := newSandbox(t)
	order, _, _ := s.authenticate(mpgstest.FrictionlessCard, mpgstest.Approved)

	for _, o := range []string{uuid.NewString(), order} {
		_, err := s.c.RetrieveTransaction(s.ctx, o, "capture")
		apiErr := apiError(t, err)
		require.Equal(t, http.StatusBadRequest, apiErr.HTTPStatus)
		require.True(t, apiErr.InvalidRequest())
		require.True(t, strings.HasPrefix(apiErr.Explanation, "Unable to find order "+o+" and transaction capture"), apiErr.Explanation)
	}
}

func TestSandboxNeverChargesAnOrderTwice(t *testing.T) {
	s := newSandbox(t)
	order, session, _ := s.authenticate(mpgstest.FrictionlessCard, mpgstest.Approved)
	first, err := s.pay(order, session, "capture", mpgstest.PublicIP)
	require.NoError(t, err)
	require.Equal(t, "SUCCESS", first.Result)

	same, err := s.pay(order, session, "capture", mpgstest.PublicIP)
	require.NoError(t, err)
	require.Equal(t, money.MinorAmount(1000), minor(t, same.Order.TotalCapturedAmount))

	_, err = s.pay(order, session, "capture2", mpgstest.PublicIP)
	require.True(t, apiError(t, err).InvalidRequest())
}

func TestSandboxOrderReferenceLimit(t *testing.T) {
	s := newSandbox(t)
	order, session, _ := s.authenticate(mpgstest.FrictionlessCard, mpgstest.Approved)
	partial := false

	_, err := s.c.Pay(s.ctx, order, "capture", mpgs.PayRequest{
		Authentication: mpgs.PayAuthentication{TransactionID: "auth"},
		Device:         &mpgs.PayDevice{IPAddress: mpgstest.PublicIP},
		Order:          mpgs.OrderRequest{Amount: amount, Currency: currency, Reference: strings.Repeat("r", 41), AcceptPartialAmount: &partial},
		Session:        mpgs.SessionRef{ID: session},
	})

	apiErr := apiError(t, err)
	require.True(t, apiErr.InvalidRequest())
	require.Equal(t, "order.reference", apiErr.Field)
}

func TestSandboxPaymentOptions(t *testing.T) {
	s := newSandbox(t)

	got, err := s.c.PaymentOptionsInquiry(s.ctx)
	require.NoError(t, err)

	require.NotNil(t, got.PaymentTypes.Card)
	require.Contains(t, got.PaymentTypes.Card.CardTypes, mpgs.CardType{CardType: "MASTERCARD"})
	require.Contains(t, got.PaymentTypes.Card.Currencies, mpgs.CurrencyOption{Currency: currency})
}

func TestSandboxWrongPasswordIsInvalidCredentials(t *testing.T) {
	s := newSandbox(t)
	cfg := s.cfg
	cfg.Password = "wrong"
	c, err := mpgs.New(cfg, http.DefaultClient)
	require.NoError(t, err)

	_, err = c.PaymentOptionsInquiry(s.ctx)

	apiErr := apiError(t, err)
	require.Equal(t, http.StatusUnauthorized, apiErr.HTTPStatus)
	require.True(t, apiErr.InvalidRequest())
	require.Equal(t, "Invalid credentials.", apiErr.Explanation)
}
