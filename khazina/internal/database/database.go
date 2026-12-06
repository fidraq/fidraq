package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/exaring/otelpgx"
	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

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
	if !strings.Contains(dsn, "pool_max_conns") {
		cfg.MaxConns = defaultMaxConns
	}
	cfg.ConnConfig.Tracer = otelpgx.NewTracer(otelpgx.WithSpanNameFunc(QueryName))
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	if err := otelpgx.RecordStats(pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("record database pool metrics: %w", err)
	}
	return pool, nil
}

func QueryName(sql string) string {
	for line := range strings.Lines(sql) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "-- name: "); ok {
			if fields := strings.Fields(name); len(fields) > 0 {
				return fields[0]
			}
		}
	}
	if fields := strings.Fields(sql); len(fields) > 0 {
		return strings.ToUpper(fields[0])
	}
	return "query"
}

const (
	RiverSchema     = "river"
	defaultMaxConns = 30
)

func Migrate(ctx context.Context, dsn string) error {
	for _, a := range areas {
		if err := migrateArea(ctx, dsn, a); err != nil {
			return fmt.Errorf("migrate %s: %w", a.schema, err)
		}
	}
	if err := migrateRiver(ctx, dsn); err != nil {
		return fmt.Errorf("migrate %s: %w", RiverSchema, err)
	}
	return setDefaultSearchPath(ctx, dsn)
}

func migrateRiver(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{RiverSchema}.Sanitize()); err != nil {
		return fmt.Errorf("create the schema: %w", err)
	}
	migrator, err := riverMigrator(pool)
	if err != nil {
		return err
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return err
	}
	return nil
}

func riverMigrator(pool *pgxpool.Pool) (*rivermigrate.Migrator[pgx.Tx], error) {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Schema: RiverSchema})
	if err != nil {
		return nil, fmt.Errorf("prepare the river migrator: %w", err)
	}
	return migrator, nil
}

func Fingerprint() (string, error) {
	h := sha256.New()
	for _, a := range areas {
		err := fs.WalkDir(a.migrations, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			body, err := fs.ReadFile(a.migrations, path)
			if err != nil {
				return err
			}
			h.Write([]byte(a.schema + "/" + path))
			h.Write(body)
			return nil
		})
		if err != nil {
			return "", fmt.Errorf("read the %s migrations: %w", a.schema, err)
		}
	}
	migrator, err := riverMigrator(nil)
	if err != nil {
		return "", err
	}
	for _, m := range migrator.AllVersions() {
		_, _ = fmt.Fprintf(h, "%s/%d", RiverSchema, m.Version)
		h.Write([]byte(m.SQLUp))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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
