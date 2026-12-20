package gatewayapi

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/middleware"
)

type counting struct {
	mu       sync.Mutex
	received int
}

func (c *counting) Receive(context.Context, payments.ReceiveNotificationRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.received++
	return nil
}

func serve(t *testing.T, limits Limits) (*httptest.Server, *counting) {
	t.Helper()
	s := &counting{}
	h, err := New(func(next connect.ServerFunc) connect.ServerFunc { return next }, s, limits)
	require.NoError(t, err)
	srv := httptest.NewServer(middleware.ClientIP(nil)(h))
	t.Cleanup(srv.Close)
	return srv, s
}

func post(t *testing.T, srv *httptest.Server, gatewayID string, body []byte) int {
	t.Helper()
	id, err := publicid.Decode(publicid.Gateway, gatewayID)
	require.NoError(t, err)
	res, err := http.Post(srv.URL+payments.NotificationPath(id), "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	return res.StatusCode
}

func TestOneBusyGatewayNeverUsesUpAnothersNotifications(t *testing.T) {
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	srv, s := serve(t, newLimits(100, 2, func() time.Time { return at }))
	busy, quiet := publicid.Encode(publicid.Gateway, uuid.New()), publicid.Encode(publicid.Gateway, uuid.New())

	require.Equal(t, http.StatusOK, post(t, srv, busy, []byte(`{}`)))
	require.Equal(t, http.StatusOK, post(t, srv, busy, []byte(`{}`)))
	require.Equal(t, http.StatusTooManyRequests, post(t, srv, busy, []byte(`{}`)))
	require.Equal(t, http.StatusOK, post(t, srv, quiet, []byte(`{}`)), "the same sender still reaches another gateway")
	require.Equal(t, 3, s.received)
}

func TestTheSenderCapComesBeforeAnyWork(t *testing.T) {
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	srv, s := serve(t, newLimits(2, 100, func() time.Time { return at }))
	for range 2 {
		require.Equal(t, http.StatusOK, post(t, srv, publicid.Encode(publicid.Gateway, uuid.New()), []byte(`{}`)))
	}
	require.Equal(t, http.StatusTooManyRequests, post(t, srv, publicid.Encode(publicid.Gateway, uuid.New()), []byte(`{}`)))
	require.Equal(t, 2, s.received)
}

func TestABodyOverTheCapIsRefusedUnread(t *testing.T) {
	srv, s := serve(t, NewLimits(time.Now))
	id := publicid.Encode(publicid.Gateway, uuid.New())
	big := []byte(`{"pad":"` + strings.Repeat("x", payments.MaxNotificationBody) + `"}`)
	require.NotEqual(t, http.StatusOK, post(t, srv, id, big))
	require.Equal(t, 0, s.received)
	require.Equal(t, http.StatusOK, post(t, srv, id, []byte(`{"order":{"id":"x"}}`)))
}
