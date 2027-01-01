package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/authv1"
	authpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authv1connect"
	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
)

type browser struct {
	a      *api
	cookie map[string]string
	header map[string]string
}

func (a *api) browser() *browser {
	return &browser{a: a, cookie: map[string]string{}, header: map[string]string{}}
}

func (b *browser) send() (map[string]string, func(*connect.CallInfo)) {
	headers := map[string]string{}
	for k, v := range b.header {
		headers[k] = v
	}
	var pairs []string
	for name, value := range b.cookie {
		pairs = append(pairs, name+"="+value)
	}
	if len(pairs) > 0 {
		headers["Cookie"] = strings.Join(pairs, "; ")
	}
	return headers, func(info *connect.CallInfo) {
		for _, c := range (&http.Response{Header: http.Header{"Set-Cookie": info.ResponseHeader().Values("Set-Cookie")}}).Cookies() {
			if c.MaxAge < 0 {
				delete(b.cookie, c.Name)
				continue
			}
			b.cookie[c.Name] = c.Value
		}
	}
}

func (b *browser) start(address string) error {
	headers, keep := b.send()
	ctx, info := withInfo(b.a.ctx, headers)
	_, err := b.a.auth.StartEmailSignIn(ctx, &authpbv1.StartEmailSignInRequest{Email: address})
	keep(info)
	return err
}

func (b *browser) verify(code string) error {
	headers, keep := b.send()
	ctx, info := withInfo(b.a.ctx, headers)
	_, err := b.a.auth.VerifyEmailCode(ctx, &authpbv1.VerifyEmailCodeRequest{Code: code})
	keep(info)
	return err
}

func (b *browser) signOut() error {
	headers, keep := b.send()
	ctx, info := withInfo(b.a.ctx, headers)
	_, err := b.a.auth.SignOut(ctx, &authpbv1.SignOutRequest{})
	keep(info)
	return err
}

func (b *browser) workspace() (*workspacepbv1.Workspace, error) {
	headers, _ := b.send()
	return b.a.work.GetWorkspace(with(b.a.ctx, headers), &workspacepbv1.GetWorkspaceRequest{})
}

func (a *api) lastCode() string {
	a.t.Helper()
	return codeIn(a.mail.last(a.t))
}

func wrongCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestSigningInWithAnEmailedCode(t *testing.T) {
	a := build(t, 100)
	b := a.browser()

	require.NoError(t, b.start("New.Person@Example.com"))
	require.NotEmpty(t, b.cookie[dashboard.SignInCookie])
	code := a.lastCode()
	require.Regexp(t, `^[0-9]{6}$`, code)

	headers, keep := b.send()
	ctx, info := withInfo(a.ctx, headers)
	_, err := a.auth.VerifyEmailCode(ctx, &authpbv1.VerifyEmailCodeRequest{Code: code})
	require.NoError(t, err)
	keep(info)

	var session *http.Cookie
	for _, c := range (&http.Response{Header: http.Header{"Set-Cookie": info.ResponseHeader().Values("Set-Cookie")}}).Cookies() {
		if c.Name == dashboard.SessionCookie {
			session = c
		}
	}
	require.NotNil(t, session)
	require.True(t, session.HttpOnly, "no script can read the session")
	require.True(t, session.Secure)
	require.Equal(t, http.SameSiteStrictMode, session.SameSite)
	require.Equal(t, "/", session.Path)
	require.Empty(t, session.Domain, "__Host- cookies belong to one host")
	require.NotContains(t, b.cookie, dashboard.SignInCookie, "the sign-in cookie is cleared once used")

	ws, err := b.workspace()
	require.NoError(t, err)
	require.Equal(t, "new.person@example.com", ws.GetUser().GetEmail())
	require.Empty(t, ws.GetUser().GetDisplayName(), "the name comes from onboarding, not the address")
	require.Empty(t, ws.Organizations, "signing in creates nothing; onboarding does")

	require.Error(t, b.verify(code), "a code works once")
}

