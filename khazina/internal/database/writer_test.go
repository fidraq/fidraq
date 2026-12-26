package database_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
)

type writerState int

const (
	writerServing writerState = iota
	writerShuttingDown
	writerGone
)

type movingWriter struct {
	postgres string
	listener net.Listener
	mu       sync.Mutex
	state    writerState
	open     map[net.Conn]struct{}
	logins   int
	turned   int
	work     sync.WaitGroup
}

func startMovingWriter(t *testing.T, dsn string) (*movingWriter, string) {
	t.Helper()
	address, err := url.Parse(dsn)
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	w := &movingWriter{postgres: address.Host, listener: listener, open: map[net.Conn]struct{}{}}
	w.work.Go(w.accept)
	t.Cleanup(func() {
		require.NoError(t, listener.Close())
		w.dropOpen()
		w.work.Wait()
	})
	address.Host = listener.Addr().String()
	return w, address.String()
}

func (w *movingWriter) accept() {
	for {
		client, err := w.listener.Accept()
		if err != nil {
			return
		}
		w.mu.Lock()
		state := w.state
		if state == writerServing {
			w.open[client] = struct{}{}
			w.logins++
		} else {
			w.turned++
		}
		w.mu.Unlock()
		switch state {
		case writerServing:
			w.work.Go(func() { w.serve(client) })
		case writerShuttingDown:
			w.work.Go(func() { w.refuse(client) })
		case writerGone:
			_ = client.Close()
		}
	}
}

func (w *movingWriter) serve(client net.Conn) {
	defer w.forget(client)
	server, err := net.Dial("tcp", w.postgres)
	if err != nil {
		return
	}
	w.mu.Lock()
	w.open[server] = struct{}{}
	w.mu.Unlock()
	defer w.forget(server)
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(server, client); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, server); done <- struct{}{} }()
	<-done
	_ = client.Close()
	_ = server.Close()
	<-done
}

func (w *movingWriter) refuse(client net.Conn) {
	defer func() { _ = client.Close() }()
	backend := pgproto3.NewBackend(client, client)
	if _, err := backend.ReceiveStartupMessage(); err != nil {
		return
	}
	backend.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: "57P03", Message: "the database system is shutting down"})
	_ = backend.Flush()
}

func (w *movingWriter) forget(conn net.Conn) {
	_ = conn.Close()
	w.mu.Lock()
	delete(w.open, conn)
	w.mu.Unlock()
}

func (w *movingWriter) dropOpen() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for conn := range w.open {
		_ = conn.Close()
	}
}

func (w *movingWriter) loginsServed() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.logins
}

func (w *movingWriter) waitForTurnedAway(t *testing.T, more int) {
	t.Helper()
	w.mu.Lock()
	target := w.turned + more
	w.mu.Unlock()
	require.Eventually(t, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.turned >= target
	}, time.Minute, time.Millisecond)
}

func (w *movingWriter) become(state writerState) {
	w.mu.Lock()
	w.state = state
	w.mu.Unlock()
	if state != writerServing {
		w.dropOpen()
	}
}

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
	writer, dsn := startMovingWriter(t, testutil.EmptyDB(t))
	pool, err := database.NewPoolWaiting(context.Background(), dsn, longerThanAnyTest)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pay(context.Background(), pool))
	loginsBeforeTheMove := writer.loginsServed()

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
		writer.waitForTurnedAway(t, 2)
	}

	writer.become(writerShuttingDown)
	arrive(requests / 2)
	waiting(requests / 2)
	writer.become(writerGone)
	arrive(requests / 2)
	waiting(requests)
	require.Zero(t, answered.Load(), "a request was answered while no writer existed")

	writer.become(writerServing)
	wg.Wait()
	require.Zero(t, failed.Load(), "a request that arrived after the writer left failed instead of waiting for the new one")
	require.LessOrEqual(t, writer.loginsServed()-loginsBeforeTheMove, requests+requests/2, "the new writer got close to two logins for every waiting request; the waiting requests must share one check that it is back")
}

func TestADatabaseThatStaysAwayFailsRequestsWithAPlainReasonAfterTheWait(t *testing.T) {
	writer, dsn := startMovingWriter(t, testutil.EmptyDB(t))
	writer.become(writerGone)
	pool, err := database.NewPoolWaiting(context.Background(), dsn, 400*time.Millisecond)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	err = pay(context.Background(), pool)
	require.ErrorIs(t, err, database.ErrDatabaseAway)
	require.ErrorContains(t, err, "the database has not accepted connections for 400ms")
	require.NotErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, context.Canceled)
}

func TestARequestWhoseCallerGaveUpStopsWaitingForTheWriter(t *testing.T) {
	writer, dsn := startMovingWriter(t, testutil.EmptyDB(t))
	writer.become(writerGone)
	pool, err := database.NewPoolWaiting(context.Background(), dsn, longerThanAnyTest)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, pay(ctx, pool), context.DeadlineExceeded)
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
	}
}

func TestClosingThePoolStopsRequestsThatWaitForTheWriter(t *testing.T) {
	writer, dsn := startMovingWriter(t, testutil.EmptyDB(t))
	writer.become(writerGone)
	pool, err := database.NewPoolWaiting(context.Background(), dsn, longerThanAnyTest)
	require.NoError(t, err)

	failed := make(chan error, 1)
	go func() { failed <- pay(context.Background(), pool) }()
	writer.waitForTurnedAway(t, 2)
	require.Empty(t, failed, "the request failed instead of waiting for the writer")

	pool.Close()
	err = <-failed
	require.ErrorContains(t, err, "the database pool closed while a request waited for the database")
	require.NotErrorIs(t, err, context.Canceled)
}
