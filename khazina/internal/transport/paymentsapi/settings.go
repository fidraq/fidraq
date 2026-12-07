package paymentsapi

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type settings struct {
	s payments.PaymentSettingsService
}

func (h *settings) GetPaymentSettings(ctx context.Context, r *paymentspbv1.GetPaymentSettingsRequest) (*paymentspbv1.PaymentSettings, error) {
	accountID, err := accountOf(ctx, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	got, err := h.s.Get(ctx, payments.GetPaymentSettingsRequest{AccountID: accountID, Environment: env})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return toSettings(*got), nil
}

func (h *settings) UpdatePaymentSettings(ctx context.Context, r *paymentspbv1.UpdatePaymentSettingsRequest) (*paymentspbv1.PaymentSettings, error) {
	accountID, err := accountOf(ctx, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	values := r.GetPaymentSettings()
	var set []string
	if values.GetDefaultCurrencyCode() != "" {
		set = append(set, "default_currency_code")
	}
	fields, err := rpc.Mask(ctx, r.GetUpdateMask(), []string{"default_currency_code"}, set)
	if err != nil {
		return nil, err
	}
	in := payments.UpdatePaymentSettingsRequest{AccountID: accountID, Environment: env}
	if fields["default_currency_code"] {
		code := money.Currency(values.GetDefaultCurrencyCode())
		in.DefaultCurrency = &code
	}
	got, err := h.s.Update(ctx, in)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return toSettings(*got), nil
}

func toSettings(s payments.PaymentSettings) *paymentspbv1.PaymentSettings {
	out := &paymentspbv1.PaymentSettings{
		AccountId:           publicid.Encode(publicid.Account, s.AccountID),
		Environment:         environments[s.Environment],
		DefaultCurrencyCode: string(s.DefaultCurrency),
		CurrencyCodes:       make([]string, 0, len(s.Currencies)),
	}
	for _, c := range s.Currencies {
		out.CurrencyCodes = append(out.CurrencyCodes, string(c))
	}
	if s.UpdatedAt != nil {
		out.UpdateTime = timestamppb.New(*s.UpdatedAt)
	}
	return out
}
