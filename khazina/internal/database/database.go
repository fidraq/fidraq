package database

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/sync/singleflight"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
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
	return NewPoolWaiting(ctx, dsn, writerWait)
}

func NewPoolWaiting(ctx context.Context, dsn string, wait time.Duration) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("read the database address: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = searchPath()
	if !strings.Contains(dsn, "pool_max_conns") {
		cfg.MaxConns = defaultMaxConns
	}
	limitConnects(cfg.ConnConfig)
	var waiting singleflight.Group
	var away atomic.Bool
	cfg.BeforeConnect = func(connecting context.Context, conn *pgx.ConnConfig) error {
		_, err, _ := waiting.Do("", func() (any, error) {
			err := waitForWriter(connecting, &conn.Config, wait)
			if errors.Is(err, ErrDatabaseAway) && away.CompareAndSwap(false, true) {
				alerts.Raise(ctx, alerts.Alert{Kind: alerts.DatabaseAway, Message: "the database has not accepted connections for the whole wait, so requests fail until it is back", Err: err})
			}
			return nil, err
		})
		return err
	}
	var pool *pgxpool.Pool
	var generation atomic.Int64
	var dropping sync.Mutex
	cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		conn.PgConn().CustomData()[generationKey] = generation.Load()
		return nil
	}
	cfg.ShouldPing = never
	cfg.PrepareConn = func(asking context.Context, conn *pgx.Conn) (bool, error) {
		_, err := attempt(asking, func(try context.Context) (bool, error) { return true, conn.Ping(try) })
		if err == nil {
			away.Store(false)
			return true, nil
		}
		if asking.Err() != nil {
			return false, asking.Err()
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			return false, nil
		}
		opened, _ := conn.PgConn().CustomData()[generationKey].(int64)
		dropping.Lock()
		defer dropping.Unlock()
		if generation.CompareAndSwap(opened, opened+1) {
			idle := pool.Stat().IdleConns()
			pool.Reset()
			resets.Add(asking, 1)
			log.Ctx(asking).Warn().Err(err).Int32("idle_dropped", idle).Msg("a pooled database connection did not answer its ping in time, so every idle connection was dropped: they all went to the same writer")
		}
		return false, nil
	}
	cfg.ConnConfig.Tracer = otelpgx.NewTracer(otelpgx.WithSpanNameFunc(QueryName))
	pool, err = pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	if err := otelpgx.RecordStats(pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("record database pool metrics: %w", err)
	}
	return pool, nil
}

var ErrDatabaseAway = errors.New("the database has not accepted connections")

func waitForWriter(ctx context.Context, cfg *pgconn.Config, wait time.Duration) error {
	closed := ctx
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	started := time.Now()
	pause := writerRetryFirst
	waited := false
	for {
		conn, err := attempt(ctx, func(try context.Context) (*pgconn.PgConn, error) { return pgconn.ConnectConfig(try, cfg) })
		if err == nil {
			if waited {
				log.Ctx(ctx).Info().Dur("waited", time.Since(started)).Msg("the database accepts connections again")
			}
			_, _ = attempt(ctx, func(try context.Context) (bool, error) { return true, conn.Close(try) })
			return nil
		}
		if !writerAway(err) {
			return err
		}
		if !waited {
			log.Ctx(ctx).Warn().Err(err).Dur("wait", wait).Msg("the database does not accept connections, as when its writer moves to another server; waiting for it instead of failing the request")
			waited = true
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
		if closed.Err() != nil {
			return fmt.Errorf("the database pool closed while a request waited for the database: %s", err.Error())
		}
		if ctx.Err() != nil {
			return fmt.Errorf("%w for %s: %s", ErrDatabaseAway, wait, err.Error())
		}
		pause = min(pause*2, writerRetryLast)
	}
}

func limitConnects(cfg *pgx.ConnConfig) {
	if cfg.ConnectTimeout <= 0 || cfg.ConnectTimeout > connectAttempt {
		cfg.ConnectTimeout = connectAttempt
	}
	lookup := cfg.LookupFunc
	cfg.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
		return attempt(ctx, func(try context.Context) ([]string, error) { return lookup(try, host) })
	}
}

func connectOnce(ctx context.Context, cfg *pgx.ConnConfig) (*pgx.Conn, error) {
	return attempt(ctx, func(try context.Context) (*pgx.Conn, error) { return pgx.ConnectConfig(try, cfg) })
}

func attempt[C any](ctx context.Context, connect func(context.Context) (C, error)) (C, error) {
	ctx, cancel := context.WithTimeout(ctx, connectAttempt)
	defer cancel()
	return connect(ctx)
}

func Away(err error) bool {
	if errors.Is(err, ErrDatabaseAway) {
		return true
	}
	var connecting *pgconn.ConnectError
	return errors.As(err, &connecting) && writerAway(connecting)
}

func writerAway(err error) bool {
	var refused *pgconn.PgError
	if !errors.As(err, &refused) {
		return true
	}
	switch refused.Code {
	case adminShutdown, crashShutdown, cannotConnectNow:
		return true
	}
	return false
}

