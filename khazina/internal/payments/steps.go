package payments

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

var stepStatuses = map[gateway.Status]store.PaymentAttemptStatus{
	gateway.StatusRequiresAction: requiresAction,
	gateway.StatusProcessing:     processing,
	gateway.StatusCapturing:      capturing,
	gateway.StatusSucceeded:      succeeded,
	gateway.StatusFailed:         failed,
}

var authenticationMethods = map[gateway.AuthenticationMethod]store.AuthenticationMethod{
	gateway.AuthenticationThreeDSecure: store.AuthenticationMethodThreeDSecure,
	gateway.AuthenticationDevice:       store.AuthenticationMethodDevice,
	gateway.AuthenticationNone:         store.AuthenticationMethodNone,
}

var authenticationStatuses = map[gateway.AuthenticationStatus]store.AuthenticationStatus{
	gateway.AuthenticationAuthenticated: store.AuthenticationStatusAuthenticated,
	gateway.AuthenticationAttempted:     store.AuthenticationStatusAttempted,
	gateway.AuthenticationFailed:        store.AuthenticationStatusFailed,
	gateway.AuthenticationUnavailable:   store.AuthenticationStatusUnavailable,
}

func stepUpdate(a store.PaymentAttempt, s gateway.Step, now time.Time) (store.UpdatePaymentAttemptParams, error) {
	if err := s.Validate(); err != nil {
		return store.UpdatePaymentAttemptParams{}, fmt.Errorf("gateway step for attempt %s: %w", a.ID, err)
	}
	p := attemptUpdate(a)
	p.Status = stepStatuses[s.Status]
	p.NextAction = nil

	if s.GatewayData != nil {
		p.GatewayData = s.GatewayData
	}
	if s.NextAction != nil {
		b, err := json.Marshal(s.NextAction)
		if err != nil {
			return store.UpdatePaymentAttemptParams{}, fmt.Errorf("encode next action: %w", err)
		}
		p.NextAction = b
	}
	if s.PaymentMethodDetails != nil {
		b, err := json.Marshal(s.PaymentMethodDetails)
		if err != nil {
			return store.UpdatePaymentAttemptParams{}, fmt.Errorf("encode payment method details: %w", err)
		}
		p.PaymentMethodDetails = b
	}
	if s.Authentication != nil {
		p.AuthenticationMethod = store.NullAuthenticationMethod{AuthenticationMethod: authenticationMethods[s.Authentication.Method], Valid: true}
		p.AuthenticationStatus = store.NullAuthenticationStatus{}
		if s.Authentication.Status != nil {
			p.AuthenticationStatus = store.NullAuthenticationStatus{AuthenticationStatus: authenticationStatuses[*s.Authentication.Status], Valid: true}
		}
		p.ECI = s.Authentication.ECI
		p.LiabilityShift = s.Authentication.LiabilityShift
	}
	if s.Failure != nil {
		p.FailureCode = ptr.To(string(s.Failure.Code))
		p.GatewayFailureCode = nil
		if s.Failure.GatewayCode != "" {
			p.GatewayFailureCode = ptr.To(s.Failure.GatewayCode)
		}
	}
	if p.Status == capturing && a.Status != capturing {
		p.CapturingAt = &now
		p.CaptureSentAt = &now
	}
	return p, nil
}

func processingError(a store.PaymentAttempt) store.UpdatePaymentAttemptParams {
	p := attemptUpdate(a)
	p.Status = failed
	p.NextAction = nil
	p.FailureCode = ptr.To(string(gateway.FailureProcessingError))
	p.GatewayFailureCode = nil
	return p
}

func cancellation(a store.PaymentAttempt, reason store.PaymentAttemptCancellationReason) store.UpdatePaymentAttemptParams {
	p := attemptUpdate(a)
	p.Status = canceled
	p.NextAction = nil
	p.CancellationReason = store.NullPaymentAttemptCancellationReason{PaymentAttemptCancellationReason: reason, Valid: true}
	return p
}

func expiry(a store.PaymentAttempt) store.UpdatePaymentAttemptParams {
	p := attemptUpdate(a)
	p.Status = expired
	p.NextAction = nil
	return p
}
