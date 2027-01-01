package money

import (
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEveryCurrencyHasItsISODecimals(t *testing.T) {
	for code, want := range map[Currency]int32{"BHD": 3, "KWD": 3, "IQD": 3, "SAR": 2, "USD": 2, "EUR": 2, "JPY": 0, "KRW": 0} {
		got, err := code.Exponent()
		require.NoError(t, err, code)
		assert.Equal(t, want, got, code)
	}
	for _, code := range []Currency{"XAU", "XDR", "CLF", "XXX", "ABC", "bhd", ""} {
		_, err := code.Exponent()
		assert.ErrorIs(t, err, ErrUnknownCurrency, "%q is not money anyone can pay with", code)
	}
}

func TestAWithdrawnCurrencyStillReadsOldAmountsButIsNotCurrent(t *testing.T) {
	exponents["ZZW"], withdrawn["ZZW"] = 2, true
	t.Cleanup(func() { delete(exponents, "ZZW"); delete(withdrawn, "ZZW") })

	shown, err := MinorAmount(1250).Format("ZZW")
	require.NoError(t, err)
	assert.Equal(t, "12.50", shown)
	assert.False(t, Currency("ZZW").Current())
	assert.True(t, Currency("SAR").Current())
	assert.False(t, Currency("XAU").Current())
}

func TestAmountsFollowTheirCurrencysDecimals(t *testing.T) {
	for _, c := range []struct {
		amount   string
		currency Currency
		minor    MinorAmount
		shown    string
	}{
		{"12.5", "SAR", 1250, "12.50"},
		{"1500", "JPY", 1500, "1500"},
		{"0.001", "KWD", 1, "0.001"},
	} {
		minor, err := ParseDecimalString(c.amount, c.currency)
		require.NoError(t, err)
		assert.Equal(t, c.minor, minor)
		shown, err := minor.Format(c.currency)
		require.NoError(t, err)
		assert.Equal(t, c.shown, shown)
	}
	_, err := ParseDecimalString("1.5", "JPY")
	assert.ErrorIs(t, err, ErrInvalidPrecision)
	_, err = ParseDecimalString("1.255", "SAR")
	assert.ErrorIs(t, err, ErrInvalidPrecision)
}

func TestParseDecimalString(t *testing.T) {
	tests := []struct {
		name     string
		amount   string
		expected MinorAmount
	}{
		{name: "whole_amount", amount: "15", expected: 15000},
		{name: "three_decimal_places", amount: "1.250", expected: 1250},
		{name: "smallest_bhd_unit", amount: "0.001", expected: 1},
		{name: "negative_amount", amount: "-1.250", expected: -1250},
		{name: "maximum_minor_amount", amount: "9223372036854775.807", expected: MinorAmount(math.MaxInt64)},
		{name: "minimum_minor_amount", amount: "-9223372036854775.808", expected: MinorAmount(math.MinInt64)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			amount, err := ParseDecimalString(tt.amount, Currency("BHD"))
			require.NoError(t, err)
			assert.Equal(t, tt.expected, amount)
		})
	}
}

func TestParseDecimalStringRejectsUnsupportedValues(t *testing.T) {
	tests := []struct {
		name     string
		amount   string
		currency Currency
		err      error
	}{
		{name: "excess_precision", amount: "1.0001", currency: Currency("BHD"), err: ErrInvalidPrecision},
		{name: "positive_overflow", amount: "9223372036854775.808", currency: Currency("BHD"), err: ErrAmountOutOfRange},
		{name: "negative_overflow", amount: "-9223372036854775.809", currency: Currency("BHD"), err: ErrAmountOutOfRange},
		{name: "invalid_decimal", amount: "not-money", currency: Currency("BHD"), err: ErrInvalidDecimal},
		{name: "exponent", amount: "1e3", currency: Currency("BHD"), err: ErrInvalidDecimal},
		{name: "huge_exponent", amount: "1e999999999", currency: Currency("BHD"), err: ErrInvalidDecimal},
		{name: "plus_sign", amount: "+5", currency: Currency("BHD"), err: ErrInvalidDecimal},
		{name: "bare_point", amount: ".5", currency: Currency("BHD"), err: ErrInvalidDecimal},
		{name: "trailing_point", amount: "5.", currency: Currency("BHD"), err: ErrInvalidDecimal},
		{name: "spaces", amount: " 5", currency: Currency("BHD"), err: ErrInvalidDecimal},
		{name: "too_many_digits", amount: "123456789012345678901", currency: Currency("BHD"), err: ErrInvalidDecimal},
		{name: "unknown_currency", amount: "1", currency: Currency("XAU"), err: ErrUnknownCurrency},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseDecimalString(tt.amount, tt.currency)
			assert.True(t, errors.Is(err, tt.err))
		})
	}
}

func TestMinorAmountFormat(t *testing.T) {
	formatted, err := MinorAmount(15000).Format(Currency("BHD"))
	require.NoError(t, err)
	assert.Equal(t, "15.000", formatted)

	formatted, err = MinorAmount(1).Format(Currency("BHD"))
	require.NoError(t, err)
	assert.Equal(t, "0.001", formatted)

	_, err = MinorAmount(15000).Format(Currency("XAU"))
	assert.ErrorIs(t, err, ErrUnknownCurrency)
}

func TestAnAmountSplitsIntoWholeAndFractionDigitsAsItIsShown(t *testing.T) {
	for _, c := range []struct {
		amount          MinorAmount
		currency        Currency
		whole, fraction string
	}{{12500, "BHD", "12", "500"}, {5, "BHD", "0", "005"}, {1250, "SAR", "12", "50"}, {12500, "JPY", "12500", ""}} {
		whole, fraction, err := c.amount.Digits(c.currency)
		require.NoError(t, err)
		assert.Equal(t, [2]string{c.whole, c.fraction}, [2]string{whole, fraction}, "%d %s", c.amount, c.currency)
	}
	_, _, err := MinorAmount(1).Digits("XXX")
	require.ErrorIs(t, err, ErrUnknownCurrency)
}