func TestUnknownAndKnownAddressesGetTheSameAnswer(t *testing.T) {
	a := build(t, 100)
	require.NoError(t, a.browser().start(a.user.Email))
	require.NoError(t, a.browser().start("nobody@example.com"))
}

func TestACodeWorksOnlyInTheBrowserThatAskedForIt(t *testing.T) {
	a := build(t, 100)
	asked := a.browser()
	require.NoError(t, asked.start("abualbaqa.alrundi@example.com"))
	code := a.lastCode()

	err := a.browser().verify(code)
	require.Equal(t, "SIGN_IN_CODE_EXPIRED", explain(t, err).reason)

	other := a.browser()
	other.cookie[dashboard.SignInCookie] = "made-up"
	err = other.verify(code)
	require.Equal(t, "SIGN_IN_CODE_EXPIRED", explain(t, err).reason)

	require.NoError(t, asked.verify(code), "trying it elsewhere costs the real browser nothing")
}

func TestFiveWrongCodesEndTheSignIn(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	require.NoError(t, b.start("abualbaqa.alrundi@example.com"))
	code := a.lastCode()

	for left := 4; left >= 1; left-- {
		got := explain(t, b.verify(wrongCode(code)))
		require.Equal(t, connect.CodeInvalidArgument, got.code)
		require.Equal(t, "SIGN_IN_CODE_WRONG", got.reason)
		require.Equal(t, map[string]string{"tries_left": string(rune('0' + left))}, got.metadata)
	}
	require.Equal(t, "SIGN_IN_CODE_EXPIRED", explain(t, b.verify(wrongCode(code))).reason)
	require.Equal(t, "SIGN_IN_CODE_EXPIRED", explain(t, b.verify(code)).reason, "the right code is useless once the tries run out, even with the same cookie")
}

func TestANewCodeCancelsTheOldOne(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	require.NoError(t, b.start("abualbaqa.alrundi@example.com"))
	first := a.lastCode()

	require.NoError(t, b.start("abualbaqa.alrundi@example.com"))
	second := a.lastCode()
	if first != second {
		require.Equal(t, "SIGN_IN_CODE_WRONG", explain(t, b.verify(first)).reason)
	}
	require.NoError(t, b.verify(second))
}

func TestAnAddressGetsAtMostTenEmailsAnHour(t *testing.T) {
	a := build(t, 100)
	for range 10 {
		require.NoError(t, a.browser().start("abualbaqa.alrundi@example.com"))
	}
	_, err := a.db.Exec(a.ctx, "UPDATE sign_in_emails SET created_at = NOW() - INTERVAL '30 minutes' WHERE email = $1", "abualbaqa.alrundi@example.com")
	require.NoError(t, err)

	got := explain(t, a.browser().start("abualbaqa.alrundi@example.com"))
	require.Equal(t, connect.CodeResourceExhausted, got.code)
	require.Equal(t, "SIGN_IN_EMAILS_EXHAUSTED", got.reason)

	require.NoError(t, a.browser().start("omar@example.com"), "other addresses are not affected")
}

func TestAnIPv6NetworkSharesOneWrongCodeBudget(t *testing.T) {
	a := build(t, 100)
	for n := range 6 {
		b := a.browser()
		b.header["X-Forwarded-For"] = fmt.Sprintf("2a01:4f8:1:2::%x", n+1)
		require.NoError(t, b.start(fmt.Sprintf("guess%d@example.com", n)))
		code := a.lastCode()
		for range 5 {
			require.Error(t, b.verify(wrongCode(code)))
		}
	}
	b := a.browser()
	b.header["X-Forwarded-For"] = "2a01:4f8:1:2:ffff::1"
	require.NoError(t, b.start("abualbaqa.alrundi@example.com"))
	require.Equal(t, "SIGN_IN_CODES_PAUSED", explain(t, b.verify(a.lastCode())).reason, "a new address in the same /64 is the same network")
}

