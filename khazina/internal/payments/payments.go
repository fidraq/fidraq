package payments

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fidraq/fidraq/khazina/internal/store"
)

type Payments struct {
	Gateways *Gateways
}

func New(db *pgxpool.Pool, q *store.Queries, adapters *Adapters) *Payments {
	c := &core{db: db, queries: q, gateways: adapters}
	return &Payments{Gateways: &Gateways{c: c, adapters: adapters}}
}
