package testutil

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/database"
)

const baseDSN = "postgres://test_user:test_password@127.0.0.1:5433/test_khazina?sslmode=disable"

const (
	buildLock     int64 = 917431742001
	templateLocks int32 = 9174317
	processLocks  int32 = 9174318
)

var (
	templateName = regexp.MustCompile(`^template_([0-9a-f]{8})[0-9a-f]{8}$`)
	databaseName = regexp.MustCompile(`^test_([0-9a-f]{8})_[0-9a-f]{32}$`)
)

type TestDB struct {
	Pool *pgxpool.Pool
	Name string
}

type process struct {
	template string
	owner    string
	holder   *pgx.Conn
}

var (
	setupOnce sync.Once
	current   process
	setupErr  error
)

func SetupIsolatedDB(t *testing.T) TestDB {
	t.Helper()
	name, dsn := isolatedDatabase(t)
	pool, err := database.NewPool(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return TestDB{Pool: pool, Name: name}
}

func SetupIsolatedDBBehindMovingWriter(t *testing.T, wait time.Duration) (TestDB, *MovingWriter) {
	t.Helper()
	name, dsn := isolatedDatabase(t)
	writer, dsn := StartMovingWriter(t, dsn)
	pool, err := database.NewPoolWaiting(context.Background(), dsn, wait)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return TestDB{Pool: pool, Name: name}, writer
}

func isolatedDatabase(t *testing.T) (string, string) {
	t.Helper()
	ctx := context.Background()

	setupOnce.Do(func() { current, setupErr = prepare(ctx) })
	require.NoError(t, setupErr)

	admin, err := pgx.Connect(ctx, baseDSN)
	require.NoError(t, err)
	defer func() { require.NoError(t, admin.Close(ctx)) }()

	name := "test_" + current.owner + "_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE "+pgx.Identifier{current.template}.Sanitize())
	require.NoError(t, err)
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), baseDSN)
		require.NoError(t, err)
		_, err = conn.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		require.NoError(t, err)
		require.NoError(t, conn.Close(context.Background()))
	})

	dsn, err := replaceDatabase(baseDSN, name)
	require.NoError(t, err)
	return name, dsn
}

func prepare(ctx context.Context) (process, error) {
	sum, err := database.Fingerprint()
	if err != nil {
		return process{}, err
	}
	p := process{template: "template_" + sum[:16]}
	ownerKey, err := randomKey()
	if err != nil {
		return process{}, err
	}
	p.owner = fmt.Sprintf("%08x", uint32(ownerKey))

	p.holder, err = pgx.Connect(ctx, baseDSN)
	if err != nil {
		return process{}, fmt.Errorf("connect to the test database server: %w", err)
	}
	templateKey, err := keyOf(sum[:8])
	if err != nil {
		return process{}, err
	}
	if _, err := p.holder.Exec(ctx, "SELECT pg_advisory_lock_shared($1, $2)", templateLocks, templateKey); err != nil {
		return process{}, fmt.Errorf("hold the template: %w", err)
	}
	if _, err := p.holder.Exec(ctx, "SELECT pg_advisory_lock($1, $2)", processLocks, ownerKey); err != nil {
		return process{}, fmt.Errorf("hold this run's databases: %w", err)
	}
	if err := ensureTemplate(ctx, p.template); err != nil {
		return process{}, err
	}
	return p, nil
}

func ensureTemplate(ctx context.Context, name string) (err error) {
	admin, err := pgx.Connect(ctx, baseDSN)
	if err != nil {
		return fmt.Errorf("connect to the test database server: %w", err)
	}
	defer func() { err = errors.Join(err, admin.Close(context.Background())) }()

	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock($1)", buildLock); err != nil {
		return fmt.Errorf("wait for the template lock: %w", err)
	}
	if err := sweep(ctx, admin, name); err != nil {
		return err
	}

	var ready bool
	err = admin.QueryRow(ctx, "SELECT datistemplate FROM pg_database WHERE datname = $1", name).Scan(&ready)
	if err == nil && ready {
		return nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("look for the template: %w", err)
	}

	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quoted+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("drop a half-built template: %w", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quoted); err != nil {
		return fmt.Errorf("create the template: %w", err)
	}
	dsn, err := replaceDatabase(baseDSN, name)
	if err != nil {
		return err
	}
	if err := database.Migrate(ctx, dsn); err != nil {
		return fmt.Errorf("migrate the template: %w", err)
	}
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+quoted+" WITH IS_TEMPLATE true"); err != nil {
		return fmt.Errorf("mark the template ready: %w", err)
	}
	return nil
}

func sweep(ctx context.Context, admin *pgx.Conn, keep string) error {
	rows, err := admin.Query(ctx, `SELECT datname FROM pg_database WHERE datname LIKE 'template\_%' OR datname LIKE 'test\_%'`)
	if err != nil {
		return fmt.Errorf("list leftover test databases: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("list leftover test databases: %w", err)
	}
	for _, name := range names {
		if name == keep {
			continue
		}
		if m := templateName.FindStringSubmatch(name); m != nil {
			if err := dropUnheld(ctx, admin, name, templateLocks, m[1], true); err != nil {
				return err
			}
		}
		if m := databaseName.FindStringSubmatch(name); m != nil {
			if err := dropUnheld(ctx, admin, name, processLocks, m[1], false); err != nil {
				return err
			}
		}
	}
	return nil
}

func dropUnheld(ctx context.Context, admin *pgx.Conn, name string, space int32, hexKey string, template bool) error {
	key, err := keyOf(hexKey)
	if err != nil {
		return err
	}
	var free bool
	if err := admin.QueryRow(ctx, "SELECT pg_try_advisory_lock($1, $2)", space, key).Scan(&free); err != nil {
		return fmt.Errorf("check whether %s is in use: %w", name, err)
	}
	if !free {
		return nil
	}
	quoted := pgx.Identifier{name}.Sanitize()
	if template {
		if _, err := admin.Exec(ctx, "ALTER DATABASE "+quoted+" WITH IS_TEMPLATE false"); err != nil {
			return fmt.Errorf("unmark the old template %s: %w", name, err)
		}
	}
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quoted+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("drop the leftover database %s: %w", name, err)
	}
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_unlock($1, $2)", space, key); err != nil {
		return fmt.Errorf("release %s: %w", name, err)
	}
	return nil
}

func keyOf(hexKey string) (int32, error) {
	v, err := strconv.ParseUint(hexKey, 16, 32)
	if err != nil {
		return 0, fmt.Errorf("read the lock key %q: %w", hexKey, err)
	}
	return int32(uint32(v)), nil
}

func randomKey() (int32, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, fmt.Errorf("pick a lock key: %w", err)
	}
	return int32(binary.BigEndian.Uint32(b[:])), nil
}

func replaceDatabase(dsn, name string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("read the test database address: %w", err)
	}
	u.Path = "/" + name
	return u.String(), nil
}

func EmptyDB(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, baseDSN)
	require.NoError(t, err)
	defer func() { require.NoError(t, admin.Close(ctx)) }()
	name := "empty_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
	require.NoError(t, err)
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), baseDSN)
		require.NoError(t, err)
		_, err = conn.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		require.NoError(t, err)
		require.NoError(t, conn.Close(context.Background()))
	})
	dsn, err := replaceDatabase(baseDSN, name)
	require.NoError(t, err)
	return dsn
}
