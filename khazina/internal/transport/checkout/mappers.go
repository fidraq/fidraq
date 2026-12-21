package checkout

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	checkoutpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

var (
	uiModes = map[store.CheckoutUiMode]checkoutpbv1.UiMode{
		store.CheckoutUiModeHostedPage:   checkoutpbv1.UiMode_UI_MODE_HOSTED_PAGE,
		store.CheckoutUiModeEmbeddedPage: checkoutpbv1.UiMode_UI_MODE_EMBEDDED_PAGE,
		store.CheckoutUiModeElements:     checkoutpbv1.UiMode_UI_MODE_ELEMENTS,
	}
	sessionStates = map[store.CheckoutSessionStatus]checkoutpbv1.Checkout_State{
		store.CheckoutSessionStatusOpen:     checkoutpbv1.Checkout_STATE_OPEN,
		store.CheckoutSessionStatusComplete: checkoutpbv1.Checkout_STATE_COMPLETE,
		store.CheckoutSessionStatusExpired:  checkoutpbv1.Checkout_STATE_EXPIRED,
		store.CheckoutSessionStatusCanceled: checkoutpbv1.Checkout_STATE_CANCELED,
	}
	intentStates = map[store.PaymentIntentStatus]checkoutpbv1.PaymentIntentState{
		store.PaymentIntentStatusRequiresPaymentMethod: checkoutpbv1.PaymentIntentState_PAYMENT_INTENT_STATE_REQUIRES_PAYMENT_METHOD,
		store.PaymentIntentStatusRequiresAction:        checkoutpbv1.PaymentIntentState_PAYMENT_INTENT_STATE_REQUIRES_ACTION,
		store.PaymentIntentStatusProcessing:            checkoutpbv1.PaymentIntentState_PAYMENT_INTENT_STATE_PROCESSING,
		store.PaymentIntentStatusSucceeded:             checkoutpbv1.PaymentIntentState_PAYMENT_INTENT_STATE_SUCCEEDED,
		store.PaymentIntentStatusCanceled:              checkoutpbv1.PaymentIntentState_PAYMENT_INTENT_STATE_CANCELED,
	}
	attemptStates = map[store.PaymentAttemptStatus]checkoutpbv1.Attempt_State{
		store.PaymentAttemptStatusCreated:        checkoutpbv1.Attempt_STATE_CREATED,
		store.PaymentAttemptStatusRequiresAction: checkoutpbv1.Attempt_STATE_REQUIRES_ACTION,
		store.PaymentAttemptStatusProcessing:     checkoutpbv1.Attempt_STATE_PROCESSING,
		store.PaymentAttemptStatusCapturing:      checkoutpbv1.Attempt_STATE_CAPTURING,
		store.PaymentAttemptStatusSucceeded:      checkoutpbv1.Attempt_STATE_SUCCEEDED,
		store.PaymentAttemptStatusFailed:         checkoutpbv1.Attempt_STATE_FAILED,
		store.PaymentAttemptStatusExpired:        checkoutpbv1.Attempt_STATE_EXPIRED,
		store.PaymentAttemptStatusCanceled:       checkoutpbv1.Attempt_STATE_CANCELED,
	}
	attemptCancellations = map[store.PaymentAttemptCancellationReason]checkoutpbv1.Attempt_CancellationReason{
		store.PaymentAttemptCancellationReasonMerchantCanceled: checkoutpbv1.Attempt_CANCELLATION_REASON_MERCHANT_CANCELED,
		store.PaymentAttemptCancellationReasonCustomerCanceled: checkoutpbv1.Attempt_CANCELLATION_REASON_CUSTOMER_CANCELED,
	}
	methods = map[gateway.MethodType]checkoutpbv1.PaymentMethod{
		gateway.MethodCard: checkoutpbv1.PaymentMethod_PAYMENT_METHOD_CARD,
	}
)

