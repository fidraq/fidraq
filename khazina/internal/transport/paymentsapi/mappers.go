package paymentsapi

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/idempotency"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

var (
	environments = map[store.Environment]paymentspbv1.Environment{
		store.EnvironmentTest: paymentspbv1.Environment_ENVIRONMENT_TEST,
		store.EnvironmentLive: paymentspbv1.Environment_ENVIRONMENT_LIVE,
	}
	intentStates = map[store.PaymentIntentStatus]paymentspbv1.PaymentIntent_State{
		store.PaymentIntentStatusRequiresPaymentMethod: paymentspbv1.PaymentIntent_STATE_REQUIRES_PAYMENT_METHOD,
		store.PaymentIntentStatusRequiresAction:        paymentspbv1.PaymentIntent_STATE_REQUIRES_ACTION,
		store.PaymentIntentStatusProcessing:            paymentspbv1.PaymentIntent_STATE_PROCESSING,
		store.PaymentIntentStatusSucceeded:             paymentspbv1.PaymentIntent_STATE_SUCCEEDED,
		store.PaymentIntentStatusCanceled:              paymentspbv1.PaymentIntent_STATE_CANCELED,
	}
	intentCancellations = map[store.PaymentIntentCancellationReason]paymentspbv1.PaymentIntent_CancellationReason{
		store.PaymentIntentCancellationReasonMerchantCanceled: paymentspbv1.PaymentIntent_CANCELLATION_REASON_MERCHANT_CANCELED,
		store.PaymentIntentCancellationReasonExpired:          paymentspbv1.PaymentIntent_CANCELLATION_REASON_EXPIRED,
	}
	uiModes = map[store.CheckoutUiMode]paymentspbv1.UiMode{
		store.CheckoutUiModeHostedPage:   paymentspbv1.UiMode_UI_MODE_HOSTED_PAGE,
		store.CheckoutUiModeEmbeddedPage: paymentspbv1.UiMode_UI_MODE_EMBEDDED_PAGE,
		store.CheckoutUiModeElements:     paymentspbv1.UiMode_UI_MODE_ELEMENTS,
	}
	sessionStates = map[store.CheckoutSessionStatus]paymentspbv1.CheckoutSession_State{
		store.CheckoutSessionStatusOpen:     paymentspbv1.CheckoutSession_STATE_OPEN,
		store.CheckoutSessionStatusComplete: paymentspbv1.CheckoutSession_STATE_COMPLETE,
		store.CheckoutSessionStatusExpired:  paymentspbv1.CheckoutSession_STATE_EXPIRED,
		store.CheckoutSessionStatusCanceled: paymentspbv1.CheckoutSession_STATE_CANCELED,
	}
	attemptStates = map[store.PaymentAttemptStatus]paymentspbv1.Attempt_State{
		store.PaymentAttemptStatusCreated:        paymentspbv1.Attempt_STATE_CREATED,
		store.PaymentAttemptStatusRequiresAction: paymentspbv1.Attempt_STATE_REQUIRES_ACTION,
		store.PaymentAttemptStatusProcessing:     paymentspbv1.Attempt_STATE_PROCESSING,
		store.PaymentAttemptStatusCapturing:      paymentspbv1.Attempt_STATE_CAPTURING,
		store.PaymentAttemptStatusSucceeded:      paymentspbv1.Attempt_STATE_SUCCEEDED,
		store.PaymentAttemptStatusFailed:         paymentspbv1.Attempt_STATE_FAILED,
		store.PaymentAttemptStatusExpired:        paymentspbv1.Attempt_STATE_EXPIRED,
		store.PaymentAttemptStatusCanceled:       paymentspbv1.Attempt_STATE_CANCELED,
	}
	attemptCancellations = map[store.PaymentAttemptCancellationReason]paymentspbv1.Attempt_CancellationReason{
		store.PaymentAttemptCancellationReasonMerchantCanceled: paymentspbv1.Attempt_CANCELLATION_REASON_MERCHANT_CANCELED,
		store.PaymentAttemptCancellationReasonCustomerCanceled: paymentspbv1.Attempt_CANCELLATION_REASON_CUSTOMER_CANCELED,
	}
	attemptMethods = map[store.PaymentMethodType]paymentspbv1.Attempt_Method{
		store.PaymentMethodTypeCard:     paymentspbv1.Attempt_METHOD_CARD,
		store.PaymentMethodTypeApplePay: paymentspbv1.Attempt_METHOD_APPLE_PAY,
	}
	authenticationMethods = map[store.AuthenticationMethod]paymentspbv1.Authentication_Method{
		store.AuthenticationMethodThreeDSecure: paymentspbv1.Authentication_METHOD_THREE_D_SECURE,
		store.AuthenticationMethodDevice:       paymentspbv1.Authentication_METHOD_DEVICE,
		store.AuthenticationMethodNone:         paymentspbv1.Authentication_METHOD_NONE,
	}
	authenticationResults = map[store.AuthenticationStatus]paymentspbv1.Authentication_Result{
		store.AuthenticationStatusAuthenticated: paymentspbv1.Authentication_RESULT_AUTHENTICATED,
		store.AuthenticationStatusAttempted:     paymentspbv1.Authentication_RESULT_ATTEMPTED,
		store.AuthenticationStatusFailed:        paymentspbv1.Authentication_RESULT_FAILED,
		store.AuthenticationStatusUnavailable:   paymentspbv1.Authentication_RESULT_UNAVAILABLE,
	}
)

