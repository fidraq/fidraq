package mpgs

import (
	"context"
	"fmt"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
)

func authenticationStatus(r mpgs.TransactionResponse) string {
	if r.Transaction.AuthenticationStatus != "" {
		return r.Transaction.AuthenticationStatus
	}
	return r.Order.AuthenticationStatus
}

func authenticationStep(ctx context.Context, at gateway.Attempt, r mpgs.TransactionResponse, d data, amountSent bool) (gateway.Step, error) {
	if err := ours(at, r, amountSent); err != nil {
		raise(ctx, alerts.GatewayMismatch, "mpgs answer does not match the authentication we asked about", err, nil)
		return gateway.Step{}, fmt.Errorf("mpgs authentication answer is not ours: %w", err)
	}
	if ch := r.Authentication.Redirect.CustomizedHTML.ThreeDS2; ch.AcsURL != "" && ch.CReq != "" {
		d.Challenge = &challenge{URL: ch.AcsURL, CReq: ch.CReq}
	}
	raw, err := d.raw()
	if err != nil {
		return gateway.Step{}, err
	}
	step := gateway.Step{GatewayData: raw, PaymentMethodDetails: shownCard(ctx, r.SourceOfFunds.Provided.Card)}

	status := authenticationStatus(r)
	switch status {
	case "AUTHENTICATION_PENDING":
		if d.Challenge == nil {
			raise(ctx, alerts.GatewayUnexpected, "mpgs says authentication is pending but gave no challenge", nil, nil)
			return failedStep(step, gateway.FailureProcessingError, status), nil
		}
		step.Status = gateway.StatusRequiresAction
		step.PendingCode = status
		step.Authentication = threeDSecure(r, nil, nil)
		step.NextAction = &gateway.NextAction{FormPost: &gateway.FormPost{URL: d.Challenge.URL, Fields: map[string]string{"creq": d.Challenge.CReq}}}
	case "AUTHENTICATION_SUCCESSFUL":
		step.Status = gateway.StatusCapturing
		step.Authentication = threeDSecure(r, ptr.To(gateway.AuthenticationAuthenticated), nil)
	case "AUTHENTICATION_ATTEMPTED":
		step.Status = gateway.StatusCapturing
		step.Authentication = threeDSecure(r, ptr.To(gateway.AuthenticationAttempted), nil)
	case "AUTHENTICATION_EXEMPT":
		step.Status = gateway.StatusCapturing
		step.Authentication = threeDSecure(r, nil, ptr.To(false))
	case "AUTHENTICATION_FAILED", "AUTHENTICATION_REJECTED":
		step.Authentication = threeDSecure(r, ptr.To(gateway.AuthenticationFailed), nil)
		return failedStep(step, gateway.FailureAuthenticationFailed, status), nil
	case "AUTHENTICATION_UNAVAILABLE", "AUTHENTICATION_NOT_SUPPORTED":
		step.Authentication = threeDSecure(r, ptr.To(gateway.AuthenticationUnavailable), nil)
		return failedStep(step, gateway.FailureAuthenticationUnavailable, status), nil
	default:
		return byRecommendation(ctx, step, r), nil
	}
	return step, nil
}

func byRecommendation(ctx context.Context, step gateway.Step, r mpgs.TransactionResponse) gateway.Step {
	switch r.Response.GatewayRecommendation {
	case "CHECK_TRANSACTION_STATUS_LATER":
		step.Status = gateway.StatusProcessing
		step.PendingCode = authenticationStatus(r)
		step.Authentication = threeDSecure(r, nil, nil)
		return step
	case "DO_NOT_PROCEED", "DO_NOT_PROCEED_ABANDON_ORDER":
		return failedStep(step, gateway.FailureCardDeclined, r.Response.GatewayCode)
	}
	raise(ctx, alerts.GatewayUnexpected, "mpgs authentication answer this adapter does not know", nil, map[string]string{
		"result":                r.Result,
		"authentication_status": authenticationStatus(r),
		"recommendation":        r.Response.GatewayRecommendation,
	})
	return failedStep(step, gateway.FailureProcessingError, r.Response.GatewayCode)
}

func threeDSecure(r mpgs.TransactionResponse, status *gateway.AuthenticationStatus, liabilityShift *bool) *gateway.Authentication {
	a := &gateway.Authentication{Method: gateway.AuthenticationThreeDSecure, Status: status, LiabilityShift: liabilityShift}
	if eci := r.Authentication.ThreeDS.AcsEci; eci != "" {
		a.ECI = &eci
	}
	return a
}

func failedStep(step gateway.Step, code gateway.FailureCode, gatewayCode string) gateway.Step {
	step.Status = gateway.StatusFailed
	step.NextAction = nil
	step.Failure = &gateway.Failure{Code: code, GatewayCode: gatewayCode}
	return step
}

func ours(at gateway.Attempt, r mpgs.TransactionResponse, amountSent bool) error {
	switch {
	case r.Order.ID != OrderID(at.ID):
		return fmt.Errorf("order %q, asked for %s", r.Order.ID, at.ID)
	case r.Transaction.ID != authTransaction:
		return fmt.Errorf("transaction %q, asked for %s", r.Transaction.ID, authTransaction)
	case r.Transaction.Type != "AUTHENTICATION":
		return fmt.Errorf("transaction type %q, asked for AUTHENTICATION", r.Transaction.Type)
	case r.Transaction.Currency != string(at.Currency):
		return fmt.Errorf("currency %q, asked for %s", r.Transaction.Currency, at.Currency)
	case !amountSent:
		return nil
	}
	amount, err := money.ParseDecimalString(r.Transaction.Amount.String(), at.Currency)
	if err != nil {
		return fmt.Errorf("transaction amount: %w", err)
	}
	if amount != at.AmountMinor {
		return fmt.Errorf("transaction amount %d, asked for %d", amount, at.AmountMinor)
	}
	return nil
}