func toCheckout(v *payments.CheckoutView) (*checkoutpbv1.Checkout, error) {
	state, err := rpc.Mapped(sessionStates, v.Status)
	if err != nil {
		return nil, err
	}
	intentState, err := rpc.Mapped(intentStates, v.IntentStatus)
	if err != nil {
		return nil, err
	}
	amount, err := v.Amount.Format(v.Currency)
	if err != nil {
		return nil, err
	}
	out := &checkoutpbv1.Checkout{
		CheckoutSessionId:   publicid.Encode(publicid.Session, v.SessionID),
		State:               state,
		ExpireTime:          timestamppb.New(v.ExpiresAt),
		PaymentIntentId:     publicid.Encode(publicid.Intent, v.IntentID),
		PaymentIntentState:  intentState,
		Amount:              amount,
		CurrencyCode:        string(v.Currency),
		Description:         v.Description,
		MerchantDisplayName: v.MerchantName,
		Customer:            toCustomer(v.Customer),
		Entered:             toCustomer(v.Entered),
		ReturnUrl:           v.ReturnURL,
		CardBrands:          make([]string, 0, len(v.CardBrands)),
		TestMode:            v.TestMode,
	}
	if out.UiMode, err = rpc.Mapped(uiModes, v.UIMode); err != nil {
		return nil, err
	}
	for _, b := range v.CardBrands {
		out.CardBrands = append(out.CardBrands, string(b))
	}
	for _, m := range v.Methods {
		method, err := rpc.Mapped(methods, m)
		if err != nil {
			return nil, err
		}
		out.Methods = append(out.Methods, method)
	}
	if v.ActiveAttempt != nil {
		if out.ActiveAttempt, err = toAttempt(v.ActiveAttempt); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func toCustomer(c payments.CustomerDetails) *checkoutpbv1.CustomerDetails {
	return &checkoutpbv1.CustomerDetails{Name: c.Name, Phone: c.Phone, Email: c.Email}
}

func fromCustomer(c *checkoutpbv1.CustomerDetails) payments.CustomerDetails {
	return payments.CustomerDetails{Name: c.GetName(), Phone: c.GetPhone(), Email: c.GetEmail()}
}

func toAttempt(a *payments.CheckoutAttempt) (*checkoutpbv1.Attempt, error) {
	state, err := rpc.Mapped(attemptStates, a.Status)
	if err != nil {
		return nil, err
	}
	reason, err := rpc.Optional(attemptCancellations, a.CancellationReason)
	if err != nil {
		return nil, err
	}
	return &checkoutpbv1.Attempt{
		Id:                   publicid.Encode(publicid.Attempt, a.ID),
		State:                state,
		CancellationReason:   reason,
		NextAction:           toNextAction(a.NextAction),
		PaymentMethodDetails: toMethodDetails(a.PaymentMethodDetails),
		FailureCode:          a.FailureCode,
		Customer:             toCustomer(a.Customer),
		ExpireTime:           timestamppb.New(a.ExpiresAt),
	}, nil
}

func toNextAction(n *gateway.NextAction) *checkoutpbv1.NextAction {
	switch {
	case n == nil:
		return nil
	case n.FormPost != nil:
		return &checkoutpbv1.NextAction{Action: &checkoutpbv1.NextAction_FormPost{FormPost: &checkoutpbv1.FormPost{Url: n.FormPost.URL, Fields: n.FormPost.Fields}}}
	case n.Redirect != nil:
		return &checkoutpbv1.NextAction{Action: &checkoutpbv1.NextAction_Redirect{Redirect: &checkoutpbv1.Redirect{Url: n.Redirect.URL}}}
	case n.DeviceCheck != nil:
		return &checkoutpbv1.NextAction{Action: &checkoutpbv1.NextAction_DeviceCheck{DeviceCheck: &checkoutpbv1.DeviceCheck{Url: n.DeviceCheck.URL, Fields: n.DeviceCheck.Fields, WaitLimit: durationpb.New(n.DeviceCheck.WaitLimit)}}}
	}
	return nil
}

func toMethodDetails(d *gateway.PaymentMethodDetails) *checkoutpbv1.PaymentMethodDetails {
	if d == nil || d.Card == nil {
		return nil
	}
	c := d.Card
	return &checkoutpbv1.PaymentMethodDetails{Details: &checkoutpbv1.PaymentMethodDetails_Card{Card: &checkoutpbv1.CardDetails{
		Brand: c.Brand, LocalBrand: c.LocalBrand, Last4: c.Last4, ExpiryMonth: int32(c.ExpMonth), ExpiryYear: int32(c.ExpYear), Funding: c.Funding, RegionCode: c.Country,
	}}}
}

func toCardConfig(c *gateway.ClientConfig) (*checkoutpbv1.PrepareMethodResponse, error) {
	if c == nil || c.Card == nil {
		return nil, errors.New("the gateway prepared no card form")
	}
	card := &checkoutpbv1.CardConfig{}
	switch form := c.Card.(type) {
	case gateway.MPGSHostedSession:
		card.Form = &checkoutpbv1.CardConfig_MpgsHostedSession{MpgsHostedSession: &checkoutpbv1.MpgsHostedSession{
			ScriptUrl: form.ScriptURL, SessionId: form.SessionID,
		}}
	default:
		return nil, fmt.Errorf("the gateway prepared a card form fidraq.js cannot run: %T", form)
	}
	return &checkoutpbv1.PrepareMethodResponse{Config: &checkoutpbv1.PrepareMethodResponse_Card{Card: card}}, nil
}
