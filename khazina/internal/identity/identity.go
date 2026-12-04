package identity

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/pkg/jwt"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

type Identity struct {
	Auth          *Auth
	Organizations *Organizations
}

func New(
	db *pgxpool.Pool,
	queries store.TransactionQuerier,
	emailer email.Emailer,
	emailTemplates email.Templates,
	jwtIssuer *jwt.Issuer,
	jwtVerifier *jwt.Verifier,
) *Identity {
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
	}
}
