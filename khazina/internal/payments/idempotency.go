package payments

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const (
	KeyKept         = 24 * time.Hour
	MaxKeyBytes     = 255
	keysIndex       = "idempotency_keys_pkey"
	opCreateSession = "checkout_session.create"
	opCreateLink    = "payment_link.create"
)

type idempotent struct {
	key       string
	operation string
	hash      []byte
}

func ValidKey(key string) bool {
	if len(key) < 1 || len(key) > MaxKeyBytes || key[0] == ' ' || key[len(key)-1] == ' ' {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < ' ' || key[i] > '~' {
			return false
		}
	}
	return true
}

func newIdempotent(key, operation string, hash []byte) (*idempotent, error) {
	if key == "" {
		return nil, nil
	}
	if !ValidKey(key) {
		return nil, invalid(reason.IdempotencyKeyInvalid)
	}
	return &idempotent{key: key, operation: operation, hash: hash}, nil
}

func (c *core) earlier(ctx context.Context, accountID uuid.UUID, env store.Environment, k idempotent) (uuid.UUID, error) {
	now, err := c.now(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	row, err := c.queries.FindIdempotencyKey(ctx, store.FindIdempotencyKeyParams{AccountID: accountID, Environment: env, Key: k.key, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find what this idempotency key made: %w", err)
	}
	if row.Operation != k.operation || !bytes.Equal(row.RequestHash, k.hash) {
		return uuid.Nil, newError(ErrIdempotencyMismatch, reason.IdempotencyKeyReused)
	}
	return row.ResourceID, nil
}

func (c *core) claim(ctx context.Context, q *store.Queries, accountID uuid.UUID, env store.Environment, k idempotent, resourceID uuid.UUID, now time.Time) error {
	if err := q.DeleteExpiredIdempotencyKey(ctx, store.DeleteExpiredIdempotencyKeyParams{AccountID: accountID, Environment: env, Key: k.key, Now: now}); err != nil {
		return fmt.Errorf("free an expired idempotency key: %w", err)
	}
	err := q.CreateIdempotencyKey(ctx, store.CreateIdempotencyKeyParams{
		AccountID:   accountID,
		Environment: env,
		Key:         k.key,
		Operation:   k.operation,
		RequestHash: k.hash,
		ResourceID:  resourceID,
		CreatedAt:   now,
		ExpiresAt:   now.Add(KeyKept),
	})
	if err != nil {
		return fmt.Errorf("keep the idempotency key: %w", err)
	}
	return nil
}

func keyTaken(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == keysIndex
}
