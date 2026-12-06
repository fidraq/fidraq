package mpgs

import (
	"context"
	"fmt"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
)

var failureCodes = map[string]gateway.FailureCode{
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

func failureCode(gatewayCode string) gateway.FailureCode {
	if code, ok := failureCodes[gatewayCode]; ok {
		return code
	}
	return gateway.FailureProcessingError
}

func captureStep(ctx context.Context, at gateway.Attempt, r mpgs.TransactionResponse) (gateway.Step, error) {
	captured, err := matches(at, r)
	if err != nil {
		raise(ctx, alerts.GatewayMismatch, "mpgs answer does not match the capture we asked about", err, nil)
		return gateway.Step{Status: gateway.StatusCapturing}, nil
	}
	step := gateway.Step{PaymentMethodDetails: shownCard(ctx, r.SourceOfFunds.Provided.Card)}
	switch {
	case r.Result == "SUCCESS" && captured == at.AmountMinor:
		step.Status = gateway.StatusSucceeded
	case r.Result == "FAILURE" && captured == 0:
		step.Status = gateway.StatusFailed
		step.Failure = &gateway.Failure{Code: failureCode(r.Response.GatewayCode), GatewayCode: r.Response.GatewayCode}
	default:
		step.Status = gateway.StatusCapturing
	}
	return step, nil
}

func matches(at gateway.Attempt, r mpgs.TransactionResponse) (money.MinorAmount, error) {
	switch {
	case r.Order.ID != at.ID.String():
		return 0, fmt.Errorf("order %q, asked for %s", r.Order.ID, at.ID)
	case r.Transaction.ID != captureTransaction:
		return 0, fmt.Errorf("transaction %q, asked for %s", r.Transaction.ID, captureTransaction)
	case r.Transaction.Type != "PAYMENT":
		return 0, fmt.Errorf("transaction type %q, asked for PAYMENT", r.Transaction.Type)
	case r.Transaction.Currency != string(at.Currency):
		return 0, fmt.Errorf("currency %q, asked for %s", r.Transaction.Currency, at.Currency)
	}
	amount, err := money.ParseDecimalString(r.Transaction.Amount.String(), at.Currency)
	if err != nil {
		return 0, fmt.Errorf("transaction amount: %w", err)
	}
	if amount != at.AmountMinor {
		return 0, fmt.Errorf("transaction amount %d, asked for %d", amount, at.AmountMinor)
	}
	captured, err := money.ParseDecimalString(r.Order.TotalCapturedAmount.String(), at.Currency)
	if err != nil {
		return 0, fmt.Errorf("captured amount: %w", err)
	}
	return captured, nil
}

func rejectedCapture(ctx context.Context, apiErr *mpgs.APIError) (gateway.Step, error) {
	if apiErr.InvalidRequest() {
		raise(ctx, alerts.GatewayRejected, "mpgs rejected our capture request without processing it", apiErr, nil)
		return gateway.Step{
			Status:  gateway.StatusFailed,
			Failure: &gateway.Failure{Code: gateway.FailureProcessingError, GatewayCode: apiErr.Cause},
		}, nil
	}
	raise(ctx, alerts.GatewayUnexpected, "mpgs answered a capture with an error, left for reconcile", apiErr, nil)
	return gateway.Step{}, apiErr
}
