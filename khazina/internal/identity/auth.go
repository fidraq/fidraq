package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/jwt"
)

const (
	authIntentLifetime  = 15 * time.Minute
	userSessionLifetime = 30 * 24 * time.Hour
)

var (
	ErrAuthIntentTokenInvalid = errors.New("auth intent token invalid")
	ErrSessionExpired         = errors.New("session expired")
	ErrSessionRevoked         = errors.New("session revoked")
	ErrInvalidArgument        = errors.New("invalid argument")
)

type (
	InitiateAuthRequest struct {
		Email string
	}
	InitiateAuthResponse struct{}

	CompleteAuthRequest struct {
		Token string
	}
	CompleteAuthResponse struct {
		AccessToken  string
		RefreshToken string
	}

	RefreshTokenRequest struct {
		Token string
	}
	RefreshTokenResponse struct {
		AccessToken  string
		RefreshToken string
	}

	LogoutRequest struct {
		SessionID uuid.UUID
		UserID    uuid.UUID
	}
	LogoutResponse struct{}
)

type Auth struct {
	db             *pgxpool.Pool
	queries        store.TransactionQuerier
	emailer        email.Emailer
	emailTemplates email.Templates
	jwtIssuer      *jwt.Issuer
	jwtVerifier    *jwt.Verifier
}

func (a *Auth) InitiateAuth(ctx context.Context, r InitiateAuthRequest) (*InitiateAuthResponse, error) {
	token := uuid.New()
	tokenHash := sha256.Sum256([]byte(token.String()))

	now, err := a.queries.Now(ctx)
	if err != nil {
		return nil, fmt.Errorf("read database time: %w", err)
	}

	err = a.queries.CreateAuthIntent(ctx, store.CreateAuthIntentParams{
		Email:     r.Email,
		TokenHash: tokenHash[:],
		ExpiresAt: now.Add(authIntentLifetime),
	})
	if err != nil {
		return nil, fmt.Errorf("create auth intent: %w", err)
	}

	template, err := a.emailTemplates.MagicLink(i18n.Language(ctx), token.String(), authIntentLifetime)
	if err != nil {
		return nil, fmt.Errorf("build magic link email: %w", err)
	}

	if err := a.emailer.Send(ctx, email.FromEmail_NoReplyEmail, r.Email, *template); err != nil {
		return nil, fmt.Errorf("send magic link email: %w", err)
	}

	return &InitiateAuthResponse{}, nil
}

