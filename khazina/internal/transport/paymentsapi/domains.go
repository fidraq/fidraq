package paymentsapi

import (
	"context"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type domains struct {
	s payments.PaymentMethodDomainService
}

func (h *domains) CreatePaymentMethodDomain(ctx context.Context, r *paymentspbv1.CreatePaymentMethodDomainRequest) (*paymentspbv1.PaymentMethodDomain, error) {
	accountID, err := accountOf(ctx, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	d := r.GetPaymentMethodDomain()
	return domainOut(ctx)(h.s.Create(ctx, payments.CreatePaymentMethodDomainRequest{
		AccountID:   accountID,
		Environment: env,
		DomainName:  d.GetDomainName(),
		Enabled:     d.Enabled,
	}))
}

func (h *domains) GetPaymentMethodDomain(ctx context.Context, r *paymentspbv1.GetPaymentMethodDomainRequest) (*paymentspbv1.PaymentMethodDomain, error) {
	id, err := rpc.Decode(ctx, publicid.Domain, r.PaymentMethodDomainId)
	if err != nil {
		return nil, err
	}
	return domainOut(ctx)(h.s.Get(ctx, payments.GetPaymentMethodDomainRequest{ID: id}))
}

func (h *domains) ListPaymentMethodDomains(ctx context.Context, r *paymentspbv1.ListPaymentMethodDomainsRequest) (*paymentspbv1.ListPaymentMethodDomainsResponse, error) {
	accountID, err := accountOf(ctx, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	list, err := h.s.List(ctx, payments.ListPaymentMethodDomainsRequest{AccountID: accountID, Environment: env, Page: page})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	items, err := listOf(list.Items, toDomain)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &paymentspbv1.ListPaymentMethodDomainsResponse{PaymentMethodDomains: items, NextPageToken: rpc.TokenOf(list.Next)}, nil
}

func (h *domains) UpdatePaymentMethodDomain(ctx context.Context, r *paymentspbv1.UpdatePaymentMethodDomainRequest) (*paymentspbv1.PaymentMethodDomain, error) {
	id, err := rpc.Decode(ctx, publicid.Domain, r.PaymentMethodDomainId)
	if err != nil {
		return nil, err
	}
	d := r.GetPaymentMethodDomain()
	var set []string
	if d.Enabled != nil {
		set = append(set, "enabled")
	}
	fields, err := rpc.Mask(ctx, r.GetUpdateMask(), []string{"enabled"}, set)
	if err != nil {
		return nil, err
	}
	in := payments.UpdatePaymentMethodDomainRequest{ID: id}
	if fields["enabled"] {
		enabled := d.GetEnabled()
		in.Enabled = &enabled
	}
	return domainOut(ctx)(h.s.Update(ctx, in))
}

func domainOut(ctx context.Context) func(*payments.PaymentMethodDomain, error) (*paymentspbv1.PaymentMethodDomain, error) {
	return func(d *payments.PaymentMethodDomain, err error) (*paymentspbv1.PaymentMethodDomain, error) {
		if err != nil {
			return nil, apierr.From(ctx, err)
		}
		out, err := toDomain(*d)
		if err != nil {
			return nil, apierr.From(ctx, err)
		}
		return out, nil
	}
}
