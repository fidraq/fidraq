package money

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/shopspring/decimal"
)

var (
	ErrUnknownCurrency  = errors.New("not an ISO 4217 currency")
	ErrInvalidDecimal   = errors.New("invalid decimal amount")
	ErrInvalidPrecision = errors.New("amount has more precision than currency supports")
	ErrAmountOutOfRange = errors.New("amount is outside the supported range")
)

var plainDecimal = regexp.MustCompile(`^-?[0-9]{1,20}(\.[0-9]{1,20})?$`)

type MinorAmount int64

type Currency string

func (c Currency) Validate() error {
	_, err := c.Exponent()
	return err
}

func (c Currency) Current() bool {
	_, known := exponents[c]
	return known && !withdrawn[c]
}

func (c Currency) Exponent() (int32, error) {
	exponent, ok := exponents[c]
	if !ok {
		return 0, fmt.Errorf("%w: %q", ErrUnknownCurrency, c)
	}
	return exponent, nil
}

func ParseDecimalString(value string, currency Currency) (MinorAmount, error) {
	if !plainDecimal.MatchString(value) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidDecimal, value)
	}
	amount, err := decimal.NewFromString(value)
	if err != nil {
		return 0, fmt.Errorf("%w: %q", ErrInvalidDecimal, value)
	}

	exponent, err := currency.Exponent()
	if err != nil {
		return 0, err
	}

	scaled := amount.Shift(exponent)
	if !scaled.Equal(scaled.Truncate(0)) {
		return 0, fmt.Errorf("%w: %s %s", ErrInvalidPrecision, amount.String(), currency)
	}

	integer := scaled.BigInt()
	if !integer.IsInt64() {
		return 0, fmt.Errorf("%w: %s %s", ErrAmountOutOfRange, amount.String(), currency)
	}

	return MinorAmount(integer.Int64()), nil
}

func HasEveryMinorDigit(value string, currency Currency) (bool, error) {
	exponent, err := currency.Exponent()
	if err != nil {
		return false, err
	}
	_, fraction, dotted := strings.Cut(value, ".")
	return len(fraction) == int(exponent) && dotted == (exponent > 0), nil
}

func (a MinorAmount) decimal(currency Currency) (decimal.Decimal, error) {
	exponent, err := currency.Exponent()
	if err != nil {
		return decimal.Decimal{}, err
	}

	return decimal.NewFromInt(int64(a)).Shift(-exponent), nil
}

func (a MinorAmount) Format(currency Currency) (string, error) {
	exponent, err := currency.Exponent()
	if err != nil {
		return "", err
	}

	amount, err := a.decimal(currency)
	if err != nil {
		return "", err
	}
	return amount.StringFixed(exponent), nil
}

func (a MinorAmount) Digits(currency Currency) (whole, fraction string, err error) {
	formatted, err := a.Format(currency)
	if err != nil {
		return "", "", err
	}
	whole, fraction, _ = strings.Cut(formatted, ".")
	return whole, fraction, nil
}
