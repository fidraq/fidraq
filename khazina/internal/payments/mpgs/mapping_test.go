package mpgs

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
)

func logged() (context.Context, *bytes.Buffer) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	return logger.WithContext(context.Background()), &buf
}

func authAnswer(status, recommendation string) mpgs.TransactionResponse {
	r := mpgs.TransactionResponse{Result: "SUCCESS"}
	r.Order.ID = payment.ID.String()
	r.Transaction.ID = authTransaction
	r.Transaction.Type = "AUTHENTICATION"
	r.Transaction.Amount = "1.250"
	r.Transaction.Currency = "BHD"
	r.Transaction.AuthenticationStatus = status
	r.Response.GatewayRecommendation = recommendation
	r.Response.GatewayCode = "SOME_CODE"
	r.Authentication.ThreeDS.AcsEci = "05"
	return r
}

var session = data{V: dataVersion, Session: "SESSION0001"}

func TestAuthenticationMapping(t *testing.T) {
	for name, tc := range map[string]struct {
		status         string
		recommendation string
		want           gateway.Status
		authStatus     *gateway.AuthenticationStatus
		liabilityShift *bool
		failure        gateway.FailureCode
		alerts         bool
	}{
		"successful":            {status: "AUTHENTICATION_SUCCESSFUL", recommendation: "PROCEED", want: gateway.StatusCapturing, authStatus: ptr.To(gateway.AuthenticationAuthenticated)},
		"attempted":             {status: "AUTHENTICATION_ATTEMPTED", recommendation: "PROCEED", want: gateway.StatusCapturing, authStatus: ptr.To(gateway.AuthenticationAttempted)},
		"exempt":                {status: "AUTHENTICATION_EXEMPT", recommendation: "PROCEED", want: gateway.StatusCapturing, liabilityShift: ptr.To(false)},
		"failed":                {status: "AUTHENTICATION_FAILED", recommendation: "DO_NOT_PROCEED", want: gateway.StatusFailed, failure: gateway.FailureAuthenticationFailed},
		"rejected":              {status: "AUTHENTICATION_REJECTED", recommendation: "DO_NOT_PROCEED", want: gateway.StatusFailed, failure: gateway.FailureAuthenticationFailed},
		"unavailable":           {status: "AUTHENTICATION_UNAVAILABLE", recommendation: "PROCEED", want: gateway.StatusFailed, failure: gateway.FailureAuthenticationUnavailable},
		"not supported":         {status: "AUTHENTICATION_NOT_SUPPORTED", recommendation: "DO_NOT_PROCEED", want: gateway.StatusFailed, failure: gateway.FailureAuthenticationUnavailable},
		"check later":           {status: "AUTHENTICATION_INITIATED", recommendation: "CHECK_TRANSACTION_STATUS_LATER", want: gateway.StatusProcessing},
		"do not proceed":        {status: "AUTHENTICATION_INITIATED", recommendation: "DO_NOT_PROCEED", want: gateway.StatusFailed, failure: gateway.FailureCardDeclined},
		"abandon order":         {status: "", recommendation: "DO_NOT_PROCEED_ABANDON_ORDER", want: gateway.StatusFailed, failure: gateway.FailureCardDeclined},
		"unknown answer":        {status: "AUTHENTICATION_AVAILABLE", recommendation: "RESUBMIT", want: gateway.StatusFailed, failure: gateway.FailureProcessingError, alerts: true},
		"pending, no challenge": {status: "AUTHENTICATION_PENDING", recommendation: "PROCEED", want: gateway.StatusFailed, failure: gateway.FailureProcessingError, alerts: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, logs := logged()
			step, err := authenticationStep(ctx, payment, authAnswer(tc.status, tc.recommendation), session, true)
			require.NoError(t, err)
			require.NoError(t, step.Validate())

			require.Equal(t, tc.want, step.Status)
			require.NotNil(t, step.GatewayData)
			if tc.want == gateway.StatusCapturing {
				require.Equal(t, gateway.AuthenticationThreeDSecure, step.Authentication.Method)
				require.Equal(t, tc.authStatus, step.Authentication.Status)
				require.Equal(t, tc.liabilityShift, step.Authentication.LiabilityShift)
				require.Equal(t, "05", *step.Authentication.ECI)
			}
			if tc.failure != "" {
				require.Equal(t, tc.failure, step.Failure.Code)
			}
			require.Equal(t, tc.alerts, bytes.Contains(logs.Bytes(), []byte(`"alert":"gateway_unexpected"`)), logs.String())
		})
	}
}

