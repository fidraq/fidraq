package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

const (
	codeLifetime         = 10 * time.Minute
	resendAfter          = 30 * time.Second
	limitWindow          = time.Hour
	sessionIdle          = 7 * 24 * time.Hour
	sessionLifetime      = 30 * 24 * time.Hour
	touchAfter           = time.Minute
	triesPerCode         = 5
	emailsPerHour        = 10
	wrongCodesPerNetwork = 30
	secretBytes          = 32
	codeDigits           = 6
	codeValues           = 1_000_000
)

var (
	ErrSignInExpired     = errors.New("the sign-in has expired, was used up, or was never started in this browser")
	ErrTooManyEmails     = errors.New("too many sign-in emails for this address in the last hour")
	ErrTooManyWrongCodes = errors.New("too many wrong codes from this network in the last hour")
	ErrNoSession         = errors.New("no live session for this cookie")
)

type ErrNotInvited struct{ Contact string }

func (e ErrNotInvited) Error() string {
	return "this address is not on SIGN_IN_ALLOWED_EMAILS"
}

type ErrCodeWrong struct{ TriesLeft int }

func (e ErrCodeWrong) Error() string {
	return fmt.Sprintf("the code is wrong, %d tries left", e.TriesLeft)
}

type SignInStarted struct {
	BrowserSecret string
	ResendAt      time.Time
	ExpiresAt     time.Time
}

type SignedIn struct {
	SessionSecret string
	ExpiresAt     time.Time
}

type Login struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
}

type Auth struct {
	db        *pgxpool.Pool
	queries   store.TransactionQuerier
	emailer   email.Emailer
	templates email.Templates
	allowed   []string
	contact   string
}

func (a *Auth) mayReceiveCodes(address string) bool {
	if len(a.allowed) == 0 {
		return true
	}
	_, domain, _ := strings.Cut(address, "@")
	for _, entry := range a.allowed {
		if entry == address || entry == "@"+domain {
			return true
		}
	}
	return false
}

func NormalizeEmail(address string) string {
	return strings.ToLower(strings.TrimSpace(address))
}