func where(ctx context.Context, rawAccount string, rawEnv paymentspbv1.Environment) (uuid.UUID, store.Environment, error) {
	caller, err := payments.CallerFrom(ctx)
	if err != nil {
		return uuid.Nil, "", apierr.From(ctx, err)
	}
	key, isKey := caller.(payments.APIKey)
	if !isKey {
		if rawAccount == "" {
			return uuid.Nil, "", apierr.New(ctx, connect.CodeInvalidArgument, reason.FieldRequired, reason.Params{"field": "account_id"})
		}
		if rawEnv == paymentspbv1.Environment_ENVIRONMENT_UNSPECIFIED {
			return uuid.Nil, "", apierr.New(ctx, connect.CodeInvalidArgument, reason.FieldRequired, reason.Params{"field": "environment"})
		}
	}
	accountID := key.AccountID
	if rawAccount != "" {
		if accountID, err = rpc.Decode(ctx, publicid.Account, rawAccount); err != nil {
			return uuid.Nil, "", err
		}
		if isKey && accountID != key.AccountID {
			return uuid.Nil, "", apierr.New(ctx, connect.CodePermissionDenied, reason.APIKeyAccountMismatch)
		}
	}
	env := key.Environment
	if rawEnv != paymentspbv1.Environment_ENVIRONMENT_UNSPECIFIED {
		if env, err = rpc.Reverse(ctx, environments, rawEnv, "environment"); err != nil {
			return uuid.Nil, "", err
		}
		if isKey && env != key.Environment {
			return uuid.Nil, "", apierr.New(ctx, connect.CodePermissionDenied, keyOnly[key.Environment])
		}
	}
	return accountID, env, nil
}

var keyOnly = map[store.Environment]reason.Reason{
	store.EnvironmentTest: reason.APIKeyTestOnly,
	store.EnvironmentLive: reason.APIKeyLiveOnly,
}

func customerOf(c *paymentspbv1.CustomerDetails) payments.CustomerDetails {
	return payments.CustomerDetails{Name: c.GetName(), Phone: c.GetPhone(), Email: c.GetEmail()}
}

func toCustomer(c payments.CustomerDetails) *paymentspbv1.CustomerDetails {
	return &paymentspbv1.CustomerDetails{Name: c.Name, Phone: c.Phone, Email: c.Email}
}

func toIntent(p payments.PaymentIntent) (*paymentspbv1.PaymentIntent, error) {
	env, err := rpc.Mapped(environments, p.Environment)
	if err != nil {
		return nil, err
	}
	state, err := rpc.Mapped(intentStates, p.Status)
	if err != nil {
		return nil, err
	}
	reason, err := rpc.Optional(intentCancellations, p.CancellationReason)
	if err != nil {
		return nil, err
	}
	amount, err := p.Amount.Format(p.Currency)
	if err != nil {
		return nil, err
	}
	return &paymentspbv1.PaymentIntent{
		Id:                 publicid.Encode(publicid.Intent, p.ID),
		AccountId:          publicid.Encode(publicid.Account, p.AccountID),
		Environment:        env,
		Amount:             amount,
		CurrencyCode:       string(p.Currency),
		State:              state,
		CancellationReason: reason,
		Metadata:           p.Metadata,
		Description:        p.Description,
		ExternalId:         p.ExternalID,
		Payer:              toCustomer(p.Payer),
		SucceedTime:        rpc.Timestamp(p.SucceededAt),
		CancelTime:         rpc.Timestamp(p.CanceledAt),
		CreateTime:         timestamppb.New(p.CreatedAt),
		UpdateTime:         timestamppb.New(p.UpdatedAt),
	}, nil
}