func TestAuthenticationReadsTheOrderStatusWhenTheTransactionHasNone(t *testing.T) {
	r := authAnswer("", "PROCEED")
	r.Order.AuthenticationStatus = "AUTHENTICATION_SUCCESSFUL"

	step, err := authenticationStep(context.Background(), payment, r, session, true)

	require.NoError(t, err)
	require.Equal(t, gateway.StatusCapturing, step.Status)
}

func TestAPendingAnswerWithoutChallengeUsesTheSavedOne(t *testing.T) {
	saved := session
	saved.Challenge = &challenge{URL: "https://acs.test/prompt", CReq: "creq-1"}

	step, err := authenticationStep(context.Background(), payment, authAnswer("AUTHENTICATION_PENDING", "PROCEED"), saved, true)

	require.NoError(t, err)
	require.Equal(t, gateway.StatusRequiresAction, step.Status)
	require.Equal(t, &gateway.FormPost{URL: "https://acs.test/prompt", Fields: map[string]string{"creq": "creq-1"}}, step.NextAction.FormPost)
	var d data
	require.NoError(t, json.Unmarshal(step.GatewayData, &d))
	require.Equal(t, saved, d)
}

func captureAnswer(at gateway.Attempt, result, gatewayCode, captured string) mpgs.TransactionResponse {
	r := mpgs.TransactionResponse{Result: result}
	r.Response.GatewayCode = gatewayCode
	r.Order.ID = at.ID.String()
	r.Order.TotalCapturedAmount = json.Number(captured)
	r.Transaction.ID = captureTransaction
	r.Transaction.Type = "PAYMENT"
	r.Transaction.Amount = "1.250"
	r.Transaction.Currency = "BHD"
	return r
}

var payment = gateway.Attempt{ID: uuid.MustParse("6f1b8f8e-3c1f-4f5e-9b0c-5d6c7e8f9a0b"), AmountMinor: 1250, Currency: money.CurrencyBHD}

func TestCaptureMapping(t *testing.T) {
	for name, tc := range map[string]struct {
		answer  mpgs.TransactionResponse
		want    gateway.Status
		failure gateway.FailureCode
		alerts  bool
	}{
		"approved":                 {answer: captureAnswer(payment, "SUCCESS", "APPROVED", "1.250"), want: gateway.StatusSucceeded},
		"approved, written short":  {answer: captureAnswer(payment, "SUCCESS", "APPROVED", "1.25"), want: gateway.StatusSucceeded},
		"declined":                 {answer: captureAnswer(payment, "FAILURE", "DECLINED", "0.000"), want: gateway.StatusFailed, failure: gateway.FailureCardDeclined},
		"unknown gateway code":     {answer: captureAnswer(payment, "FAILURE", "SOMETHING_NEW", "0"), want: gateway.StatusFailed, failure: gateway.FailureProcessingError},
		"success, partly captured": {answer: captureAnswer(payment, "SUCCESS", "APPROVED", "1.000"), want: gateway.StatusCapturing},
		"failure, yet captured":    {answer: captureAnswer(payment, "FAILURE", "DECLINED", "1.250"), want: gateway.StatusCapturing},
		"pending":                  {answer: captureAnswer(payment, "PENDING", "PENDING", "0.000"), want: gateway.StatusCapturing},
		"unknown result":           {answer: captureAnswer(payment, "UNKNOWN", "UNKNOWN", "0.000"), want: gateway.StatusCapturing},
		"no captured amount":       {answer: captureAnswer(payment, "SUCCESS", "APPROVED", ""), want: gateway.StatusCapturing, alerts: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, logs := logged()
			step, err := captureStep(ctx, payment, tc.answer)
			require.NoError(t, err)
			require.NoError(t, step.Validate())
			require.Equal(t, tc.want, step.Status)
			if tc.failure != "" {
				require.Equal(t, tc.failure, step.Failure.Code)
				require.Equal(t, tc.answer.Response.GatewayCode, step.Failure.GatewayCode)
			}
			require.Equal(t, tc.alerts, bytes.Contains(logs.Bytes(), []byte(`"alert":"gateway_mismatch"`)), logs.String())
		})
	}
}

