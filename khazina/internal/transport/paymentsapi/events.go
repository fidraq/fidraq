package paymentsapi

import (
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type EventRenderer struct{}

func (EventRenderer) Render(e payments.Event) ([]byte, error) {
	out, err := toEvent(e)
	if err != nil {
		return nil, err
	}
	return protojson.Marshal(out)
}

func ReadEvent(row store.Event) (*paymentspbv1.Event, error) {
	var out paymentspbv1.Event
	if err := protojson.Unmarshal(row.Data, &out); err != nil {
		return nil, fmt.Errorf("read event %s: %w", row.ID, err)
	}
	return &out, nil
}

func toEvent(e payments.Event) (*paymentspbv1.Event, error) {
	env, err := rpc.Mapped(environments, e.Environment)
	if err != nil {
		return nil, err
	}
	out := &paymentspbv1.Event{
		Id:          publicid.Encode(publicid.Event, e.ID),
		Type:        e.Type,
		AccountId:   publicid.Encode(publicid.Account, e.AccountID),
		Environment: env,
		CreateTime:  timestamppb.New(e.CreatedAt),
	}
	switch {
	case e.Session != nil:
		s, err := toSession(*e.Session)
		if err != nil {
			return nil, err
		}
		s.ClientSecret = ""
		out.Object = &paymentspbv1.Event_CheckoutSession{CheckoutSession: s}
	case e.Intent != nil:
		i, err := toIntent(*e.Intent)
		if err != nil {
			return nil, err
		}
		out.Object = &paymentspbv1.Event_PaymentIntent{PaymentIntent: i}
	default:
		return nil, fmt.Errorf("event %s has no object", e.Type)
	}
	return out, nil
}
