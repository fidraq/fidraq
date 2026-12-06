package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	paymentsstore "github.com/fidraq/fidraq/khazina/internal/payments/store"
)

type area struct {
	schema     string
	migrations fs.FS
}

var areas = []area{
	{schema: identitystore.Schema, migrations: identitystore.Migrations},
	{schema: paymentsstore.Schema, migrations: paymentsstore.Migrations},
}

func searchPath() string {
	schemas := make([]string, len(areas))
	for i, a := range areas {
		schemas[i] = a.schema
	}
	return strings.Join(schemas, ", ")
}

func NewPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("read the database address: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = searchPath()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	return pool, nil
}

func Migrate(ctx context.Context, dsn string) error {
	for _, a := range areas {
		if err := migrateArea(ctx, dsn, a); err != nil {
			return fmt.Errorf("migrate %s: %w", a.schema, err)
		}
	}
	return setDefaultSearchPath(ctx, dsn)
}

func setDefaultSearchPath(ctx context.Context, dsn string) (err error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect to set the search path: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close(context.Background())) }()
	var name string
	if err := conn.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil {
		return fmt.Errorf("read the database name: %w", err)
	}
	if _, err := conn.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{name}.Sanitize()+" SET search_path TO "+searchPath()); err != nil {
		return fmt.Errorf("set the database's search path: %w", err)
	}
	return nil
}

func migrateArea(ctx context.Context, dsn string, a area) error {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("read the database address: %w", err)
	}
	cfg.RuntimeParams["search_path"] = a.schema
	db := stdlib.OpenDB(*cfg)
	defer db.Close()

	if _, err := db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{a.schema}.Sanitize()); err != nil {
		return fmt.Errorf("create the schema: %w", err)
	}
	return runMigrations(db, a)
}

func runMigrations(db *sql.DB, a area) error {
	driver, err := postgres.WithInstance(db, &postgres.Config{SchemaName: a.schema, MigrationsTable: "schema_migrations"})
	if err != nil {
		return fmt.Errorf("prepare the migrator: %w", err)
	}
	source, err := iofs.New(a.migrations, "migrations")
	if err != nil {
		return fmt.Errorf("read the migrations: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		return fmt.Errorf("prepare the migrator: %w", err)
	}
	upErr := m.Up()
	sourceErr, driverErr := m.Close()
	if upErr != nil && !errors.Is(upErr, migrate.ErrNoChange) {
		return upErr
	}
	if err := errors.Join(sourceErr, driverErr); err != nil {
		return fmt.Errorf("close the migrator: %w", err)
	}
	return nil
}
