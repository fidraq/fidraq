package database

import (
	"context"
	"io/fs"
)

func MigrateArea(ctx context.Context, dsn, schema string, files fs.FS) error {
	return migrateArea(ctx, dsn, area{schema: schema, migrations: files})
}