func (a *Auth) StartEmailSignIn(ctx context.Context, address, previousBrowserSecret string) (*SignInStarted, error) {
	address = NormalizeEmail(address)
	if !a.mayReceiveCodes(address) {
		return nil, ErrNotInvited{Contact: a.contact}
	}
	browserSecret, err := newSecret()
	if err != nil {
		return nil, err
	}
	code, err := newCode()
	if err != nil {
		return nil, err
	}

	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := a.queries.WithTx(tx)

	if err := q.LockForSignIn(ctx, "email_sign_in:"+address); err != nil {
		return nil, fmt.Errorf("lock the address: %w", err)
	}
	now, err := q.NowAfterLocking(ctx)
	if err != nil {
		return nil, fmt.Errorf("read database time: %w", err)
	}
	since := now.Add(-limitWindow)
	sent, err := q.CountSignInEmails(ctx, store.CountSignInEmailsParams{Email: address, Since: since})
	if err != nil {
		return nil, fmt.Errorf("count sign-in emails: %w", err)
	}
	if sent >= emailsPerHour {
		return nil, ErrTooManyEmails
	}

	if previousBrowserSecret != "" {
		if err := q.DeleteEmailSignInByBrowser(ctx, hash(previousBrowserSecret)); err != nil {
			return nil, fmt.Errorf("cancel the earlier sign-in: %w", err)
		}
	}
	expiresAt := now.Add(codeLifetime)
	err = q.CreateEmailSignIn(ctx, store.CreateEmailSignInParams{
		BrowserHash: hash(browserSecret),
		Email:       address,
		CodeHash:    codeHash(browserSecret, code),
		ExpiresAt:   expiresAt,
		CreatedAt:   now,
	})
	if err != nil {
		return nil, fmt.Errorf("save the sign-in: %w", err)
	}
	if err := q.AddSignInEmail(ctx, store.AddSignInEmailParams{Email: address, CreatedAt: now}); err != nil {
		return nil, fmt.Errorf("count the sign-in email: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	message, err := a.templates.SignInCode(i18n.Language(ctx), code, codeLifetime)
	if err != nil {
		return nil, fmt.Errorf("build the sign-in email: %w", err)
	}
	if err := a.emailer.Send(ctx, address, *message); err != nil {
		return nil, fmt.Errorf("send the sign-in email: %w", err)
	}
	return &SignInStarted{BrowserSecret: browserSecret, ResendAt: now.Add(resendAfter), ExpiresAt: expiresAt}, nil
}

func (a *Auth) VerifyEmailCode(ctx context.Context, network netip.Prefix, browserSecret, code, previousSessionSecret string) (*SignedIn, error) {
	if browserSecret == "" {
		return nil, ErrSignInExpired
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := a.queries.WithTx(tx)

	if err := q.LockForSignIn(ctx, "sign_in_network:"+network.String()); err != nil {
		return nil, fmt.Errorf("lock the network: %w", err)
	}
	counted, err := q.NowAfterLocking(ctx)
	if err != nil {
		return nil, fmt.Errorf("read database time: %w", err)
	}
	wrong, err := q.CountWrongCodesFromNetwork(ctx, store.CountWrongCodesFromNetworkParams{Network: network, Since: counted.Add(-limitWindow)})
	if err != nil {
		return nil, fmt.Errorf("count wrong codes: %w", err)
	}
	if wrong >= wrongCodesPerNetwork {
		return nil, ErrTooManyWrongCodes
	}
	signIn, now, err := lockSignIn(ctx, q, hash(browserSecret), counted)
	if err != nil {
		return nil, err
	}

	if !hmac.Equal(signIn.CodeHash, codeHash(browserSecret, code)) {
		left, err := countWrongCode(ctx, q, signIn, network, now)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit: %w", err)
		}
		return nil, ErrCodeWrong{TriesLeft: left}
	}

	if err := q.DeleteEmailSignIn(ctx, signIn.ID); err != nil {
		return nil, fmt.Errorf("use up the sign-in: %w", err)
	}
	if previousSessionSecret != "" {
		if err := q.DeleteSessionBySecret(ctx, hash(previousSessionSecret)); err != nil {
			return nil, fmt.Errorf("end the earlier session: %w", err)
		}
	}
	signedIn, err := startSession(ctx, q, signIn.Email, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return signedIn, nil
}

func lockSignIn(ctx context.Context, q store.TransactionQuerier, browserHash []byte, before time.Time) (store.EmailSignIn, time.Time, error) {
	found, err := q.FindEmailSignIn(ctx, store.FindEmailSignInParams{BrowserHash: browserHash, Now: before})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.EmailSignIn{}, time.Time{}, ErrSignInExpired
	}
	if err != nil {
		return store.EmailSignIn{}, time.Time{}, fmt.Errorf("find the sign-in: %w", err)
	}
	if err := q.LockForSignIn(ctx, "email_sign_in:"+found.Email); err != nil {
		return store.EmailSignIn{}, time.Time{}, fmt.Errorf("lock the address: %w", err)
	}
	now, err := q.NowAfterLocking(ctx)
	if err != nil {
		return store.EmailSignIn{}, time.Time{}, fmt.Errorf("read database time: %w", err)
	}
	signIn, err := q.LockEmailSignIn(ctx, store.LockEmailSignInParams{ID: found.ID, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.EmailSignIn{}, time.Time{}, ErrSignInExpired
	}
	if err != nil {
		return store.EmailSignIn{}, time.Time{}, fmt.Errorf("lock the sign-in: %w", err)
	}
	return signIn, now, nil
}

func countWrongCode(ctx context.Context, q store.TransactionQuerier, signIn store.EmailSignIn, network netip.Prefix, now time.Time) (int, error) {
	tries := signIn.WrongCodes + 1
	if err := q.SetWrongCodes(ctx, store.SetWrongCodesParams{ID: signIn.ID, WrongCodes: tries}); err != nil {
		return 0, fmt.Errorf("count the wrong code: %w", err)
	}
	if err := q.AddWrongCode(ctx, store.AddWrongCodeParams{Network: network, CreatedAt: now}); err != nil {
		return 0, fmt.Errorf("count the wrong code for the network: %w", err)
	}
	left := max(triesPerCode-int(tries), 0)
	if left == 0 {
		if err := q.DeleteEmailSignIn(ctx, signIn.ID); err != nil {
			return 0, fmt.Errorf("end the used-up sign-in: %w", err)
		}
	}
	return left, nil
}

func startSession(ctx context.Context, q store.TransactionQuerier, address string, now time.Time) (*SignedIn, error) {
	user, err := q.UpsertUserByEmail(ctx, store.UpsertUserByEmailParams{Email: address, CreatedAt: now})
	if err != nil {
		return nil, fmt.Errorf("upsert user: %w", err)
	}
	sessionSecret, err := newSecret()
	if err != nil {
		return nil, err
	}
	expiresAt := now.Add(sessionLifetime)
	err = q.CreateSession(ctx, store.CreateSessionParams{
		UserID:        user.ID,
		SecretHash:    hash(sessionSecret),
		LastUsedAt:    now,
		IdleExpiresAt: now.Add(sessionIdle),
		ExpiresAt:     expiresAt,
	})
	if err != nil {
		return nil, fmt.Errorf("create the session: %w", err)
	}
	return &SignedIn{SessionSecret: sessionSecret, ExpiresAt: expiresAt}, nil
}

func (a *Auth) Authenticate(ctx context.Context, sessionSecret string) (Login, error) {
	if sessionSecret == "" {
		return Login{}, ErrNoSession
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return Login{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := a.queries.WithTx(tx)
	now, err := q.Now(ctx)
	if err != nil {
		return Login{}, fmt.Errorf("read database time: %w", err)
	}
	session, err := q.FindSession(ctx, store.FindSessionParams{SecretHash: hash(sessionSecret), Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return Login{}, ErrNoSession
	}
	if err != nil {
		return Login{}, fmt.Errorf("find the session: %w", err)
	}
	if now.Sub(session.LastUsedAt) >= touchAfter {
		err := q.TouchSession(ctx, store.TouchSessionParams{
			ID:            session.ID,
			LastUsedAt:    now,
			IdleExpiresAt: minTime(now.Add(sessionIdle), session.ExpiresAt),
		})
		if err != nil {
			return Login{}, fmt.Errorf("keep the session alive: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Login{}, fmt.Errorf("commit: %w", err)
	}
	return Login{UserID: session.UserID, SessionID: session.ID}, nil
}

func (a *Auth) SignOut(ctx context.Context, sessionSecret string) error {
	if sessionSecret == "" {
		return nil
	}
	if err := a.queries.DeleteSessionBySecret(ctx, hash(sessionSecret)); err != nil {
		return fmt.Errorf("delete the session: %w", err)
	}
	return nil
}

func (a *Auth) DeleteExpired(ctx context.Context) (int64, error) {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := a.queries.WithTx(tx)
	now, err := q.Now(ctx)
	if err != nil {
		return 0, fmt.Errorf("read database time: %w", err)
	}
	var deleted int64
	for _, step := range []struct {
		what string
		run  func() (int64, error)
	}{
		{"expired sessions", func() (int64, error) { return q.DeleteExpiredSessions(ctx, now) }},
		{"expired sign-ins", func() (int64, error) { return q.DeleteExpiredSignIns(ctx, now) }},
		{"old sign-in emails", func() (int64, error) { return q.DeleteOldSignInEmails(ctx, now.Add(-limitWindow)) }},
		{"old wrong codes", func() (int64, error) { return q.DeleteOldWrongCodes(ctx, now.Add(-limitWindow)) }},
	} {
		n, err := step.run()
		if err != nil {
			return 0, fmt.Errorf("delete %s: %w", step.what, err)
		}
		deleted += n
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return deleted, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func newSecret() (string, error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(codeValues))
	if err != nil {
		return "", fmt.Errorf("draw a code: %w", err)
	}
	return fmt.Sprintf("%0*d", codeDigits, n.Int64()), nil
}

func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func codeHash(browserSecret, code string) []byte {
	mac := hmac.New(sha256.New, []byte(browserSecret))
	mac.Write([]byte(code))
	return mac.Sum(nil)
}