func TestThirtyWrongCodesAnHourPauseCodesFromThatIP(t *testing.T) {
	a := build(t, 100)
	for n := range 6 {
		b := a.browser()
		b.header["X-Forwarded-For"] = "212.26.0.9"
		require.NoError(t, b.start(fmt.Sprintf("guess%d@example.com", n)))
		code := a.lastCode()
		for range 5 {
			require.Error(t, b.verify(wrongCode(code)))
		}
	}

	attacker := a.browser()
	attacker.header["X-Forwarded-For"] = "212.26.0.9"
	require.NoError(t, attacker.start("abualbaqa.alrundi@example.com"))
	got := explain(t, attacker.verify(a.lastCode()))
	require.Equal(t, connect.CodeResourceExhausted, got.code)
	require.Equal(t, "SIGN_IN_CODES_PAUSED", got.reason, "even the right code waits, so guessing from one network gets nowhere")

	owner := a.browser()
	owner.header["X-Forwarded-For"] = "212.26.0.10"
	require.NoError(t, owner.start("abualbaqa.alrundi@example.com"))
	require.NoError(t, owner.verify(a.lastCode()), "and nobody else's guessing locks the owner out")
}

func TestSigningOutEndsTheSessionAtOnce(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	b.cookie[dashboard.SessionCookie] = a.signIn("abualbaqa.alrundi@example.com")
	stolen := b.cookie[dashboard.SessionCookie]
	_, err := b.workspace()
	require.NoError(t, err)

	require.NoError(t, b.signOut())
	require.NotContains(t, b.cookie, dashboard.SessionCookie, "the cookie is cleared")

	_, err = a.work.GetWorkspace(a.as(stolen), &workspacepbv1.GetWorkspaceRequest{})
	got := explain(t, err)
	require.Equal(t, connect.CodeUnauthenticated, got.code)
	require.Equal(t, "SIGN_IN_AGAIN", got.reason, "a copy of the cookie stops working too")

	require.NoError(t, a.browser().signOut(), "signing out without a session is harmless")
}

func TestSessionsEndAfterAWeekUnusedOrAMonthInAll(t *testing.T) {
	a := build(t, 100)
	idle := a.signIn("idle@example.com")
	old := a.signIn("old@example.com")
	fresh := a.signIn("fresh@example.com")

	_, err := a.db.Exec(a.ctx, "UPDATE sessions s SET idle_expires_at = NOW() - INTERVAL '1 second' FROM users u WHERE u.id = s.user_id AND u.email = 'idle@example.com'")
	require.NoError(t, err)
	_, err = a.db.Exec(a.ctx, "UPDATE sessions s SET expires_at = NOW() - INTERVAL '1 second' FROM users u WHERE u.id = s.user_id AND u.email = 'old@example.com'")
	require.NoError(t, err)

	for _, session := range []string{idle, old} {
		_, err = a.work.GetWorkspace(a.as(session), &workspacepbv1.GetWorkspaceRequest{})
		require.Equal(t, connect.CodeUnauthenticated, code(t, err))
	}
	_, err = a.work.GetWorkspace(a.as(fresh), &workspacepbv1.GetWorkspaceRequest{})
	require.NoError(t, err)
}

func TestUsingASessionKeepsItAlive(t *testing.T) {
	a := build(t, 100)
	session := a.signIn("abualbaqa.alrundi@example.com")
	_, err := a.db.Exec(a.ctx, "UPDATE sessions SET last_used_at = NOW() - INTERVAL '2 days', idle_expires_at = NOW() + INTERVAL '5 days'")
	require.NoError(t, err)

	_, err = a.work.GetWorkspace(a.as(session), &workspacepbv1.GetWorkspaceRequest{})
	require.NoError(t, err)

	var staysForDays float64
	require.NoError(t, a.db.QueryRow(a.ctx, "SELECT EXTRACT(EPOCH FROM idle_expires_at - NOW()) / 86400 FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'abualbaqa.alrundi@example.com'").Scan(&staysForDays))
	require.InDelta(t, 7, staysForDays, 0.01)
}

