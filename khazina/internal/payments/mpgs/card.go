package mpgs

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

func shownCard(ctx context.Context, c *mpgs.Card) *gateway.PaymentMethodDetails {
	if c == nil {
		return nil
	}
	card, err := cardDetails(c)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("alert", "gateway_unexpected").Msg("mpgs card details could not be read; the payment goes on without them")
		return nil
	}
	return &gateway.PaymentMethodDetails{Card: card}
}

func cardDetails(c *mpgs.Card) (*gateway.CardDetails, error) {
	if len(c.Number) < 4 {
		return nil, fmt.Errorf("mpgs card number has %d characters, too few to show", len(c.Number))
	}
	last4 := c.Number[len(c.Number)-4:]
	if _, err := strconv.Atoi(last4); err != nil {
		return nil, errors.New("mpgs card number does not end in four digits")
	}
	month, err := strconv.Atoi(c.Expiry.Month)
	if err != nil || month < 1 || month > 12 {
		return nil, fmt.Errorf("mpgs card expiry month %q", c.Expiry.Month)
	}
	year, err := strconv.Atoi(c.Expiry.Year)
	if err != nil || len(c.Expiry.Year) != 2 {
		return nil, fmt.Errorf("mpgs card expiry year %q", c.Expiry.Year)
	}
	return &gateway.CardDetails{
		Brand:      strings.ToLower(c.Brand),
		LocalBrand: localBrand(c.LocalBrand),
		Last4:      last4,
		ExpMonth:   month,
		ExpYear:    2000 + year,
		Funding:    funding(c.FundingMethod),
		Country:    c.IssuerCountryCode,
	}, nil
}

func localBrand(b string) string {
	if strings.HasPrefix(b, "MADA") {
		return "mada"
	}
	return strings.ToLower(b)
}

func funding(f string) string {
	if f == "UNKNOWN" {
		return ""
	}
	return strings.ToLower(f)
}
