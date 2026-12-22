package gatewayv1

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
	"google.golang.org/genproto/googleapis/rpc/errdetails"

	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
)

func TestEveryGatewayValueHasAnAPIValue(t *testing.T) {
	for _, e := range store.AllEnvironmentValues() {
		require.Contains(t, environments, e)
	}
	for _, kind := range store.AllGatewayTypeValues() {
		require.Contains(t, types, kind)
	}
	for state := payments.NotificationsNotSetUp; state <= payments.NotificationsMissing; state++ {
		require.Contains(t, notificationStates, state)
	}
}

func TestAFailedCheckSendsTheReasonAndTheSavedGateway(t *testing.T) {
	g := &payments.Gateway{ID: uuid.New(), Environment: store.EnvironmentTest, Type: store.GatewayTypeMpgs, Host: "eu-gateway.mastercard.com", Notifications: payments.Notifications{State: payments.NotificationsNotSetUp}}
	for name, tc := range map[string]struct {
		cause  error
		reason reason.Reason
		code   connect.Code
		arabic string
	}{
		"refused password": {gateway.ErrInvalidCredentials, reason.GatewayCredentialsRefused, connect.CodeInvalidArgument, "رفضت البوابة معرّف التاجر أو كلمة المرور، تحقّق من معرّف التاجر وكلمة المرور والمضيف."},
		"unreachable":      {gateway.ErrNotSent, reason.GatewayUnreachable, connect.CodeUnavailable, "تعذّر الوصول إلى eu-gateway.mastercard.com. حاول مرة أخرى، وتحقّق من المضيف إن استمر الفشل."},
	} {
		saved := *g
		saved.CheckFailure = tc.reason
		ctx := i18n.WithLanguage(context.Background(), language.Arabic)
		err := failed(ctx, fmt.Errorf("create: %w", &payments.VerificationError{Gateway: &saved, Reason: tc.reason, Err: tc.cause}))

		var cerr *connect.Error
		require.True(t, errors.As(err, &cerr), name)
		require.Equal(t, tc.code, cerr.Code(), name)
		var info *errdetails.ErrorInfo
		var localized *errdetails.LocalizedMessage
		var checked *gatewaypbv1.GatewayCheckFailed
		for _, d := range cerr.Details() {
			detail, derr := connectproto.UnmarshalErrorDetail(d)
			require.NoError(t, derr, name)
			switch v := detail.(type) {
			case *errdetails.ErrorInfo:
				info = v
			case *errdetails.LocalizedMessage:
				localized = v
			case *gatewaypbv1.GatewayCheckFailed:
				checked = v
			}
		}
		require.Equal(t, string(tc.reason), info.GetReason(), name)
		require.Equal(t, tc.arabic, localized.GetMessage(), name)
		require.Equal(t, "ar", localized.GetLocale(), name)
		require.Equal(t, string(tc.reason), checked.GetGateway().GetCheckFailureReason(), name)
		require.Equal(t, tc.arabic, checked.GetGateway().GetCheckFailureMessage(), name)
	}
}