func TestNoOtherWebsiteMayCallTheDashboardAPI(t *testing.T) {
	a := build(t, 100)

	_, err := a.work.GetWorkspace(with(a.ctx, map[string]string{"Cookie": dashboard.SessionCookie + "=" + a.login, "Origin": "https://evil.example"}), &workspacepbv1.GetWorkspaceRequest{})
	got := explain(t, err)
	require.Equal(t, connect.CodePermissionDenied, got.code)
	require.Equal(t, "DASHBOARD_ONLY", got.reason)

	_, err = a.auth.StartEmailSignIn(with(a.ctx, map[string]string{"Origin": "https://evil.example"}), &authpbv1.StartEmailSignInRequest{Email: "abualbaqa.alrundi@example.com"})
	require.Equal(t, "DASHBOARD_ONLY", explain(t, err).reason, "nor send sign-in emails from it")

	_, err = a.work.GetWorkspace(with(a.ctx, map[string]string{"Cookie": dashboard.SessionCookie + "=" + a.login, "Origin": dashboardOrigin}), &workspacepbv1.GetWorkspaceRequest{})
	require.NoError(t, err)
}

func TestTheCodeMustBeSixDigits(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	require.NoError(t, b.start("abualbaqa.alrundi@example.com"))
	for _, bad := range []string{"", "12345", "1234567", "12345a", "١٢٣٤٥٦"} {
		require.Equal(t, connect.CodeInvalidArgument, code(t, b.verify(bad)), bad)
	}
}

func (a *api) withSignInLimit(perMinute int) authv1connect.AuthServiceClient {
	a.t.Helper()
	deps := *a.deps
	deps.dashboard.Auth = authv1.New(identity.New(a.deps.dbPool, a.mail, email.NewTemplates()).Auth, perMinute, time.Now)
	srv := httptest.NewServer(BuildRouter(&deps))
	a.t.Cleanup(srv.Close)
	return authv1connect.NewAuthServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL+dashboardAPIPath)))
}

func (a *api) inviteOnly(allowed []string, contact string) authv1connect.AuthServiceClient {
	a.t.Helper()
	deps := *a.deps
	deps.dashboard.Auth = authv1.New(identity.New(a.deps.dbPool, a.mail, email.NewTemplates(), identity.AllowedEmails(allowed, contact)).Auth, 100, time.Now)
	srv := httptest.NewServer(BuildRouter(&deps))
	a.t.Cleanup(srv.Close)
	return authv1connect.NewAuthServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL+dashboardAPIPath)))
}

func TestAnInviteOnlyFidraqSendsCodesOnlyToInvitedAddresses(t *testing.T) {
	a := build(t, 100)
	auth := a.inviteOnly([]string{"salam@fidraq.com", "@credimax.com.bh"}, "salam@fidraq.com")
	sent := func() int {
		a.mail.mu.Lock()
		defer a.mail.mu.Unlock()
		return len(a.mail.sent)
	}
	before := sent()

	for _, invited := range []string{"Salam@Fidraq.com", "khalid@credimax.com.bh"} {
		_, err := auth.StartEmailSignIn(a.ctx, &authpbv1.StartEmailSignInRequest{Email: invited})
		require.NoError(t, err, invited)
	}
	require.Equal(t, before+2, sent())

	for _, stranger := range []string{"abualbaqa.alrundi@example.com", "salam@fidraq.co", "khalid@sub.credimax.com.bh"} {
		_, err := auth.StartEmailSignIn(a.ctx, &authpbv1.StartEmailSignInRequest{Email: stranger})
		got := explain(t, err)
		require.Equal(t, connect.CodePermissionDenied, got.code, stranger)
		require.Equal(t, "SIGN_IN_NOT_INVITED", got.reason, stranger)
		require.Contains(t, got.localized, "salam@fidraq.com", "the refusal says where to ask for an invite")
	}
	require.Equal(t, before+2, sent(), "nothing is sent to an address that is not invited")

	_, err := auth.StartEmailSignIn(with(a.ctx, map[string]string{"Accept-Language": "ar"}), &authpbv1.StartEmailSignInRequest{Email: "abualbaqa.alrundi@example.com"})
	got := explain(t, err)
	require.Equal(t, "ar", got.locale)
	require.Contains(t, got.localized, "بدعوة فقط")
	require.Contains(t, got.localized, "salam@fidraq.com")
}

