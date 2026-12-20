package publichttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOnlyPublicAddressesAreReached(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "::1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::ffff:127.0.0.1", "fd00::1", "fe80::1", "224.0.0.1", "198.18.0.1", "64:ff9b::a00:1", "2002:a00:1::1"} {
		require.False(t, Public(netip.MustParseAddr(a)), a)
	}
	for _, a := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111", "64:ff9b::101:101", "2002:808:808::1"} {
		require.True(t, Public(netip.MustParseAddr(a)), a)
	}
}

func TestTheClientRefusesALocalServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	t.Cleanup(srv.Close)
	res, err := Client(2 * time.Second).Get(srv.URL)
	if res != nil {
		require.NoError(t, res.Body.Close())
	}
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrNotPublic), "a webhook can never reach Fidraq's own machines: %v", err)
}

func TestTheClientDoesNotFollowRedirects(t *testing.T) {
	c := Client(time.Second)
	require.NotNil(t, c.CheckRedirect)
	require.ErrorIs(t, c.CheckRedirect(nil, nil), http.ErrUseLastResponse, "a redirect could point at a private address the first check never saw")
}
