package database_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
)

func pay(ctx context.Context, db interface {
	Begin(context.Context) (pgx.Tx, error)
}) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var one int
	if err := tx.QueryRow(ctx, "SELECT 1").Scan(&one); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const longerThanAnyTest = time.Hour

func TestRequestsThatArriveWhileTheDatabaseWriterMovesWaitForTheNewOne(t *testing.T) {
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	pool, err := database.NewPoolWaiting(context.Background(), dsn, longerThanAnyTest)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pay(context.Background(), pool))
	loginsBeforeTheMove := writer.LoginsServed()

	const requests = 12
	var answered, failed atomic.Int32
	var wg sync.WaitGroup
	arrive := func(n int) {
		for range n {
			wg.Go(func() {
				if err := pay(context.Background(), pool); err != nil {
					failed.Add(1)
					t.Logf("a request failed: %v", err)
				}
				answered.Add(1)
			})
		}
	}
	waiting := func(n int32) {
		require.Eventually(t, func() bool { return pool.Stat().ConstructingConns() == n }, time.Minute, time.Millisecond)
		writer.WaitForTurnedAway(t, 2)
	}

	writer.Become(testutil.WriterShuttingDown)
	arrive(requests / 2)
	waiting(requests / 2)
	writer.Become(testutil.WriterGone)
	arrive(requests / 2)
	waiting(requests)
	require.Zero(t, answered.Load(), "a request was answered while no writer existed")

	writer.Become(testutil.WriterServing)
	wg.Wait()
	require.Zero(t, failed.Load(), "a request that arrived after the writer left failed instead of waiting for the new one")
	require.LessOrEqual(t, writer.LoginsServed()-loginsBeforeTheMove, requests+requests/2, "the new writer got close to two logins for every waiting request; the waiting requests must share one check that it is back")
}

func TestARequestWhoseTryHangsConnectsOnceTheWriterAnswers(t *testing.T) {
	t.Parallel()
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	var logs syncBuffer
	logged := zerolog.New(&logs).WithContext(context.Background())
	pool, err := database.NewPoolWaiting(logged, dsn, 30*time.Second)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	writer.Become(testutil.WriterSilent)
	done := make(chan error, 1)
	go func() { done <- pay(logged, pool) }()
	writer.WaitForTurnedAway(t, 1)
	writer.Become(testutil.WriterServing)

	require.NoError(t, <-done, "the request spent its whole wait on one try that never answered instead of trying again")
	require.Equal(t, 1, strings.Count(logs.String(), "the database accepts connections again"))
	require.NotContains(t, logs.String(), `"alert":"database_away"`)
}

func TestAConnectionThatHangsRightAfterTheWriterAnsweredFailsItsRequestAndLeavesThePool(t *testing.T) {
	t.Parallel()
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	pool, err := database.NewPoolWaiting(context.Background(), dsn, longerThanAnyTest)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	writer.ServeLoginsThenGoSilent(1)
	done := make(chan error, 1)
	go func() { done <- pay(context.Background(), pool) }()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NotErrorIs(t, err, database.ErrDatabaseAway)
		require.True(t, database.Away(err), "a connection that never answered is the database being away, not the caller running out of time")
	case <-time.After(30 * time.Second):
		t.Fatal("the request kept waiting on a connection that never answered")
	}
	require.Equal(t, 1, writer.LoginsServed(), "the check that the writer answers must be the only login served, so the connection after it is the one that hung")
	require.Zero(t, pool.Stat().ConstructingConns(), "the connection that never answered still holds a place in the pool")

	writer.Become(testutil.WriterServing)
	require.NoError(t, pay(context.Background(), pool))
}

func TestPooledConnectionsThatStopAnsweringAreAllDroppedAfterOneOfThemFailsItsPing(t *testing.T) {
	t.Parallel()
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	pool, err := database.NewPoolWaiting(context.Background(), dsn, longerThanAnyTest)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	const pooled = 12
	held := make([]*pgxpool.Conn, pooled)
	for i := range held {
		held[i], err = pool.Acquire(context.Background())
		require.NoError(t, err)
	}
	for _, conn := range held {
		conn.Release()
	}
	require.EqualValues(t, pooled, pool.Stat().IdleConns())

	writer.FreezeOpen()
	done := make(chan error, 1)
	go func() { done <- pay(context.Background(), pool) }()
	select {
	case err := <-done:
		writer.Become(testutil.WriterGone)
		require.NoError(t, err)
	case <-time.After(pooled * time.Second):
		writer.Become(testutil.WriterGone)
		t.Fatal("the request waited on one pooled connection after another instead of dropping them all once one never answered")
	}
}

