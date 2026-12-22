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

type Option func(*Auth)

func AllowedEmails(entries []string, contact string) Option {
	return func(a *Auth) {
		a.allowed = entries
		a.contact = contact
	}
}

func New(db *pgxpool.Pool, emailer email.Emailer, templates email.Templates, options ...Option) *Identity {
	queries := store.NewTransactionQuerier(db)
	auth := &Auth{db: db, queries: queries, emailer: emailer, templates: templates}
	for _, option := range options {
		option(auth)
	}
	return &Identity{
		Auth:          auth,
		Organizations: &Organizations{db: db, queries: queries},
		Accounts:      NewAccounts(db),
		APIKeys:       &APIKeys{db: db, queries: queries},
		Notices:       &Notices{queries: queries, emailer: emailer, templates: templates},
	}
}