func TestEachIPMaySendOnlySoManySignInEmailsAMinute(t *testing.T) {
	a := build(t, 100)
	auth := a.withSignInLimit(2)
	from := func(ip string) context.Context {
		return with(a.ctx, map[string]string{"X-Forwarded-For": ip})
	}
	for n := range 2 {
		_, err := auth.StartEmailSignIn(from("212.26.0.1"), &authpbv1.StartEmailSignInRequest{Email: fmt.Sprintf("p%d@example.com", n)})
		require.NoError(t, err)
	}
	_, err := auth.StartEmailSignIn(from("212.26.0.1"), &authpbv1.StartEmailSignInRequest{Email: "p3@example.com"})
	got := explain(t, err)
	require.Equal(t, connect.CodeResourceExhausted, got.code)
	require.Equal(t, "RATE_LIMITED", got.reason)

	_, err = auth.StartEmailSignIn(from("212.26.0.2"), &authpbv1.StartEmailSignInRequest{Email: "p3@example.com"})
	require.NoError(t, err, "another IP has its own budget")
}

func TestOneAddressHowEverItIsWritten(t *testing.T) {
	a := build(t, 100)
	first := a.browser()
	require.NoError(t, first.start("Abualbaqa.alrundi@Example.com"))
	require.NoError(t, first.verify(a.lastCode()))
	firstUser, err := first.workspace()
	require.NoError(t, err)

	for range 9 {
		require.NoError(t, a.browser().start("ABUALBAQA.ALRUNDI@example.COM"))
	}
	got := explain(t, a.browser().start("abualbaqa.alrundi@EXAMPLE.com"))
	require.Equal(t, "SIGN_IN_EMAILS_EXHAUSTED", got.reason, "every spelling shares one limit")

	second := a.browser()
	second.cookie[dashboard.SessionCookie] = a.signInAfter("abualbaqa.alrundi@example.com")
	secondUser, err := second.workspace()
	require.NoError(t, err)
	require.Equal(t, "abualbaqa.alrundi@example.com", secondUser.GetUser().GetEmail())
	require.Equal(t, firstUser.GetUser().GetEmail(), secondUser.GetUser().GetEmail())
	var users int
	require.NoError(t, a.db.QueryRow(a.ctx, "SELECT COUNT(*) FROM users WHERE lower(email) = 'abualbaqa.alrundi@example.com'").Scan(&users))
	require.Equal(t, 1, users, "and one user")
}

func (a *api) signInAfter(address string) string {
	a.t.Helper()
	_, err := a.db.Exec(a.ctx, "DELETE FROM sign_in_emails WHERE email = $1", address)
	require.NoError(a.t, err)
	return a.signIn(address)
}

func TestSigningInAgainEndsTheBrowsersEarlierSession(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	b.cookie[dashboard.SessionCookie] = a.signIn("abualbaqa.alrundi@example.com")
	earlier := b.cookie[dashboard.SessionCookie]

	require.NoError(t, b.start("abualbaqa.alrundi@example.com"))
	require.NoError(t, b.verify(a.lastCode()))
	require.NotEqual(t, earlier, b.cookie[dashboard.SessionCookie])

	_, err := a.work.GetWorkspace(a.as(earlier), &workspacepbv1.GetWorkspaceRequest{})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err))
	_, err = b.workspace()
	require.NoError(t, err)
}

