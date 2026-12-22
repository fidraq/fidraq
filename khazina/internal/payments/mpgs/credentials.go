package mpgs

import (
	"regexp"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

const maxPassword = 256

var (
	merchantID  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	gatewayHost = regexp.MustCompile(`^(?:[a-z0-9]+(?:-[a-z0-9]+)*\.gateway|[a-z0-9]+-gateway)\.mastercard\.com$`)
)

func CheckCredentials(host, merchant, password string) error {
	if !gatewayHost.MatchString(host) {
		return &gateway.CredentialError{Field: gateway.CredentialHost}
	}
	if !merchantID.MatchString(merchant) {
		return &gateway.CredentialError{Field: gateway.CredentialMerchantID}
	}
	if password == "" || len(password) > maxPassword {
		return &gateway.CredentialError{Field: gateway.CredentialPassword, MaxLength: maxPassword}
	}
	return nil
}
