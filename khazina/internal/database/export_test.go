package database

import (
	"context"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func MigrateArea(ctx context.Context, dsn, schema string, files fs.FS) error {
	return migrateArea(ctx, dsn, area{schema: schema, migrations: files})
}

func NewPoolWaiting(ctx context.Context, dsn string, wait time.Duration) (*pgxpool.Pool, error) {
	return newPool(ctx, dsn, wait)
}
