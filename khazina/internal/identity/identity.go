package identity

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

type Identity struct {
	Auth          *Auth
	Organizations *Organizations
	Accounts      *Accounts
	APIKeys       *APIKeys
	Notices       *Notices
}

func New(db *pgxpool.Pool, emailer email.Emailer, templates email.Templates) *Identity {
	queries := store.NewTransactionQuerier(db)
	return &Identity{
		Auth:          &Auth{db: db, queries: queries, emailer: emailer, templates: templates},
		Organizations: &Organizations{db: db, queries: queries},
		Accounts:      NewAccounts(db),
		APIKeys:       &APIKeys{db: db, queries: queries},
		Notices:       &Notices{queries: queries, emailer: emailer, templates: templates},
	}
}
