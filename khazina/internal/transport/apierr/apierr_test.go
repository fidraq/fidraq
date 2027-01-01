package apierr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
	"google.golang.org/genproto/googleapis/rpc/errdetails"

	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
)

type sent struct {
	code      connect.Code
	message   string
	info      *errdetails.ErrorInfo
	localized *errdetails.LocalizedMessage
}

func decode(t *testing.T, err *connect.Error) sent {
	t.Helper()
	out := sent{code: err.Code(), message: err.Message()}
	for _, d := range err.Details() {
		detail, derr := connectproto.UnmarshalErrorDetail(d)
		require.NoError(t, derr)
		switch v := detail.(type) {
		case *errdetails.ErrorInfo:
			out.info = v
		case *errdetails.LocalizedMessage:
			out.localized = v
		}
	}
	require.NotNil(t, out.info, "every error carries an ErrorInfo")
	require.NotNil(t, out.localized, "every error carries a LocalizedMessage")
	require.Equal(t, Domain, out.info.GetDomain())
	return out
}

func arabic() context.Context {
	return i18n.WithLanguage(context.Background(), language.Arabic)
}

func TestAServiceErrorKeepsItsReasonAndSpeaksTheCallersLanguage(t *testing.T) {
	cause := errors.New("money: amount has too many decimals: 1.2345 BHD")
	err := fmt.Errorf("create intent: %w", &payments.Error{Kind: payments.ErrInvalid, Reason: reason.AmountTooPrecise, Params: reason.Params{"currency": "BHD"}, Cause: cause})

	got := From(arabic(), err)
	out := decode(t, got)

	require.Equal(t, connect.CodeInvalidArgument, out.code)
	require.Equal(t, "AMOUNT_TOO_PRECISE", out.info.GetReason())
	require.Equal(t, map[string]string{"currency": "BHD"}, out.info.GetMetadata())
	require.Equal(t, "The amount has more decimals than BHD allows.", out.message)
	require.Equal(t, "ar", out.localized.GetLocale())
	require.Equal(t, "في المبلغ منازل عشرية أكثر مما تسمح به BHD.", out.localized.GetMessage())
	require.ErrorIs(t, got, cause, "the cause stays on the error for logs")
	require.NotContains(t, out.message, "1.2345", "the cause never reaches the caller")
}

func TestEveryKindMapsToItsCode(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		code   connect.Code
		reason reason.Reason
	}{
		"invalid":         {&payments.Error{Kind: payments.ErrInvalid, Reason: reason.AmountNotPositive}, connect.CodeInvalidArgument, reason.AmountNotPositive},
		"conflict":        {&payments.Error{Kind: payments.ErrConflict, Reason: reason.SessionCanceled}, connect.CodeFailedPrecondition, reason.SessionCanceled},
		"rate limited":    {&payments.Error{Kind: payments.ErrRateLimited, Reason: reason.AttemptsExhausted, Params: reason.Params{"count": "10"}}, connect.CodeResourceExhausted, reason.AttemptsExhausted},
		"gateway":         {&payments.Error{Kind: payments.ErrGateway, Reason: reason.GatewayUnavailable, Cause: errors.New("dial tcp 10.1.2.3:443")}, connect.CodeUnavailable, reason.GatewayUnavailable},
		"not found":       {fmt.Errorf("get account: %w", payments.ErrNotFound), connect.CodeNotFound, reason.NotFound},
		"mismatch":        {payments.ErrIdempotencyMismatch, connect.CodeAlreadyExists, reason.IdempotencyKeyReused},
		"unauthenticated": {payments.ErrUnauthenticated, connect.CodeUnauthenticated, reason.Unauthenticated},
		"bare invalid":    {fmt.Errorf("%w: secret detail", payments.ErrInvalid), connect.CodeInvalidArgument, reason.InvalidRequest},
		"capturing":       {&payments.ActiveAttemptError{Attempt: store.PaymentAttempt{Status: store.PaymentAttemptStatusCapturing}}, connect.CodeFailedPrecondition, reason.PaymentProcessing},
		"open attempt":    {&payments.ActiveAttemptError{Attempt: store.PaymentAttempt{Status: store.PaymentAttemptStatusRequiresAction}}, connect.CodeFailedPrecondition, reason.AttemptInProgress},
		"unknown":         {errors.New("pq: relation does not exist"), connect.CodeInternal, reason.Internal},
	} {
		out := decode(t, From(context.Background(), tc.err))
		require.Equal(t, tc.code, out.code, name)
		require.Equal(t, string(tc.reason), out.info.GetReason(), name)
		require.NotContains(t, out.message, "secret", name)
		require.NotContains(t, out.message, "10.1.2.3", name)
		require.NotContains(t, out.message, "relation", name)
	}
}

func TestAnUnexpectedErrorAlerts(t *testing.T) {
	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(context.Background())

	require.Equal(t, connect.CodeInternal, From(ctx, errors.New("boom")).Code())

	require.Contains(t, logs.String(), `"alert":"internal_error"`)
	require.Contains(t, logs.String(), "boom")
}

