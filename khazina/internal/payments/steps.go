package payments

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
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

func stepUpdate(a store.PaymentAttempt, s gateway.Step, now time.Time) (attemptChange, error) {
	if err := s.Validate(); err != nil {
		return attemptChange{}, fmt.Errorf("gateway step for attempt %s: %w", a.ID, err)
	}
	c := changeOf(a)
	p := &c.next
	p.Status = stepStatuses[s.Status]
	p.NextAction = nil
	p.GatewayFailureCode = nil

	if s.GatewayData != nil {
		p.GatewayData = s.GatewayData
	}
	if s.NextAction != nil {
		b, err := json.Marshal(s.NextAction)
		if err != nil {
			return attemptChange{}, fmt.Errorf("encode next action: %w", err)
		}
		p.NextAction = b
	}
	if s.Status == gateway.StatusRequiresAction && backFromBank(a) {
		p.Status = processing
		p.NextAction = nil
	}
	if p.Status == processing {
		p.GatewayFailureCode = orNil(s.PendingCode)
	}
	if s.PaymentMethodDetails != nil {
		b, err := json.Marshal(s.PaymentMethodDetails)
		if err != nil {
			return attemptChange{}, fmt.Errorf("encode payment method details: %w", err)
		}
		p.PaymentMethodDetails = b
	}
	if s.Authentication != nil {
		p.AuthenticationMethod = ptr.To(authenticationMethods[s.Authentication.Method])
		p.AuthenticationStatus = nil
		if s.Authentication.Status != nil {
			p.AuthenticationStatus = ptr.To(authenticationStatuses[*s.Authentication.Status])
		}
		p.ECI = s.Authentication.ECI
		p.LiabilityShift = s.Authentication.LiabilityShift
	}
	if s.Failure != nil {
		p.FailureCode = ptr.To(string(s.Failure.Code))
		p.GatewayFailureCode = orNil(s.Failure.GatewayCode)
	}
	if p.Status == capturing && a.Status != capturing {
		p.CapturingAt = &now
		p.CaptureSentAt = &now
	}
	return c, nil
}

func processingError(a store.PaymentAttempt) attemptChange {
	c := changeOf(a)
	p := &c.next
	p.Status = failed
	p.NextAction = nil
	p.FailureCode = ptr.To(string(gateway.FailureProcessingError))
	p.GatewayFailureCode = nil
	return c
}

func cancellation(a store.PaymentAttempt, reason store.PaymentAttemptCancellationReason) attemptChange {
	c := changeOf(a)
	p := &c.next
	p.Status = canceled
	p.NextAction = nil
	p.CancellationReason = &reason
	return c
}

func expiry(a store.PaymentAttempt) attemptChange {
	c := changeOf(a)
	p := &c.next
	p.Status = expired
	p.NextAction = nil
	return c
}

func timeUp(a store.PaymentAttempt) attemptChange {
	if a.Status != processing {
		return expiry(a)
	}
	c := changeOf(a)
	p := &c.next
	p.Status = failed
	p.NextAction = nil
	p.FailureCode = ptr.To(string(gateway.FailureAuthenticationUnavailable))
	p.AuthenticationStatus = ptr.To(store.AuthenticationStatusUnavailable)
	return c
}

func bankReturn(a store.PaymentAttempt, now time.Time) (attemptChange, bool) {
	if _, checking := deviceCheckWait(a); checking || backFromBank(a) || a.Status != requiresAction && a.Status != processing {
		return attemptChange{}, false
	}
	c := changeOf(a)
	p := &c.next
	p.Status = processing
	p.NextAction = nil
	if limit := now.Add(returnedAnswerWait); limit.Before(a.ExpiresAt) {
		p.ExpiresAt = limit
	}
	return c, true
}

func backFromBank(a store.PaymentAttempt) bool {
	return a.Status == processing && !a.ExpiresAt.After(a.UpdatedAt.Add(returnedAnswerWait))
}
