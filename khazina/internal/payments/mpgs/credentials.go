package mpgs

import (
	"errors"
	"fmt"
	"regexp"
)

const maxPassword = 256

var (
	merchantID  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	gatewayHost = regexp.MustCompile(`^(?:[a-z0-9]+(?:-[a-z0-9]+)*\.gateway|[a-z0-9]+-gateway)\.mastercard\.com$`)
)

func CheckCredentials(host, merchant, password string) error {
	if !gatewayHost.MatchString(host) {
		return fmt.Errorf("the host %q is not a Mastercard Gateway host (like ap-gateway.mastercard.com or yourbank.gateway.mastercard.com)", host)
	}
	if !merchantID.MatchString(merchant) {
		return errors.New("the merchant id must be 1 to 40 letters, digits, '-' or '_'")
	}
	if password == "" || len(password) > maxPassword {
		return fmt.Errorf("the API password must be 1 to %d characters", maxPassword)
	}
	return nil
}