func toSession(s payments.CheckoutSession) (*paymentspbv1.CheckoutSession, error) {
	env, err := rpc.Mapped(environments, s.Environment)
	if err != nil {
		return nil, err
	}
	state, err := rpc.Mapped(sessionStates, s.Status)
	if err != nil {
		return nil, err
	}
	intent, err := toIntent(s.Intent)
	if err != nil {
		return nil, err
	}
	mode, err := rpc.Mapped(uiModes, s.UIMode)
	if err != nil {
		return nil, err
	}
	out := &paymentspbv1.CheckoutSession{
		UiMode:         mode,
		ReturnUrl:      s.ReturnURL,
		Id:             publicid.Encode(publicid.Session, s.ID),
		AccountId:      publicid.Encode(publicid.Account, s.AccountID),
		Environment:    env,
		PaymentIntent:  intent,
		State:          state,
		Customer:       toCustomer(s.Customer),
		CustomerFields: toFields(s.Fields),
		Url:            s.URL,
		ExpireTime:     timestamppb.New(s.ExpiresAt),
		CompleteTime:   rpc.Timestamp(s.CompletedAt),
		CancelTime:     rpc.Timestamp(s.CanceledAt),
		CreateTime:     timestamppb.New(s.CreatedAt),
		UpdateTime:     timestamppb.New(s.UpdatedAt),
	}
	if s.LinkID != nil {
		out.PaymentLinkId = publicid.Encode(publicid.Link, *s.LinkID)
	}
	if s.UIMode != store.CheckoutUiModeHostedPage {
		out.ClientSecret = s.ClientSecret
	}
	return out, nil
}

func toLink(l payments.PaymentLink) (*paymentspbv1.PaymentLink, error) {
	env, err := rpc.Mapped(environments, l.Environment)
	if err != nil {
		return nil, err
	}
	amount, err := l.Amount.Format(l.Currency)
	if err != nil {
		return nil, err
	}
	return &paymentspbv1.PaymentLink{
		Id:             publicid.Encode(publicid.Link, l.ID),
		AccountId:      publicid.Encode(publicid.Account, l.AccountID),
		Environment:    env,
		Amount:         amount,
		CurrencyCode:   string(l.Currency),
		Description:    l.Description,
		Metadata:       l.Metadata,
		Active:         l.IsActive,
		Url:            l.URL,
		ExpireTime:     rpc.Timestamp(l.ExpiresAt),
		CreateTime:     timestamppb.New(l.CreatedAt),
		UpdateTime:     timestamppb.New(l.UpdatedAt),
		CustomerFields: toFields(l.Fields),
	}, nil
}

func toAttempt(a payments.Attempt) (*paymentspbv1.Attempt, error) {
	method, err := rpc.Mapped(attemptMethods, a.Method)
	if err != nil {
		return nil, err
	}
	state, err := rpc.Mapped(attemptStates, a.Status)
	if err != nil {
		return nil, err
	}
	reason, err := rpc.Optional(attemptCancellations, a.CancellationReason)
	if err != nil {
		return nil, err
	}
	authMethod, err := rpc.Optional(authenticationMethods, a.Authentication.Method)
	if err != nil {
		return nil, err
	}
	authResult, err := rpc.Optional(authenticationResults, a.Authentication.Status)
	if err != nil {
		return nil, err
	}
	return &paymentspbv1.Attempt{
		Id:                   publicid.Encode(publicid.Attempt, a.ID),
		PaymentIntentId:      publicid.Encode(publicid.Intent, a.IntentID),
		GatewayId:            publicid.Encode(publicid.Gateway, a.GatewayID),
		Method:               method,
		State:                state,
		CancellationReason:   reason,
		PaymentMethodDetails: toMethodDetails(a.PaymentMethodDetails),
		Authentication: &paymentspbv1.Authentication{
			Method:         authMethod,
			Result:         authResult,
			Eci:            a.Authentication.ECI,
			LiabilityShift: a.Authentication.LiabilityShift,
		},
		FailureCode:        a.FailureCode,
		GatewayFailureCode: a.GatewayFailureCode,
		GatewayReference:   a.GatewayReference,
		Customer:           toCustomer(a.Customer),
		ExpireTime:         timestamppb.New(a.ExpiresAt),
		CreateTime:         timestamppb.New(a.CreatedAt),
		UpdateTime:         timestamppb.New(a.UpdatedAt),
	}, nil
}