func TestCaptureAnswerForAnotherPaymentIsNeverTrusted(t *testing.T) {
	for name, change := range map[string]func(*mpgs.TransactionResponse){
		"other order":       func(r *mpgs.TransactionResponse) { r.Order.ID = uuid.NewString() },
		"other transaction": func(r *mpgs.TransactionResponse) { r.Transaction.ID = authTransaction },
		"not a payment":     func(r *mpgs.TransactionResponse) { r.Transaction.Type = "AUTHENTICATION" },
		"other currency":    func(r *mpgs.TransactionResponse) { r.Transaction.Currency = "SAR" },
		"other amount":      func(r *mpgs.TransactionResponse) { r.Transaction.Amount = "1.251" },
	} {
		t.Run(name, func(t *testing.T) {
			r := captureAnswer(payment, "SUCCESS", "APPROVED", "1.250")
			change(&r)
			ctx, logs := logged()

			step, err := captureStep(ctx, payment, r)

			require.NoError(t, err)
			require.Equal(t, gateway.StatusCapturing, step.Status)
			require.Contains(t, logs.String(), `"alert":"gateway_mismatch"`)
		})
	}
}

func TestCaptureKeepsTheFullCardDetails(t *testing.T) {
	r := captureAnswer(payment, "SUCCESS", "APPROVED", "1.250")
	r.SourceOfFunds.Provided.Card = &mpgs.Card{Brand: "VISA", LocalBrand: "MADA_VISA", Number: "486094xxxxxx0008", FundingMethod: "DEBIT", IssuerCountryCode: "SAU", Expiry: mpgs.Expiry{Month: "12", Year: "30"}}

	step, err := captureStep(context.Background(), payment, r)

	require.NoError(t, err)
	require.Equal(t, &gateway.CardDetails{Brand: "visa", LocalBrand: "mada", Last4: "0008", ExpMonth: 12, ExpYear: 2030, Funding: "debit", Country: "SAU"}, step.PaymentMethodDetails.Card)
}

func TestFailureCodes(t *testing.T) {
	designTable := map[string]gateway.FailureCode{
		"DECLINED":                gateway.FailureCardDeclined,
		"REFERRED":                gateway.FailureCardDeclined,
		"DECLINED_DO_NOT_CONTACT": gateway.FailureCardDeclined,
		"DECLINED_AVS":            gateway.FailureCardDeclined,
		"DECLINED_AVS_CSC":        gateway.FailureCardDeclined,
		"DECLINED_PAYMENT_PLAN":   gateway.FailureCardDeclined,
		"DECLINED_PIN_REQUIRED":   gateway.FailureCardDeclined,
		"DECLINED_INVALID_PIN":    gateway.FailureCardDeclined,
		"INSUFFICIENT_FUNDS":      gateway.FailureInsufficientFunds,
		"EXPIRED_CARD":            gateway.FailureExpiredCard,
		"INVALID_CSC":             gateway.FailureIncorrectCVC,
		"DECLINED_CSC":            gateway.FailureIncorrectCVC,
		"AUTHENTICATION_FAILED":   gateway.FailureAuthenticationFailed,
		"NOT_ENROLLED_3D_SECURE":  gateway.FailureAuthenticationFailed,
		"BLOCKED":                 gateway.FailureBlocked,
		"ABORTED":                 gateway.FailureCustomerAborted,
		"CANCELLED":               gateway.FailureCustomerAborted,
		"EXCEEDED_RETRY_LIMIT":    gateway.FailureRetryLimitExceeded,
		"NOT_SUPPORTED":           gateway.FailureCardNotSupported,
	}
	for gatewayCode, want := range designTable {
		require.Equal(t, want, failureCode(gatewayCode), gatewayCode)
	}
	for _, gatewayCode := range []string{"TIMED_OUT", "ACQUIRER_SYSTEM_ERROR", "SYSTEM_ERROR", "UNSPECIFIED_FAILURE", "UNKNOWN", "LOCK_FAILURE", ""} {
		require.Equal(t, gateway.FailureProcessingError, failureCode(gatewayCode), gatewayCode)
	}
	require.Len(t, failureCodes, 19)
}

func TestRejectedCapture(t *testing.T) {
	ctx, logs := logged()
	step, err := rejectedCapture(ctx, &mpgs.APIError{Cause: "INVALID_REQUEST", HTTPStatus: 400, Explanation: "Value invalid"})
	require.NoError(t, err)
	require.NoError(t, step.Validate())
	require.Equal(t, gateway.StatusFailed, step.Status)
	require.Equal(t, gateway.FailureProcessingError, step.Failure.Code)
	require.Contains(t, logs.String(), `"alert":"gateway_rejected"`)

	ctx, logs = logged()
	busy := &mpgs.APIError{Cause: "SERVER_FAILED", HTTPStatus: 500, SupportCode: "SC-42"}
	_, err = rejectedCapture(ctx, busy)
	require.ErrorIs(t, err, busy)
	require.Contains(t, logs.String(), `"alert":"gateway_unexpected"`)
	require.Contains(t, logs.String(), `"support_code":"SC-42"`)
}

