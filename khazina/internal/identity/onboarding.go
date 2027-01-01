package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

const (
	maxNameLength         = 100
	maxOwnedOrganizations = 10
)

var (
	ErrOrganizationNotFound = errors.New("the organization does not exist or the user is not in it")
	ErrNotAllowed           = errors.New("the user's role does not allow this")
	ErrTooManyOrganizations = errors.New("the user already owns as many organizations as one person can")
	ErrKeyReused            = errors.New("the idempotency key was used for a different organization")
	ErrNameInvalid          = errors.New("a name must be one line of 1 to 100 characters with no control or text-direction characters")
)

type CreateOrganizationRequest struct {
	UserID         uuid.UUID
	Name           string
	AccountName    string
	IdempotencyKey uuid.UUID
}

type RenameAccountRequest struct {
	UserID    uuid.UUID
	AccountID uuid.UUID
	Name      string
}

type RenameOrganizationRequest struct {
	UserID         uuid.UUID
	OrganizationID uuid.UUID
	Name           string
}

func requestHash(names ...string) []byte {
	h := sha256.New()
	for _, name := range names {
		h.Write([]byte(strconv.Itoa(len(name))))
		h.Write([]byte{':'})
		h.Write([]byte(name))
	}
	return h.Sum(nil)
}

func cleanName(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || utf8.RuneCountInString(value) > maxNameLength || !utf8.ValidString(value) || strings.ContainsFunc(value, notInName) {
		return "", ErrNameInvalid
	}
	return value, nil
}

func notInName(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

func (o *Organizations) Create(ctx context.Context, r CreateOrganizationRequest) (uuid.UUID, error) {
	name, err := cleanName(r.Name)
	if err != nil {
		return uuid.Nil, err
	}
	accountName, err := cleanName(r.AccountName)
	if err != nil {
		return uuid.Nil, err
	}
	fingerprint := requestHash(name, accountName)
	tx, err := o.db.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := o.queries.WithTx(tx)

	if _, err := q.LockUser(ctx, r.UserID); err != nil {
		return uuid.Nil, fmt.Errorf("lock the user: %w", err)
	}
	now, err := q.NowAfterLocking(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("read database time: %w", err)
	}
	existing, err := q.FindOrganizationByIdempotencyKey(ctx, store.FindOrganizationByIdempotencyKeyParams{CreatedBy: r.UserID, IdempotencyKey: r.IdempotencyKey})
	switch {
	case err == nil && !bytes.Equal(existing.RequestHash, fingerprint):
		return uuid.Nil, ErrKeyReused
	case err == nil:
		return existing.ID, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return uuid.Nil, fmt.Errorf("find an earlier try: %w", err)
	}
	owned, err := q.CountOwnedOrganizations(ctx, r.UserID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("count owned organizations: %w", err)
	}
	if owned >= maxOwnedOrganizations {
		return uuid.Nil, ErrTooManyOrganizations
	}

	organization, err := q.CreateOrganization(ctx, store.CreateOrganizationParams{Name: name, CreatedBy: r.UserID, IdempotencyKey: r.IdempotencyKey, RequestHash: fingerprint, CreatedAt: now})
	if err != nil {
		return uuid.Nil, fmt.Errorf("create the organization: %w", err)
	}
	err = q.AddOrganizationMember(ctx, store.AddOrganizationMemberParams{OrganizationID: organization.ID, UserID: r.UserID, Role: store.OrganizationRoleOwner, CreatedAt: now})
	if err != nil {
		return uuid.Nil, fmt.Errorf("make the user its owner: %w", err)
	}
	if _, err := q.CreateAccount(ctx, store.CreateAccountParams{OrganizationID: organization.ID, Name: accountName, CreatedAt: now}); err != nil {
		return uuid.Nil, fmt.Errorf("create its first account: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit: %w", err)
	}
	return organization.ID, nil
}

func (o *Organizations) SetUserName(ctx context.Context, userID uuid.UUID, name string) (string, error) {
	name, err := cleanName(name)
	if err != nil {
		return "", err
	}
	now, err := o.queries.Now(ctx)
	if err != nil {
		return "", fmt.Errorf("read database time: %w", err)
	}
	if err := o.queries.SetUserName(ctx, store.SetUserNameParams{ID: userID, Name: name, UpdatedAt: now}); err != nil {
		return "", fmt.Errorf("save the name: %w", err)
	}
	return name, nil
}

func (o *Organizations) Rename(ctx context.Context, r RenameOrganizationRequest) error {
	name, err := cleanName(r.Name)
	if err != nil {
		return err
	}
	tx, err := o.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := o.queries.WithTx(tx)

	now, err := q.Now(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	role, err := q.GetOrganizationRole(ctx, store.GetOrganizationRoleParams{OrganizationID: r.OrganizationID, UserID: r.UserID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrOrganizationNotFound
	case err != nil:
		return fmt.Errorf("read the user's role: %w", err)
	case role != store.OrganizationRoleOwner && role != store.OrganizationRoleAdmin:
		return ErrNotAllowed
	}
	if err := q.RenameOrganization(ctx, store.RenameOrganizationParams{ID: r.OrganizationID, Name: name, UpdatedAt: now}); err != nil {
		return fmt.Errorf("rename the organization: %w", err)
	}
	return tx.Commit(ctx)
}

func (o *Organizations) RenameAccount(ctx context.Context, r RenameAccountRequest) error {
	name, err := cleanName(r.Name)
	if err != nil {
		return err
	}
	tx, err := o.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := o.queries.WithTx(tx)

	now, err := q.Now(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	role, err := q.GetAccountRole(ctx, store.GetAccountRoleParams{ID: r.AccountID, UserID: r.UserID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrAccountNotFound
	case err != nil:
		return fmt.Errorf("read the user's role: %w", err)
	case role != store.OrganizationRoleOwner && role != store.OrganizationRoleAdmin:
		return ErrNotAllowed
	}
	if err := q.RenameAccount(ctx, store.RenameAccountParams{ID: r.AccountID, Name: name, UpdatedAt: now}); err != nil {
		return fmt.Errorf("rename the account: %w", err)
	}
	return tx.Commit(ctx)
}