func (a *Auth) CompleteAuth(ctx context.Context, r CompleteAuthRequest) (*CompleteAuthResponse, error) {
	tokenHash := sha256.Sum256([]byte(r.Token))

	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := a.queries.WithTx(tx)

	now, err := q.Now(ctx)
	if err != nil {
		return nil, fmt.Errorf("read database time: %w", err)
	}

	userEmail, err := q.ConsumeAuthIntent(ctx, store.ConsumeAuthIntentParams{TokenHash: tokenHash[:], Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrAuthIntentTokenInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("consume auth intent: %w", err)
	}

	name := strings.Split(userEmail, "@")[0]
	user, err := q.UpsertUserByEmail(ctx, store.UpsertUserByEmailParams{Name: name, Email: userEmail})
	if err != nil {
		return nil, fmt.Errorf("upsert user: %w", err)
	}

	hasOrganization, err := q.UserHasOrganization(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("check organizations: %w", err)
	}
	if !hasOrganization {
		if err := createDefaultOrganization(ctx, q, user.ID, name); err != nil {
			return nil, err
		}
	}

	jti := uuid.New()
	jtiHash := sha256.Sum256([]byte(jti.String()))
	session, err := q.CreateUserSession(ctx, store.CreateUserSessionParams{
		UserID:         user.ID,
		CurrentJtiHash: jtiHash[:],
		ExpiresAt:      now.Add(userSessionLifetime),
	})
	if err != nil {
		return nil, fmt.Errorf("create user session: %w", err)
	}

	tokens, err := a.jwtIssuer.IssueTokenPair(user.ID, session.ID, jti)
	if err != nil {
		return nil, fmt.Errorf("issue tokens: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	return &CompleteAuthResponse{AccessToken: tokens.AccessToken, RefreshToken: tokens.RefreshToken}, nil
}

func createDefaultOrganization(ctx context.Context, q store.TransactionQuerier, userID uuid.UUID, name string) error {
	organization, err := q.CreateOrganization(ctx, fmt.Sprintf("%s's Organization", name))
	if err != nil {
		return fmt.Errorf("create default organization: %w", err)
	}

	err = q.AddOrganizationMember(ctx, store.AddOrganizationMemberParams{
		OrganizationID: organization.ID,
		UserID:         userID,
		Role:           store.OrganizationRoleOwner,
	})
	if err != nil {
		return fmt.Errorf("add organization owner: %w", err)
	}

	_, err = q.CreateAccount(ctx, store.CreateAccountParams{
		OrganizationID: organization.ID,
		Name:           "Default account",
	})
	if err != nil {
		return fmt.Errorf("create default account: %w", err)
	}
	return nil
}

func (a *Auth) RefreshToken(ctx context.Context, r RefreshTokenRequest) (*RefreshTokenResponse, error) {
	claims, err := a.jwtVerifier.Verify(r.Token)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return nil, ErrSessionExpired
	}
	if errors.Is(err, jwt.ErrTokenMalformed) {
		return nil, ErrInvalidArgument
	}
	if err != nil {
		return nil, fmt.Errorf("verify refresh token: %w", err)
	}
	if err := claims.MustBeRefresh(); err != nil {
		return nil, ErrInvalidArgument
	}

	sessionID, err := uuid.Parse(claims.SessionID)
	if err != nil {
		return nil, ErrInvalidArgument
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return nil, ErrInvalidArgument
	}

	tx, err := a.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := a.queries.WithTx(tx)

	now, err := q.Now(ctx)
	if err != nil {
		return nil, fmt.Errorf("read database time: %w", err)
	}

	session, err := q.LockUserSession(ctx, store.LockUserSessionParams{ID: sessionID, UserID: userID, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSessionExpired
	}
	if err != nil {
		return nil, fmt.Errorf("lock user session: %w", err)
	}

	presentedHash := sha256.Sum256([]byte(claims.ID))
	if !bytes.Equal(session.CurrentJtiHash, presentedHash[:]) {
		log.Ctx(ctx).Warn().Str("session_id", sessionID.String()).Msg("old refresh token reused, revoking session")
		if err := q.DeleteUserSession(ctx, store.DeleteUserSessionParams{ID: sessionID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("revoke user session: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit: %w", err)
		}
		return nil, ErrSessionRevoked
	}

	newJti := uuid.New()
	newJtiHash := sha256.Sum256([]byte(newJti.String()))
	err = q.RotateUserSession(ctx, store.RotateUserSessionParams{
		ID:             sessionID,
		CurrentJtiHash: newJtiHash[:],
		ExpiresAt:      now.Add(userSessionLifetime),
	})
	if err != nil {
		return nil, fmt.Errorf("rotate user session: %w", err)
	}

	tokens, err := a.jwtIssuer.IssueTokenPair(userID, sessionID, newJti)
	if err != nil {
		return nil, fmt.Errorf("issue tokens: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	return &RefreshTokenResponse{AccessToken: tokens.AccessToken, RefreshToken: tokens.RefreshToken}, nil
}

func (a *Auth) Logout(ctx context.Context, r LogoutRequest) (*LogoutResponse, error) {
	err := a.queries.DeleteUserSession(ctx, store.DeleteUserSessionParams{ID: r.SessionID, UserID: r.UserID})
	if err != nil {
		return nil, fmt.Errorf("delete user session: %w", err)
	}
	return &LogoutResponse{}, nil
}