func TestADatabaseThatStaysAwayFailsRequestsWithAPlainReasonAfterTheWait(t *testing.T) {
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	writer.Become(testutil.WriterGone)
	pool, err := database.NewPoolWaiting(context.Background(), dsn, 400*time.Millisecond)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	err = pay(context.Background(), pool)
	require.ErrorIs(t, err, database.ErrDatabaseAway)
	require.True(t, database.Away(err))
	require.ErrorContains(t, err, "the database has not accepted connections for 400ms")
	require.NotErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, context.Canceled)
}

func TestARequestWhoseCallerGaveUpStopsWaitingForTheWriter(t *testing.T) {
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	writer.Become(testutil.WriterGone)
	pool, err := database.NewPoolWaiting(context.Background(), dsn, longerThanAnyTest)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err = pay(ctx, pool)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, database.Away(err), "the caller's own time limit is not the database being away")
}

func TestADatabaseThatRefusesTheLoginFailsAtOnceInsteadOfWaiting(t *testing.T) {
	noSuchDatabase, err := url.Parse(testutil.EmptyDB(t))
	require.NoError(t, err)
	noSuchDatabase.Path = "/no_such_database"
	wrongPassword, err := url.Parse(testutil.EmptyDB(t))
	require.NoError(t, err)
	wrongPassword.User = url.UserPassword(wrongPassword.User.Username(), "not-the-password")

	for code, address := range map[string]*url.URL{"3D000": noSuchDatabase, "28P01": wrongPassword} {
		pool, err := database.NewPoolWaiting(context.Background(), address.String(), longerThanAnyTest)
		require.NoError(t, err)
		t.Cleanup(pool.Close)

		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err = pay(ctx, pool)
		var refused *pgconn.PgError
		require.True(t, errors.As(err, &refused), "%v", err)
		require.Equal(t, code, refused.Code)
		require.False(t, database.Away(err), "a login Postgres refuses is a wrong setting, not the database being away")
	}
}

func TestClosingThePoolStopsRequestsThatWaitForTheWriter(t *testing.T) {
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	writer.Become(testutil.WriterGone)
	pool, err := database.NewPoolWaiting(context.Background(), dsn, longerThanAnyTest)
	require.NoError(t, err)

	failed := make(chan error, 1)
	go func() { failed <- pay(context.Background(), pool) }()
	writer.WaitForTurnedAway(t, 2)
	require.Empty(t, failed, "the request failed instead of waiting for the writer")

	pool.Close()
	err = <-failed
	require.ErrorContains(t, err, "the database pool closed while a request waited for the database")
	require.NotErrorIs(t, err, context.Canceled)
}

func TestADatabaseThatStaysAwayAlertsOnceUntilItIsBackNotOncePerRequest(t *testing.T) {
	t.Parallel()
	writer, dsn := testutil.StartMovingWriter(t, testutil.EmptyDB(t))
	var logs syncBuffer
	pool, err := database.NewPoolWaiting(zerolog.New(&logs).WithContext(context.Background()), dsn, 2*time.Second)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()
	alerts := func() int { return strings.Count(logs.String(), `"alert":"database_away"`) }

	writer.Become(testutil.WriterGone)
	for range 2 {
		require.ErrorIs(t, pay(ctx, pool), database.ErrDatabaseAway)
	}
	require.Equal(t, 1, alerts(), "two requests met one outage")

	writer.Become(testutil.WriterServing)
	require.NoError(t, pay(ctx, pool))
	writer.Become(testutil.WriterGone)
	require.ErrorIs(t, pay(ctx, pool), database.ErrDatabaseAway)
	require.Equal(t, 2, alerts(), "a second outage after the database came back alerts again")
}

type syncBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}
