package server

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/testutil"
	authpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1"
	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
)

func TestTheAPIAndTheCheckoutPageAnswerTryAgainWhenANewConnectionHangsRightAfterTheWriterAnswered(t *testing.T) {
	db, writer := testutil.SetupIsolatedDBBehindMovingWriter(t, time.Minute)
	a := newAPIOn(t, db, 1000)
	key := a.key(developerpbv1.Environment_ENVIRONMENT_TEST)
	cs := a.session()
	t.Cleanup(func() { writer.Become(testutil.WriterServing) })
	hang := func(name string) {
		writer.Become(testutil.WriterServing)
		db.Pool.Reset()
		require.Eventually(t, func() bool { return db.Pool.Stat().TotalConns() == 0 }, time.Minute, time.Millisecond, name)
		writer.ServeLoginsThenGoSilent(1)
	}

	hang("an API call with a key")
	logins := writer.LoginsServed()
	_, err := a.server().sessions.CreateCheckoutSession(withKey(a.ctx, key), keySession())
	got := explain(t, err)
	require.Equal(t, connect.CodeUnavailable, got.code)
	require.Equal(t, "SERVICE_UNAVAILABLE", got.reason)
	require.Equal(t, "The service is briefly unavailable. Try again in a few seconds.", got.message)
	require.Equal(t, logins+1, writer.LoginsServed(), "the writer must have answered the check, so the connection after it is the one that hung")

	hang("the checkout page")
	logins = writer.LoginsServed()
	page := a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil)
	require.Equal(t, http.StatusServiceUnavailable, page.status, "the checkout page")
	require.Contains(t, page.body, "The service is briefly unavailable. Try again in a few seconds.")
	require.Equal(t, logins+1, writer.LoginsServed(), "the checkout page")
}

func TestEveryDoorAnswersTryAgainWhenTheDatabaseStaysAway(t *testing.T) {
	db, writer := testutil.SetupIsolatedDBBehindMovingWriter(t, 2*time.Second)
	a := newAPIOn(t, db, 1000)
	key := a.key(developerpbv1.Environment_ENVIRONMENT_TEST)
	cs := a.session()
	secret := a.secretOf(cs)
	writer.Become(testutil.WriterGone)
	t.Cleanup(func() { writer.Become(testutil.WriterServing) })

	calls := map[string]func() error{
		"a dashboard call, stopped at its session": func() error {
			_, err := a.work.GetWorkspace(a.asMerchant(), &workspacepbv1.GetWorkspaceRequest{})
			return err
		},
		"a sign-in email": func() error {
			_, err := a.auth.StartEmailSignIn(a.ctx, &authpbv1.StartEmailSignInRequest{Email: a.user.Email})
			return err
		},
		"a sign-out": func() error {
			_, err := a.auth.SignOut(a.asMerchant(), &authpbv1.SignOutRequest{})
			return err
		},
		"an API call with a key": func() error {
			_, err := a.server().sessions.CreateCheckoutSession(withKey(a.ctx, key), keySession())
			return err
		},
		"a checkout call": func() error {
			return a.checkoutCall(secret)
		},
	}
	answers := map[string]error{}
	var page page
	var mu sync.Mutex
	var wg sync.WaitGroup
	for name, call := range calls {
		wg.Go(func() {
			err := call()
			mu.Lock()
			defer mu.Unlock()
			answers[name] = err
		})
	}
	wg.Go(func() { page = a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil) })
	wg.Wait()

	for name, err := range answers {
		got := explain(t, err)
		require.Equal(t, connect.CodeUnavailable, got.code, name)
		require.Equal(t, "SERVICE_UNAVAILABLE", got.reason, name)
		require.Equal(t, "The service is briefly unavailable. Try again in a few seconds.", got.message, name)
	}
	require.Equal(t, http.StatusServiceUnavailable, page.status, "the checkout page")
	require.Contains(t, page.body, "The service is briefly unavailable. Try again in a few seconds.")
}
