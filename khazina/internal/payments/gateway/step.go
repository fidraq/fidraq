package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"
)

type Status string

const (
	StatusRequiresAction Status = "requires_action"
	StatusProcessing     Status = "processing"
	StatusCapturing      Status = "capturing"
	StatusSucceeded      Status = "succeeded"
	StatusFailed         Status = "failed"
)

type Step struct {
	Status               Status
	NextAction           *NextAction
	GatewayData          json.RawMessage
	PaymentMethodDetails *PaymentMethodDetails
	Authentication       *Authentication
	Failure              *Failure
	PendingCode          string
}

func (s Step) Validate() error {
	switch s.Status {
	case StatusRequiresAction:
		if s.NextAction == nil {
			return errors.New("requires_action step without a next action")
		}
		if err := s.NextAction.Validate(); err != nil {
			return err
		}
	case StatusFailed:
		if s.Failure == nil {
			return errors.New("failed step without a failure")
		}
		if !slices.Contains(failureCodes, s.Failure.Code) {
			return fmt.Errorf("unknown failure code %q", s.Failure.Code)
		}
	case StatusProcessing, StatusCapturing, StatusSucceeded:
	default:
		return fmt.Errorf("a gateway cannot return status %q", s.Status)
	}
	if s.NextAction != nil && s.Status != StatusRequiresAction {
		return fmt.Errorf("%s step with a next action", s.Status)
	}
	if s.Failure != nil && s.Status != StatusFailed {
		return fmt.Errorf("%s step with a failure", s.Status)
	}
	if s.Authentication != nil {
		if err := s.Authentication.Validate(); err != nil {
			return err
		}
	}
	if s.PaymentMethodDetails != nil {
		return s.PaymentMethodDetails.Validate()
	}
	return nil
}

type NextAction struct {
	FormPost    *FormPost    `json:"form_post,omitempty"`
	Redirect    *Redirect    `json:"redirect,omitempty"`
	DeviceCheck *DeviceCheck `json:"device_check,omitempty"`
}

const MaxDeviceCheckWait = 10 * time.Second

type DeviceCheck struct {
	URL       string            `json:"url"`
	Fields    map[string]string `json:"fields"`
	WaitLimit time.Duration     `json:"wait_limit"`
}

type FormPost struct {
	URL    string            `json:"url"`
	Fields map[string]string `json:"fields"`
}

type Redirect struct {
	URL string `json:"url"`
}

func (n NextAction) Kind() string {
	kinds := 0
	kind := ""
	if n.FormPost != nil {
		kinds++
		kind = "form_post"
	}
	if n.Redirect != nil {
		kinds++
		kind = "redirect"
	}
	if n.DeviceCheck != nil {
		kinds++
		kind = "device_check"
	}
	if kinds != 1 {
		return ""
	}
	return kind
}

func (n NextAction) Validate() error {
	switch n.Kind() {
	case "form_post":
		if len(n.FormPost.Fields) == 0 {
			return errors.New("form post without fields")
		}
		return validateURL(n.FormPost.URL)
	case "redirect":
		return validateURL(n.Redirect.URL)
	case "device_check":
		if len(n.DeviceCheck.Fields) == 0 {
			return errors.New("device check without fields")
		}
		if n.DeviceCheck.WaitLimit <= 0 || n.DeviceCheck.WaitLimit > MaxDeviceCheckWait {
			return fmt.Errorf("device check wait limit %s is not between 0 and %s", n.DeviceCheck.WaitLimit, MaxDeviceCheckWait)
		}
		return validateURL(n.DeviceCheck.URL)
	default:
		return errors.New("next action needs exactly one kind")
	}
}

func validateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("next action URL %q is not an absolute https URL", raw)
	}
	return nil
}

type PaymentMethodDetails struct {
	Card *CardDetails `json:"card,omitempty"`
}

type CardDetails struct {
	Brand      string `json:"brand"`
	LocalBrand string `json:"local_brand,omitempty"`
	Last4      string `json:"last4"`
	ExpMonth   int    `json:"exp_month"`
	ExpYear    int    `json:"exp_year"`
	Funding    string `json:"funding,omitempty"`
	Country    string `json:"country,omitempty"`
}

func (p PaymentMethodDetails) Kind() string {
	if p.Card != nil {
		return "card"
	}
	return ""
}

func (p PaymentMethodDetails) Validate() error {
	if p.Kind() == "" {
		return errors.New("payment method details have no kind set")
	}
	return nil
}

type AuthenticationMethod string

const (
	AuthenticationThreeDSecure AuthenticationMethod = "three_d_secure"
	AuthenticationDevice       AuthenticationMethod = "device"
	AuthenticationNone         AuthenticationMethod = "none"
)

type AuthenticationStatus string

const (
	AuthenticationAuthenticated AuthenticationStatus = "authenticated"
	AuthenticationAttempted     AuthenticationStatus = "attempted"
	AuthenticationFailed        AuthenticationStatus = "failed"
	AuthenticationUnavailable   AuthenticationStatus = "unavailable"
)

type Authentication struct {
	Method         AuthenticationMethod
	Status         *AuthenticationStatus
	ECI            *string
	LiabilityShift *bool
}

func (a Authentication) Validate() error {
	if !slices.Contains([]AuthenticationMethod{AuthenticationThreeDSecure, AuthenticationDevice, AuthenticationNone}, a.Method) {
		return fmt.Errorf("unknown authentication method %q", a.Method)
	}
	statuses := []AuthenticationStatus{AuthenticationAuthenticated, AuthenticationAttempted, AuthenticationFailed, AuthenticationUnavailable}
	if a.Status != nil && !slices.Contains(statuses, *a.Status) {
		return fmt.Errorf("unknown authentication status %q", *a.Status)
	}
	return nil
}

type Failure struct {
	Code        FailureCode
	GatewayCode string
}

type FailureCode string

const (
	FailureCardDeclined              FailureCode = "card_declined"
	FailureInsufficientFunds         FailureCode = "insufficient_funds"
	FailureExpiredCard               FailureCode = "expired_card"
	FailureIncorrectCVC              FailureCode = "incorrect_cvc"
	FailureAuthenticationFailed      FailureCode = "authentication_failed"
	FailureAuthenticationUnavailable FailureCode = "authentication_unavailable"
	FailureBlocked                   FailureCode = "blocked"
	FailureCustomerAborted           FailureCode = "customer_aborted"
	FailureCardNotSupported          FailureCode = "card_not_supported"
	FailureRetryLimitExceeded        FailureCode = "retry_limit_exceeded"
	FailureProcessingError           FailureCode = "processing_error"
)

var failureCodes = []FailureCode{
	FailureCardDeclined,
	FailureInsufficientFunds,
	FailureExpiredCard,
	FailureIncorrectCVC,
	FailureAuthenticationFailed,
	FailureAuthenticationUnavailable,
	FailureBlocked,
	FailureCustomerAborted,
	FailureCardNotSupported,
	FailureRetryLimitExceeded,
	FailureProcessingError,
}

func FailureCodes() []FailureCode {
	return slices.Clone(failureCodes)
}
