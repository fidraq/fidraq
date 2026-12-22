package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClientIP(t *testing.T) {
	proxy := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}

	tests := []struct {
		name         string
		trusted      []netip.Prefix
		remoteAddr   string
		forwardedFor []string
		wantRemoteIP string
	}{
		{"no proxies trusted, spoofed header ignored", nil, "203.0.113.7:5000", []string{"212.26.0.1"}, "203.0.113.7"},
		{"untrusted sender, spoofed header ignored", proxy, "203.0.113.7:5000", []string{"212.26.0.1"}, "203.0.113.7"},
		{"trusted proxy, client from header", proxy, "10.0.0.2:5000", []string{"212.26.0.1"}, "212.26.0.1"},
		{"trusted proxy, client's own fake entry ignored", proxy, "10.0.0.2:5000", []string{"1.1.1.1, 212.26.0.1"}, "212.26.0.1"},
		{"two trusted hops", proxy, "10.0.0.2:5000", []string{"212.26.0.1, 10.0.0.9"}, "212.26.0.1"},
		{"header split over lines", proxy, "10.0.0.2:5000", []string{"1.1.1.1", "212.26.0.1"}, "212.26.0.1"},
		{"garbage entry stops the walk", proxy, "10.0.0.2:5000", []string{"212.26.0.1, nonsense"}, "10.0.0.2"},
		{"trusted proxy, no header", proxy, "10.0.0.2:5000", nil, "10.0.0.2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			var fromContext netip.Addr
			handler := ClientIP(tt.trusted)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.RemoteAddr
				ip, ok := ClientIPFrom(r.Context())
				require.True(t, ok)
				fromContext = ip
			}))

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remoteAddr
			for _, value := range tt.forwardedFor {
				req.Header.Add("X-Forwarded-For", value)
			}
			handler.ServeHTTP(httptest.NewRecorder(), req)

			require.Equal(t, tt.wantRemoteIP, got)
			require.Equal(t, netip.MustParseAddr(tt.wantRemoteIP), fromContext, "handlers read the same IP, typed, from the context")
		})
	}
}

func TestAnUnreadableAddressGivesNoClientIP(t *testing.T) {
	var ok bool
	handler := ClientIP(nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, ok = ClientIPFrom(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "not an address"

	handler.ServeHTTP(httptest.NewRecorder(), req)

	require.False(t, ok, "no IP is better than a wrong one: callers refuse instead of guessing")
}