func TestAskingForANewCodeWhileCheckingOneNeverFails(t *testing.T) {
	a := build(t, 100)
	for n := range 20 {
		address := fmt.Sprintf("race%d@example.com", n)
		b := a.browser()
		require.NoError(t, b.start(address))
		right := a.lastCode()
		headers, _ := b.send()

		var wg sync.WaitGroup
		var verifyErr, startErr error
		var verified, started *connect.CallInfo
		wg.Go(func() {
			var ctx context.Context
			ctx, verified = withInfo(a.ctx, headers)
			_, verifyErr = a.auth.VerifyEmailCode(ctx, &authpbv1.VerifyEmailCodeRequest{Code: right})
		})
		wg.Go(func() {
			var ctx context.Context
			ctx, started = withInfo(a.ctx, headers)
			_, startErr = a.auth.StartEmailSignIn(ctx, &authpbv1.StartEmailSignInRequest{Email: address})
		})
		wg.Wait()

		require.NoError(t, startErr)
		if verifyErr == nil {
			continue
		}
		require.Equal(t, "SIGN_IN_CODE_EXPIRED", explain(t, verifyErr).reason, "the new code replaced the old one first")
		require.Empty(t, verified.ResponseHeader().Values("Set-Cookie"), "a late answer to the old code leaves the new code's cookie alone")
		after := a.browser()
		after.cookie[dashboard.SignInCookie] = cookieIn(t, started.ResponseHeader().Values("Set-Cookie"), dashboard.SignInCookie)
		require.NoError(t, after.verify(a.lastCode()), "and the new code still signs in")
	}
}

func TestTheHourlyCleanupDeletesWhatHasEnded(t *testing.T) {
	a := build(t, 100)
	ended := a.signIn("ended@example.com")
	live := a.signIn("live@example.com")
	require.NoError(t, a.browser().start("waiting@example.com"))
	_, err := a.db.Exec(a.ctx, "UPDATE sessions s SET idle_expires_at = NOW() - INTERVAL '1 second' FROM users u WHERE u.id = s.user_id AND u.email = 'ended@example.com'")
	require.NoError(t, err)
	_, err = a.db.Exec(a.ctx, "UPDATE email_sign_ins SET expires_at = NOW() - INTERVAL '1 second'")
	require.NoError(t, err)
	_, err = a.db.Exec(a.ctx, "UPDATE sign_in_emails SET created_at = NOW() - INTERVAL '61 minutes' WHERE email <> 'live@example.com'")
	require.NoError(t, err)
	_, err = a.db.Exec(a.ctx, "INSERT INTO sign_in_wrong_codes (network, created_at) VALUES ('212.26.0.1/32', NOW() - INTERVAL '61 minutes'), ('212.26.0.2/32', NOW())")
	require.NoError(t, err)

	deleted, err := identity.New(a.deps.dbPool, a.mail, email.NewTemplates()).Auth.DeleteExpired(a.ctx)
	require.NoError(t, err)
	require.Positive(t, deleted)

	count := func(sql string) int {
		var n int
		require.NoError(t, a.db.QueryRow(a.ctx, sql).Scan(&n))
		return n
	}
	require.Zero(t, count("SELECT COUNT(*) FROM email_sign_ins"))
	require.Zero(t, count("SELECT COUNT(*) FROM sign_in_emails WHERE email <> 'live@example.com'"))
	require.Equal(t, 1, count("SELECT COUNT(*) FROM sign_in_emails WHERE email = 'live@example.com'"))
	require.Equal(t, 1, count("SELECT COUNT(*) FROM sign_in_wrong_codes"), "only the wrong code from the last hour stays")
	require.Zero(t, count("SELECT COUNT(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'ended@example.com'"))
	_, err = a.work.GetWorkspace(a.as(live), &workspacepbv1.GetWorkspaceRequest{})
	require.NoError(t, err)
	_, err = a.work.GetWorkspace(a.as(ended), &workspacepbv1.GetWorkspaceRequest{})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err))
}

func TestSigningOutAndStraightBackInNeedsNoWait(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	require.NoError(t, b.start("abualbaqa.alrundi@example.com"))
	require.NoError(t, b.verify(a.lastCode()))
	require.NoError(t, b.signOut())

	require.NoError(t, b.start("abualbaqa.alrundi@example.com"), "a used code leaves nothing to wait for")
	require.NoError(t, b.verify(a.lastCode()))
}
