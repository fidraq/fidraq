package testutil

import (
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/stretchr/testify/require"
)

type WriterState int

const (
	WriterServing WriterState = iota
	WriterShuttingDown
	WriterGone
	WriterSilent
)

const (
	unlimited    = -1
	shuttingDown = "57P03"
)

type MovingWriter struct {
	postgres string
	listener net.Listener
	mu       sync.Mutex
	state    WriterState
	open     map[net.Conn]struct{}
	logins   int
	turned   int
	left     int
	frozen   int
	refusal  string
	stopped  chan struct{}
	work     sync.WaitGroup
}

func StartMovingWriter(t *testing.T, dsn string) (*MovingWriter, string) {
	t.Helper()
	address, err := url.Parse(dsn)
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	w := &MovingWriter{postgres: address.Host, listener: listener, open: map[net.Conn]struct{}{}, left: unlimited, refusal: shuttingDown, stopped: make(chan struct{})}
	w.work.Go(w.accept)
	t.Cleanup(func() {
		require.NoError(t, listener.Close())
		close(w.stopped)
		w.dropOpen()
		w.work.Wait()
	})
	address.Host = listener.Addr().String()
	return w, address.String()
}

func (w *MovingWriter) accept() {
	for {
		client, err := w.listener.Accept()
		if err != nil {
			return
		}
		w.mu.Lock()
		state := w.state
		refusal := w.refusal
		login := 0
		switch state {
		case WriterServing:
			w.open[client] = struct{}{}
			w.logins++
			login = w.logins
			if w.left != unlimited {
				w.left--
				if w.left == 0 {
					w.left = unlimited
					w.state = WriterSilent
				}
			}
		case WriterSilent:
			w.open[client] = struct{}{}
			w.turned++
		default:
			w.turned++
		}
		w.mu.Unlock()
		switch state {
		case WriterServing:
			w.work.Go(func() { w.serve(client, login) })
		case WriterShuttingDown:
			w.work.Go(func() { refuse(client, refusal) })
		case WriterGone:
			_ = client.Close()
		case WriterSilent:
		}
	}
}

func (w *MovingWriter) serve(client net.Conn, login int) {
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
	go func() { w.carry(server, client, login); done <- struct{}{} }()
	go func() { w.carry(client, server, login); done <- struct{}{} }()
	<-done
	_ = client.Close()
	_ = server.Close()
	<-done
}

func (w *MovingWriter) carry(to, from net.Conn, login int) {
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		if n > 0 {
			if w.isFrozen(login) {
				<-w.stopped
				return
			}
			if _, err := to.Write(buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (w *MovingWriter) isFrozen(login int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return login <= w.frozen
}

func (w *MovingWriter) FreezeOpen() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.frozen = w.logins
}

func (w *MovingWriter) RefuseLoginsWith(code string) {
	w.mu.Lock()
	w.state = WriterShuttingDown
	w.left = unlimited
	w.refusal = code
	w.mu.Unlock()
	w.dropOpen()
}

func (w *MovingWriter) ServeLoginsThenGoSilent(logins int) {
	w.mu.Lock()
	w.state = WriterServing
	w.left = logins
	w.mu.Unlock()
	w.dropOpen()
}

func refuse(client net.Conn, code string) {
	defer func() { _ = client.Close() }()
	backend := pgproto3.NewBackend(client, client)
	if _, err := backend.ReceiveStartupMessage(); err != nil {
		return
	}
	backend.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: code, Message: "the database refused the login with " + code})
	_ = backend.Flush()
}

func (w *MovingWriter) forget(conn net.Conn) {
	_ = conn.Close()
	w.mu.Lock()
	delete(w.open, conn)
	w.mu.Unlock()
}

func (w *MovingWriter) dropOpen() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for conn := range w.open {
		_ = conn.Close()
	}
}

func (w *MovingWriter) LoginsServed() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.logins
}

func (w *MovingWriter) WaitForTurnedAway(t *testing.T, more int) {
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

func (w *MovingWriter) Become(state WriterState) {
	w.mu.Lock()
	w.state = state
	w.left = unlimited
	w.refusal = shuttingDown
	w.mu.Unlock()
	if state != WriterServing {
		w.dropOpen()
	}
}
