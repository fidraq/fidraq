package rpc_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

func TestAnAlertRaisedInsideACallNamesTheProcedure(t *testing.T) {
	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(context.Background())
	passThrough := func(next connect.ServerFunc) connect.ServerFunc { return next }
	call := rpc.Observed(passThrough)(func(ctx context.Context, _ connect.Spec, _ connect.ServerStream) error {
		return apierr.From(ctx, errors.New("the database went away"))
	})

	err := call(ctx, connect.Spec{Procedure: "/fidraq.payments.v1.PaymentIntentService/CreatePaymentIntent"}, nil)

	require.Error(t, err)
	require.Contains(t, logs.String(), `"alert":"internal_error"`)
	require.Contains(t, logs.String(), `"procedure":"/fidraq.payments.v1.PaymentIntentService/CreatePaymentIntent"`)
}
