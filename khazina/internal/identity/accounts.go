package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

var ErrAccountNotFound = errors.New("account not found")

type Accounts struct {
	queries store.Querier
}

func (a *Accounts) ScopeForUser(ctx context.Context, userID uuid.UUID) (Scope, error) {
	rows, err := a.queries.ListAccountRolesForUser(ctx, userID)
	if err != nil {
		return Scope{}, fmt.Errorf("list the user's accounts: %w", err)
	}
	roles := make(map[uuid.UUID]store.OrganizationRole, len(rows))
	for _, row := range rows {
		roles[row.AccountID] = row.Role
	}
	return Scope{roles: roles}, nil
}

func (a *Accounts) Get(ctx context.Context, id uuid.UUID) (Account, error) {
	row, err := a.queries.GetAccount(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("get account: %w", err)
	}
	return Account{ID: row.ID, Name: row.Name}, nil
}

func NewAccounts(db store.DBTX) *Accounts {
	return &Accounts{queries: store.New(db)}
}