func Full(err error) bool {
	var connecting *pgconn.ConnectError
	var refused *pgconn.PgError
	return errors.As(err, &connecting) && errors.As(connecting, &refused) && refused.Code == tooManyConnections
}

var resets = func() metric.Int64Counter {
	c, err := otel.Meter("github.com/fidraq/fidraq/khazina/internal/database").Int64Counter("fidraq.database.pool.resets",
		metric.WithDescription("Times the pool dropped every idle connection because one did not answer its ping in time"), metric.WithUnit("{reset}"))
	if err != nil {
		otel.Handle(err)
	}
	return c
}()

func never(context.Context, pgxpool.ShouldPingParams) bool {
	return false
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
	defaultMaxConns = 20
)

const migrateLock int64 = 4_736_120_955_817

const (
	databaseWait     = 2 * time.Minute
	connectAttempt   = 2 * time.Second
	writerWait       = 20 * time.Second
	writerRetryFirst = 50 * time.Millisecond
	writerRetryLast  = 500 * time.Millisecond
)

const (
	adminShutdown      = "57P01"
	crashShutdown      = "57P02"
	cannotConnectNow   = "57P03"
	tooManyConnections = "53300"
)

const generationKey = "fidraq.pool.generation"

func Migrate(ctx context.Context, dsn string) (err error) {
	holder, err := connectWhenUp(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, holder.Close(context.Background())) }()
	if _, err := holder.Exec(ctx, "SELECT pg_advisory_lock($1)", migrateLock); err != nil {
		return fmt.Errorf("wait for the migration lock: %w", err)
	}
	return migrateAll(ctx, dsn)
}

func connectWhenUp(ctx context.Context, dsn string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("read the database address: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, databaseWait)
	defer cancel()
	for {
		conn, err := connectOnce(ctx, cfg)
		if err == nil {
			return conn, nil
		}
		log.Ctx(ctx).Warn().Err(err).Msg("waiting for the database to accept connections")
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("the database did not accept connections within %s: %w", databaseWait, err)
		case <-time.After(2 * time.Second):
		}
	}
}

func migrateAll(ctx context.Context, dsn string) error {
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
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("read the database address: %w", err)
	}
	limitConnects(cfg.ConnConfig)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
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
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("read the database address: %w", err)
	}
	conn, err := connectOnce(ctx, cfg)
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

func migrateArea(ctx context.Context, dsn string, a area) (err error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("read the database address: %w", err)
	}
	cfg.RuntimeParams["search_path"] = a.schema
	conn, err := connectOnce(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close(context.Background())) }()

	schema := pgx.Identifier{a.schema}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+schema+"; CREATE TABLE IF NOT EXISTS "+schema+".schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)"); err != nil {
		return fmt.Errorf("create the schema: %w", err)
	}
	files, err := upFiles(a.migrations)
	if err != nil {
		return err
	}
	var current int64
	var dirty bool
	err = conn.QueryRow(ctx, "SELECT version, dirty FROM "+schema+".schema_migrations ORDER BY version DESC LIMIT 1").Scan(&current, &dirty)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read the migration version: %w", err)
	}
	if dirty {
		return fmt.Errorf("migration %d was left part way by an older migration tool; check the %s schema by hand, then set dirty to false in its schema_migrations table", current, a.schema)
	}
	if latest := files[len(files)-1].version; current > latest {
		log.Info().Str("schema", a.schema).Int64("database", current).Int64("build", latest).Msg("the database is newer than this build, so it is left as it is")
		return nil
	}
	for _, f := range files {
		if f.version <= current {
			continue
		}
		if err := apply(ctx, conn, schema, f); err != nil {
			return fmt.Errorf("apply %s: %w", f.name, err)
		}
		log.Info().Str("schema", a.schema).Str("migration", f.name).Msg("applied a migration")
	}
	return nil
}

type migration struct {
	version int64
	name    string
	body    string
}

func upFiles(files fs.FS) ([]migration, error) {
	names, err := fs.Glob(files, "migrations/*.up.sql")
	if err != nil {
		return nil, fmt.Errorf("list the migrations: %w", err)
	}
	if len(names) == 0 {
		return nil, errors.New("this build has no migrations")
	}
	out := make([]migration, 0, len(names))
	for _, name := range names {
		base := path.Base(name)
		number, _, ok := strings.Cut(base, "_")
		version, err := strconv.ParseInt(number, 10, 64)
		if !ok || err != nil || version < 1 {
			return nil, fmt.Errorf("the migration %s must start with its version number, like 00002_add_refunds.up.sql", base)
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", base, err)
		}
		out = append(out, migration{version: version, name: base, body: string(body)})
	}
	slices.SortFunc(out, func(a, b migration) int { return cmp.Compare(a.version, b.version) })
	for i := 1; i < len(out); i++ {
		if out[i].version == out[i-1].version {
			return nil, fmt.Errorf("two migrations have version %d: %s and %s", out[i].version, out[i-1].name, out[i].name)
		}
	}
	return out, nil
}

func apply(ctx context.Context, conn *pgx.Conn, schema string, m migration) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, m.body); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM "+schema+".schema_migrations"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO "+schema+".schema_migrations (version, dirty) VALUES ($1, false)", m.version); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