func toMethodDetails(d *gateway.PaymentMethodDetails) *paymentspbv1.PaymentMethodDetails {
	if d == nil || d.Card == nil {
		return nil
	}
	c := d.Card
	return &paymentspbv1.PaymentMethodDetails{Details: &paymentspbv1.PaymentMethodDetails_Card{Card: &paymentspbv1.CardDetails{
		Brand: c.Brand, LocalBrand: c.LocalBrand, Last4: c.Last4, ExpiryMonth: int32(c.ExpMonth), ExpiryYear: int32(c.ExpYear), Funding: c.Funding, RegionCode: c.Country,
	}}}
}

func toGatewayRequest(r payments.GatewayRequest) *paymentspbv1.GatewayRequest {
	out := &paymentspbv1.GatewayRequest{
		Id:              publicid.Encode(publicid.GatewayRequest, r.ID),
		HttpMethod:      r.Method,
		Url:             r.URL,
		RequestHeaders:  r.RequestHeaders,
		RequestBody:     r.RequestBody,
		ResponseHeaders: r.ResponseHeaders,
		ResponseBody:    r.ResponseBody,
		HttpStatus:      int32(r.HTTPStatus),
		Error:           r.Error,
		StartTime:       timestamppb.New(r.StartedAt),
		FinishTime:      rpc.Timestamp(r.FinishedAt),
	}
	if r.AttemptID != nil {
		out.AttemptId = publicid.Encode(publicid.Attempt, *r.AttemptID)
	}
	return out
}

func listOf[T, P any](items []T, convert func(T) (P, error)) ([]P, error) {
	out := make([]P, 0, len(items))
	for _, item := range items {
		p, err := convert(item)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func toDomain(d payments.PaymentMethodDomain) (*paymentspbv1.PaymentMethodDomain, error) {
	env, err := rpc.Mapped(environments, d.Environment)
	if err != nil {
		return nil, err
	}
	return &paymentspbv1.PaymentMethodDomain{
		Id:          publicid.Encode(publicid.Domain, d.ID),
		AccountId:   publicid.Encode(publicid.Account, d.AccountID),
		Environment: env,
		DomainName:  d.DomainName,
		Enabled:     &d.Enabled,
		CreateTime:  timestamppb.New(d.CreatedAt),
		UpdateTime:  timestamppb.New(d.UpdatedAt),
	}, nil
}

const IdempotencyHeader = "Idempotency-Key"

func keyOf(ctx context.Context, field string) (string, error) {
	normalized := ""
	if field != "" {
		id, ok := idempotency.Key(field)
		if !ok {
			return "", apierr.New(ctx, connect.CodeInvalidArgument, reason.IdempotencyKeyInvalid)
		}
		normalized = id.String()
	}
	headers := rpc.HeaderValues(ctx, IdempotencyHeader)
	switch {
	case len(headers) == 0:
		return normalized, nil
	case len(headers) > 1 || !payments.ValidKey(headers[0]):
		return "", apierr.New(ctx, connect.CodeInvalidArgument, reason.IdempotencyHeaderInvalid)
	}
	header := headers[0]
	if id, ok := idempotency.Key(header); ok {
		header = id.String()
	}
	if field != "" && header != normalized {
		return "", apierr.New(ctx, connect.CodeInvalidArgument, reason.IdempotencyKeysDiffer)
	}
	return header, nil
}

var requirements = map[paymentspbv1.CustomerFields_Requirement]payments.Requirement{
	paymentspbv1.CustomerFields_REQUIREMENT_UNSPECIFIED: payments.RequirementDefault,
	paymentspbv1.CustomerFields_REQUIREMENT_OFF:         payments.RequirementOff,
	paymentspbv1.CustomerFields_REQUIREMENT_OPTIONAL:    payments.RequirementOptional,
	paymentspbv1.CustomerFields_REQUIREMENT_REQUIRED:    payments.RequirementRequired,
}

func requirementOf(r paymentspbv1.CustomerFields_Requirement) payments.Requirement {
	if got, ok := requirements[r]; ok {
		return got
	}
	return payments.Requirement(r.String())
}

func fieldsOf(f *paymentspbv1.CustomerFields) payments.CustomerFields {
	return payments.CustomerFields{Name: requirementOf(f.GetName()), Email: requirementOf(f.GetEmail()), Phone: requirementOf(f.GetPhone())}
}

func toRequirement(r payments.Requirement) paymentspbv1.CustomerFields_Requirement {
	for pb, got := range requirements {
		if got == r {
			return pb
		}
	}
	return paymentspbv1.CustomerFields_REQUIREMENT_UNSPECIFIED
}

func toFields(f payments.CustomerFields) *paymentspbv1.CustomerFields {
	return &paymentspbv1.CustomerFields{Name: toRequirement(f.Name), Email: toRequirement(f.Email), Phone: toRequirement(f.Phone)}
}