func TestAuthenticationAnswersMustBeOurs(t *testing.T) {
	for name, change := range map[string]func(*mpgs.TransactionResponse){
		"other order":       func(r *mpgs.TransactionResponse) { r.Order.ID = uuid.NewString() },
		"other transaction": func(r *mpgs.TransactionResponse) { r.Transaction.ID = captureTransaction },
		"other type":        func(r *mpgs.TransactionResponse) { r.Transaction.Type = "PAYMENT" },
		"other currency":    func(r *mpgs.TransactionResponse) { r.Transaction.Currency = "SAR" },
		"other amount":      func(r *mpgs.TransactionResponse) { r.Transaction.Amount = "1.000" },
	} {
		r := authAnswer("AUTHENTICATION_SUCCESSFUL", "PROCEED")
		change(&r)
		ctx, logs := logged()
		_, err := authenticationStep(ctx, payment, r, session, true)
		require.Error(t, err, name)
		require.Contains(t, logs.String(), `"alert":"gateway_mismatch"`, name)
	}

	before := authAnswer("AUTHENTICATION_AVAILABLE", "PROCEED")
	before.Transaction.Amount = "0"
	_, err := authenticationStep(context.Background(), payment, before, session, false)
	require.NoError(t, err)
	_, err = authenticationStep(context.Background(), payment, before, session, true)
	require.Error(t, err)
}

func TestUnreadableCardDetailsNeverBlockTheOutcome(t *testing.T) {
	odd := &mpgs.Card{Brand: "MASTERCARD", Number: "5123456789012346", Expiry: mpgs.Expiry{Month: "1", Year: "2039"}}

	paid := captureAnswer(payment, "SUCCESS", "APPROVED", "1.250")
	paid.SourceOfFunds.Provided.Card = odd
	ctx, logs := logged()
	step, err := captureStep(ctx, payment, paid)
	require.NoError(t, err)
	require.Equal(t, gateway.StatusSucceeded, step.Status)
	require.Nil(t, step.PaymentMethodDetails)
	require.Contains(t, logs.String(), `"alert":"gateway_unexpected"`)
	require.NotContains(t, logs.String(), "5123456789012346")

	authenticated := authAnswer("AUTHENTICATION_SUCCESSFUL", "PROCEED")
	authenticated.SourceOfFunds.Provided.Card = odd
	step, err = authenticationStep(context.Background(), payment, authenticated, session, true)
	require.NoError(t, err)
	require.Equal(t, gateway.StatusCapturing, step.Status)
	require.Nil(t, step.PaymentMethodDetails)
}

func TestCardDetailsRefuseWhatTheyCannotShow(t *testing.T) {
	good := mpgs.Card{Brand: "MASTERCARD", Number: "512345xxxxxx2346", Expiry: mpgs.Expiry{Month: "1", Year: "39"}, FundingMethod: "UNKNOWN"}
	got, err := cardDetails(&good)
	require.NoError(t, err)
	require.Empty(t, got.Funding)

	for name, change := range map[string]func(*mpgs.Card){
		"short number":    func(c *mpgs.Card) { c.Number = "123" },
		"masked ending":   func(c *mpgs.Card) { c.Number = "512345xxxxxxxxxx" },
		"month 13":        func(c *mpgs.Card) { c.Expiry.Month = "13" },
		"four digit year": func(c *mpgs.Card) { c.Expiry.Year = "2039" },
	} {
		c := good
		change(&c)
		_, err := cardDetails(&c)
		require.Error(t, err, name)
		require.NotContains(t, err.Error(), c.Number, name)
	}
}

func TestGatewayDataIsVersioned(t *testing.T) {
	for name, raw := range map[string]string{
		"missing":       ``,
		"not json":      `{`,
		"other version": `{"v":2,"session":"S"}`,
		"no session":    `{"v":1}`,
	} {
		_, err := readData(json.RawMessage(raw))
		require.Error(t, err, name)
	}
	d, err := readData(json.RawMessage(`{"v":1,"session":"S"}`))
	require.NoError(t, err)
	require.Equal(t, data{V: 1, Session: "S"}, d)
}

func TestRedactionHidesTheSessionKey(t *testing.T) {
	got := Redaction.ResponseBody([]byte(`{"session":{"aes256Key" : "GxFt/c1aF=","id":"SESSION1"}}`))
	require.Equal(t, `{"session":{"aes256Key":"[redacted]","id":"SESSION1"}}`, string(got))
	require.Nil(t, Redaction.RequestBody)
}
