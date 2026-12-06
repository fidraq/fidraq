package identity

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/jwt"
)

type Identity struct {
	Auth          *Auth
	Organizations *Organizations
	Accounts      *Accounts
}

func New(
	db *pgxpool.Pool,
	emailer email.Emailer,
	emailTemplates email.Templates,
	jwtIssuer *jwt.Issuer,
	jwtVerifier *jwt.Verifier,
) *Identity {
	queries := store.NewTransactionQuerier(db)
	return &Identity{
		Auth: &Auth{
			db:             db,
			queries:        queries,
			emailer:        emailer,
			emailTemplates: emailTemplates,
			jwtIssuer:      jwtIssuer,
			jwtVerifier:    jwtVerifier,
		},
		Organizations: &Organizations{queries: queries},
		Accounts:      NewAccounts(db),
	}
}
