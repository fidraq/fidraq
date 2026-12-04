package gateway

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStepValidate(t *testing.T) {
	challenge := &NextAction{FormPost: &FormPost{URL: "https://acs.test/challenge", Fields: map[string]string{"creq": "x"}}}
	redirect := &NextAction{Redirect: &Redirect{URL: "https://hooks.gateway.test/3ds"}}
	declined := &Failure{Code: FailureCardDeclined, GatewayCode: "DECLINED"}
	authenticated := AuthenticationAuthenticated
	unknownStatus := AuthenticationStatus("maybe")

	tests := []struct {
		name  string
		step  Step
		valid bool
	}{
		{"challenge", Step{Status: StatusRequiresAction, NextAction: challenge}, true},
		{"requires_action without next action", Step{Status: StatusRequiresAction}, false},
		{"next action without a kind", Step{Status: StatusRequiresAction, NextAction: &NextAction{}}, false},
		{"declined", Step{Status: StatusFailed, Failure: declined}, true},
		{"failed without a reason", Step{Status: StatusFailed}, false},
		{"capturing", Step{Status: StatusCapturing}, true},
		{"succeeded with a failure", Step{Status: StatusSucceeded, Failure: declined}, false},
		{"processing with a next action", Step{Status: StatusProcessing, NextAction: challenge}, false},
		{"a status the gateway does not have", Step{Status: "canceled"}, false},
		{"redirect", Step{Status: StatusRequiresAction, NextAction: redirect}, true},
		{"two kinds at once", Step{Status: StatusRequiresAction, NextAction: &NextAction{FormPost: challenge.FormPost, Redirect: redirect.Redirect}}, false},
		{"form post without fields", Step{Status: StatusRequiresAction, NextAction: &NextAction{FormPost: &FormPost{URL: "https://acs.test"}}}, false},
		{"plain http challenge", Step{Status: StatusRequiresAction, NextAction: &NextAction{Redirect: &Redirect{URL: "http://acs.test"}}}, false},
		{"relative challenge URL", Step{Status: StatusRequiresAction, NextAction: &NextAction{Redirect: &Redirect{URL: "/acs"}}}, false},
		{"made-up failure code", Step{Status: StatusFailed, Failure: &Failure{Code: "card_exploded"}}, false},
		{"empty failure code", Step{Status: StatusFailed, Failure: &Failure{}}, false},
		{"authenticated", Step{Status: StatusCapturing, Authentication: &Authentication{Method: AuthenticationThreeDSecure, Status: &authenticated}}, true},
		{"unknown authentication method", Step{Status: StatusCapturing, Authentication: &Authentication{Method: "sms"}}, false},
		{"unknown authentication status", Step{Status: StatusCapturing, Authentication: &Authentication{Method: AuthenticationThreeDSecure, Status: &unknownStatus}}, false},
		{"empty payment method details", Step{Status: StatusProcessing, PaymentMethodDetails: &PaymentMethodDetails{}}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.step.Validate()
			if tt.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}