func TestAnErrorMissingItsParametersAlertsAndStillSaysSomethingTrue(t *testing.T) {
	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(arabic())

	out := decode(t, From(ctx, &payments.Error{Kind: payments.ErrInvalid, Reason: reason.CurrencyNotAccepted}))

	require.Equal(t, connect.CodeInvalidArgument, out.code)
	require.Equal(t, string(reason.InvalidRequest), out.info.GetReason())
	require.Equal(t, "الطلب غير صالح.", out.localized.GetMessage())
	require.Contains(t, logs.String(), `"alert":"untranslatable_error"`)
	require.Contains(t, logs.String(), "CURRENCY_NOT_ACCEPTED")
}

func TestACallerHangingUpIsNotOurBug(t *testing.T) {
	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(context.Background())

	require.Equal(t, connect.CodeCanceled, From(ctx, fmt.Errorf("list: %w", context.Canceled)).Code())
	require.Equal(t, connect.CodeDeadlineExceeded, From(ctx, fmt.Errorf("list: %w", context.DeadlineExceeded)).Code())
	gatewayTimeout := &payments.Error{Kind: payments.ErrGateway, Reason: reason.GatewayUnavailable, Cause: context.DeadlineExceeded}
	require.Equal(t, connect.CodeUnavailable, From(ctx, gatewayTimeout).Code(), "a gateway timeout is still the gateway")
	require.NotContains(t, logs.String(), "internal_error")
}

func TestWithoutALanguageTheCallerGetsEnglish(t *testing.T) {
	out := decode(t, New(context.Background(), connect.CodeUnauthenticated, reason.SignInAgain))

	require.Equal(t, "en", out.localized.GetLocale())
	require.Equal(t, "Sign in again.", out.localized.GetMessage())
	require.Equal(t, "Sign in again.", out.message)
}

func TestAStoredReasonWithoutAMessageShowsTheCode(t *testing.T) {
	require.Equal(t, "NO_SUCH_REASON", Localize(context.Background(), reason.Reason("NO_SUCH_REASON"), nil))
	require.Equal(t, "انتهت صلاحية جلسة الدفع هذه.", Localize(arabic(), reason.SessionExpired, nil))
}

func violations(t *testing.T, err *connect.Error) []*errdetails.BadRequest_FieldViolation {
	t.Helper()
	for _, d := range err.Details() {
		detail, derr := connectproto.UnmarshalErrorDetail(d)
		require.NoError(t, derr)
		if v, ok := detail.(*errdetails.BadRequest); ok {
			return v.GetFieldViolations()
		}
	}
	t.Fatal("no BadRequest detail")
	return nil
}

func refusedWith(t *testing.T, code string) error {
	t.Helper()
	writer, dsn := testutil.StartMovingWriter(t, "postgres://fidraq:fidraq@127.0.0.1:1/fidraq?sslmode=disable")
	writer.RefuseLoginsWith(code)
	_, err := pgconn.Connect(context.Background(), dsn)
	var refused *pgconn.PgError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, code, refused.Code)
	return err
}

func TestADatabaseWithNoFreeConnectionIsATryAgainThatStillAlerts(t *testing.T) {
	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(arabic())

	out := decode(t, From(ctx, fmt.Errorf("begin: %w", refusedWith(t, "53300"))))

	require.Equal(t, connect.CodeUnavailable, out.code)
	require.Equal(t, string(reason.ServiceUnavailable), out.info.GetReason())
	require.Contains(t, logs.String(), `"alert":"internal_error"`, "a database with no free connection is ours to fix, so it must still alert")
}

func TestADatabaseThatStayedAwayIsATryAgainNotOurBugAndNotTheGateway(t *testing.T) {
	away := fmt.Errorf("begin: %w", fmt.Errorf("%w for 20s: dial tcp 10.1.2.3:5432: connection refused", database.ErrDatabaseAway))
	_, refused := pgconn.Connect(context.Background(), "postgres://fidraq:fidraq@127.0.0.1:1/fidraq?sslmode=disable")
	require.Error(t, refused)
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, silent.Close()) })
	limited, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, hung := pgconn.Connect(limited, "postgres://fidraq:fidraq@"+silent.Addr().String()+"/fidraq?sslmode=disable")
	require.ErrorIs(t, hung, context.DeadlineExceeded)
	stopping := refusedWith(t, "57P01")
	for name, err := range map[string]error{
		"alone": away,
		"a connection refused right after the writer answered":             fmt.Errorf("begin: %w", refused),
		"a connection that never answered right after the writer answered": fmt.Errorf("begin: %w", hung),
		"a login refused because the database is stopping":                 fmt.Errorf("begin: %w", stopping),
		"while recording a bank call":                                      errors.Join(&payments.Error{Kind: payments.ErrGateway, Reason: reason.GatewayUnavailable}, away),
		"inside a service error":                                           &payments.Error{Kind: payments.ErrConflict, Reason: reason.SessionCanceled, Cause: away},
	} {
		var logs bytes.Buffer
		ctx := zerolog.New(&logs).WithContext(arabic())

		out := decode(t, From(ctx, err))

		require.Equal(t, connect.CodeUnavailable, out.code, name)
		require.Equal(t, string(reason.ServiceUnavailable), out.info.GetReason(), name)
		require.Equal(t, "The service is briefly unavailable. Try again in a few seconds.", out.message, name)
		require.Equal(t, "الخدمة غير متاحة الآن. حاول مرة أخرى بعد ثوانٍ.", out.localized.GetMessage(), name)
		require.NotContains(t, logs.String(), `"alert"`, "%s: the pool alerts once for the outage; a request that meets it does not alert again", name)
		require.NotContains(t, logs.String(), "the payment gateway failed", name)
	}
}
