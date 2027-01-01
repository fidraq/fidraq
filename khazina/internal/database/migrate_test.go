package database_test

import (
	"context"
	"io/fs"
	"regexp"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/database"
	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	paymentsstore "github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
)

func TestManyServersStartingAtOnceOnAnEmptyDatabaseAllComeUp(t *testing.T) {
	for range 5 {
		dsn := testutil.EmptyDB(t)
		const servers = 8
		var wg sync.WaitGroup
		errs := make([]error, servers)
		start := make(chan struct{})
		for i := range servers {
			wg.Go(func() {
				<-start
				errs[i] = database.Migrate(context.Background(), dsn)
			})
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			require.NoError(t, err, "server %d", i)
		}
	}
}

func TestAServerWhoseDatabaseNeverComesUpStopsWithAPlainReason(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := database.Migrate(ctx, "postgres://fidraq:fidraq@127.0.0.1:1/fidraq?sslmode=disable")
	require.ErrorContains(t, err, "the database did not accept connections")
}

func TestAServerWhoseFirstTryHangsConnectsOnceTheDatabaseAnswers(t *testing.T) {
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	writer.Become(testutil.WriterSilent)
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- database.Migrate(context.Background(), dsn) }()
	writer.WaitForTurnedAway(t, 1)
	writer.Become(testutil.WriterServing)
	select {
	case err := <-done:
		require.NoError(t, err)
		require.Less(t, time.Since(start), 15*time.Second)
	case <-time.After(30 * time.Second):
		t.Fatal("the server kept waiting on a connection that never answered")
	}
}

func TestAServerStopsWithAPlainReasonWhenALaterStartupConnectionHangs(t *testing.T) {
	for logins, stopped := range map[int]string{
		1: "migrate identity: connect",
		2: "migrate payments: connect",
		3: "migrate river",
		4: "connect to set the search path",
	} {
		t.Run(stopped, func(t *testing.T) {
			t.Parallel()
			writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
			writer.ServeLoginsThenGoSilent(logins)
			done := make(chan error, 1)
			go func() { done <- database.Migrate(context.Background(), dsn) }()
			select {
			case err := <-done:
				require.ErrorContains(t, err, stopped)
			case <-time.After(30 * time.Second):
				writer.Become(testutil.WriterGone)
				t.Fatal("the server kept waiting on a connection that never answered")
			}
		})
	}
}

var oneTransaction = regexp.MustCompile(`(?im)^\s*(begin|commit|rollback|start\s+transaction|vacuum|create\s+(unique\s+)?index\s+concurrently|drop\s+index\s+concurrently|alter\s+system|reindex\s+.*concurrently)\b`)

func TestEveryMigrationRunsInOneTransactionSoAStoppedOneLeavesNothingBehind(t *testing.T) {
	for _, files := range []fs.FS{identitystore.Migrations, paymentsstore.Migrations} {
		names, err := fs.Glob(files, "migrations/*.sql")
		require.NoError(t, err)
		require.NotEmpty(t, names)
		for _, name := range names {
			body, err := fs.ReadFile(files, name)
			require.NoError(t, err)
			require.NotRegexp(t, oneTransaction, string(body), "%s must run inside one transaction: no BEGIN or COMMIT, nothing CONCURRENTLY, no VACUUM", name)
		}
	}
}

func TestAMigrationThatStopsPartWayLeavesNothingBehindAndRunsAgainLater(t *testing.T) {
	dsn := testutil.EmptyDB(t)
	ctx := context.Background()
	good := fstest.MapFS{"migrations/00001_start.up.sql": {Data: []byte("CREATE TABLE shops (id int PRIMARY KEY);")}}
	require.NoError(t, database.MigrateArea(ctx, dsn, "trial", good))

	broken := fstest.MapFS{
		"migrations/00001_start.up.sql":   good["migrations/00001_start.up.sql"],
		"migrations/00002_refunds.up.sql": {Data: []byte("CREATE TABLE refunds (id int PRIMARY KEY); INSERT INTO shops VALUES (1); SELECT 1/0;")},
	}
	require.Error(t, database.MigrateArea(ctx, dsn, "trial", broken))

	conn, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close(ctx)) }()
	var version int64
	var refunds bool
	var shops int
	require.NoError(t, conn.QueryRow(ctx, "SELECT version FROM trial.schema_migrations").Scan(&version))
	require.NoError(t, conn.QueryRow(ctx, "SELECT to_regclass('trial.refunds') IS NOT NULL").Scan(&refunds))
	require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM trial.shops").Scan(&shops))
	require.Equal(t, int64(1), version, "the version moves only with the file that earned it")
	require.False(t, refunds, "the file and its version are one transaction, so nothing of it is left")
	require.Zero(t, shops)

	fixed := fstest.MapFS{
		"migrations/00001_start.up.sql":   good["migrations/00001_start.up.sql"],
		"migrations/00002_refunds.up.sql": {Data: []byte("CREATE TABLE refunds (id int PRIMARY KEY); INSERT INTO shops VALUES (1);")},
	}
	require.NoError(t, database.MigrateArea(ctx, dsn, "trial", fixed))
	require.NoError(t, database.MigrateArea(ctx, dsn, "trial", fixed), "a second start finds nothing to do")
	require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM trial.shops").Scan(&shops))
	require.Equal(t, 1, shops, "each file runs exactly once")
}

func TestAMigrationLeftDirtyByTheOldToolStopsTheServerWithAPlainReason(t *testing.T) {
	dsn := testutil.EmptyDB(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	_, err = conn.Exec(ctx, "CREATE SCHEMA trial; CREATE TABLE trial.schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL); INSERT INTO trial.schema_migrations VALUES (1, true)")
	require.NoError(t, err)
	require.NoError(t, conn.Close(ctx))
	err = database.MigrateArea(ctx, dsn, "trial", fstest.MapFS{"migrations/00001_start.up.sql": {Data: []byte("SELECT 1;")}})
	require.ErrorContains(t, err, "check the trial schema by hand")
}

func TestAnOlderServerStartsOnADatabaseANewerOneMigrated(t *testing.T) {
	dsn := testutil.EmptyDB(t)
	require.NoError(t, database.Migrate(context.Background(), dsn))
	conn, err := pgx.Connect(context.Background(), dsn)
	require.NoError(t, err)
	for _, schema := range []string{identitystore.Schema, paymentsstore.Schema} {
		_, err = conn.Exec(context.Background(), "UPDATE "+pgx.Identifier{schema}.Sanitize()+".schema_migrations SET version = 99999")
		require.NoError(t, err)
	}
	_, err = conn.Exec(context.Background(), "INSERT INTO river.river_migration (line, version) VALUES ('main', 999)")
	require.NoError(t, err)
	require.NoError(t, conn.Close(context.Background()))

	require.NoError(t, database.Migrate(context.Background(), dsn), "a rollback or an old pod restarting mid-rollout keeps working")
}
