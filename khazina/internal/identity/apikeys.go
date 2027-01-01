package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash/crc32"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

const (
	maxActiveKeys  = 20
	keySecretBytes = 32
	secretBody     = 43
	secretChecksum = 6
	secretHint     = 4
	base62         = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var secretPrefixes = map[store.Environment]string{
	store.EnvironmentTest: "sk_test_",
	store.EnvironmentLive: "sk_live_",
}

var (
	ErrAPIKeyInvalid  = errors.New("the API key is malformed, revoked or unknown")
	ErrAPIKeyNotFound = errors.New("the API key does not exist or was revoked")
	ErrTooManyAPIKeys = errors.New("the account already has as many active API keys as it can in this environment")
)

type APIKey struct {
	ID           uuid.UUID
	AccountID    uuid.UUID
	Environment  store.Environment
	Name         string
	SecretHint   string
	CreatorName  string
	CreatorEmail string
	CreatedAt    time.Time
	LastUsedAt   *time.Time
}

type APIKeyCaller struct {
	ID          uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
}

type CreateAPIKeyRequest struct {
	UserID      uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
	Name        string
}

type ListAPIKeysRequest struct {
	UserID      uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
}

type RevokeAPIKeyRequest struct {
	UserID uuid.UUID
	KeyID  uuid.UUID
}

type APIKeys struct {
	db      *pgxpool.Pool
	queries store.TransactionQuerier
}

func (k *APIKeys) Create(ctx context.Context, r CreateAPIKeyRequest) (APIKey, string, error) {
	name, err := cleanName(r.Name)
	if err != nil {
		return APIKey{}, "", err
	}
	prefix, ok := secretPrefixes[r.Environment]
	if !ok {
		return APIKey{}, "", fmt.Errorf("unknown environment %q", r.Environment)
	}
	secret, err := newKeySecret(prefix)
	if err != nil {
		return APIKey{}, "", err
	}
	tx, err := k.db.Begin(ctx)
	if err != nil {
		return APIKey{}, "", fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := k.queries.WithTx(tx)

	if err := manager(ctx, q, r.AccountID, r.UserID); err != nil {
		return APIKey{}, "", err
	}
	if _, err := q.LockAccount(ctx, r.AccountID); err != nil {
		return APIKey{}, "", fmt.Errorf("lock the account: %w", err)
	}
	now, err := q.NowAfterLocking(ctx)
	if err != nil {
		return APIKey{}, "", fmt.Errorf("read database time: %w", err)
	}
	active, err := q.CountActiveAPIKeys(ctx, store.CountActiveAPIKeysParams{AccountID: r.AccountID, Environment: r.Environment})
	if err != nil {
		return APIKey{}, "", fmt.Errorf("count the account's keys: %w", err)
	}
	if active >= maxActiveKeys {
		return APIKey{}, "", ErrTooManyAPIKeys
	}
	row, err := q.CreateAPIKey(ctx, store.CreateAPIKeyParams{
		AccountID:   r.AccountID,
		Environment: r.Environment,
		Name:        name,
		SecretHash:  hashSecret(secret),
		SecretHint:  secret[len(secret)-secretHint:],
		CreatedBy:   r.UserID,
		CreatedAt:   now,
	})
	if err != nil {
		return APIKey{}, "", fmt.Errorf("create the key: %w", err)
	}
	creator, err := q.GetUser(ctx, r.UserID)
	if err != nil {
		return APIKey{}, "", fmt.Errorf("read the key's creator: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return APIKey{}, "", fmt.Errorf("commit: %w", err)
	}
	return APIKey{
		ID:           row.ID,
		AccountID:    row.AccountID,
		Environment:  row.Environment,
		Name:         row.Name,
		SecretHint:   row.SecretHint,
		CreatorName:  creator.Name,
		CreatorEmail: creator.Email,
		CreatedAt:    row.CreatedAt,
	}, secret, nil
}

func (k *APIKeys) List(ctx context.Context, r ListAPIKeysRequest) ([]APIKey, error) {
	if err := manager(ctx, k.queries, r.AccountID, r.UserID); err != nil {
		return nil, err
	}
	rows, err := k.queries.ListAPIKeys(ctx, store.ListAPIKeysParams{AccountID: r.AccountID, Environment: r.Environment})
	if err != nil {
		return nil, fmt.Errorf("list the account's keys: %w", err)
	}
	keys := make([]APIKey, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, APIKey{
			ID:           row.ID,
			AccountID:    row.AccountID,
			Environment:  row.Environment,
			Name:         row.Name,
			SecretHint:   row.SecretHint,
			CreatorName:  row.CreatorName,
			CreatorEmail: row.CreatorEmail,
			CreatedAt:    row.CreatedAt,
			LastUsedAt:   row.LastUsedAt,
		})
	}
	return keys, nil
}

func (k *APIKeys) Revoke(ctx context.Context, r RevokeAPIKeyRequest) error {
	tx, err := k.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := k.queries.WithTx(tx)

	key, err := q.GetAPIKeyForRevoke(ctx, r.KeyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAPIKeyNotFound
	}
	if err != nil {
		return fmt.Errorf("read the key: %w", err)
	}
	now, err := q.NowAfterLocking(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	if err := manager(ctx, q, key.AccountID, r.UserID); err != nil {
		if errors.Is(err, ErrAccountNotFound) {
			return ErrAPIKeyNotFound
		}
		return err
	}
	if err := q.RevokeAPIKey(ctx, store.RevokeAPIKeyParams{ID: key.ID, RevokedAt: &now}); err != nil {
		return fmt.Errorf("revoke the key: %w", err)
	}
	return tx.Commit(ctx)
}

func (k *APIKeys) Authenticate(ctx context.Context, secret string) (APIKeyCaller, error) {
	if !wellFormed(secret) {
		return APIKeyCaller{}, ErrAPIKeyInvalid
	}
	row, err := k.queries.FindAPIKeyBySecretHash(ctx, hashSecret(secret))
	if errors.Is(err, pgx.ErrNoRows) {
		return APIKeyCaller{}, ErrAPIKeyInvalid
	}
	if err != nil {
		return APIKeyCaller{}, fmt.Errorf("find the key: %w", err)
	}
	if row.Stale {
		if err := k.queries.TouchAPIKey(ctx, row.ID); err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("failed to note when an API key was last used")
		}
	}
	return APIKeyCaller{ID: row.ID, AccountID: row.AccountID, Environment: row.Environment}, nil
}

func manager(ctx context.Context, q store.Querier, accountID, userID uuid.UUID) error {
	role, err := q.GetAccountRole(ctx, store.GetAccountRoleParams{ID: accountID, UserID: userID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrAccountNotFound
	case err != nil:
		return fmt.Errorf("read the user's role: %w", err)
	case role != store.OrganizationRoleOwner && role != store.OrganizationRoleAdmin:
		return ErrNotAllowed
	}
	return nil
}

func newKeySecret(prefix string) (string, error) {
	raw := make([]byte, keySecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	body := prefix + base62Fixed(new(big.Int).SetBytes(raw), secretBody)
	return body + checksum(body), nil
}

func wellFormed(secret string) bool {
	for _, prefix := range secretPrefixes {
		if !strings.HasPrefix(secret, prefix) || len(secret) != len(prefix)+secretBody+secretChecksum {
			continue
		}
		body := secret[:len(secret)-secretChecksum]
		return checksum(body) == secret[len(body):]
	}
	return false
}

func checksum(body string) string {
	return base62Fixed(new(big.Int).SetUint64(uint64(crc32.ChecksumIEEE([]byte(body)))), secretChecksum)
}

func base62Fixed(n *big.Int, width int) string {
	out := make([]byte, width)
	base := big.NewInt(int64(len(base62)))
	digit := new(big.Int)
	for i := width - 1; i >= 0; i-- {
		n.DivMod(n, base, digit)
		out[i] = base62[digit.Int64()]
	}
	return string(out)
}

func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}
