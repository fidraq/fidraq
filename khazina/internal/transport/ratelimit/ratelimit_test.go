package ratelimit

import (
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func TestEachKeyGetsItsOwnAllowance(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	l := New(3, 100, c.now)

	for range 3 {
		require.True(t, l.Allow("1.2.3.4"))
	}
	require.False(t, l.Allow("1.2.3.4"))
	require.True(t, l.Allow("5.6.7.8"))

	c.at = c.at.Add(20 * time.Second)
	require.True(t, l.Allow("1.2.3.4"))
	require.False(t, l.Allow("1.2.3.4"))
}

func TestIdleKeysAreForgottenOnlyOnceTheyAreFullAgain(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	l := New(2, 100, c.now)
	require.True(t, l.Allow("a"))
	require.True(t, l.Allow("a"))

	c.at = c.at.Add(59 * time.Second)
	require.True(t, l.Allow("b"))
	require.Equal(t, 2, l.size())

	c.at = c.at.Add(2 * time.Second)
	require.True(t, l.Allow("b"))
	require.Equal(t, 1, l.size())
	require.True(t, l.Allow("a"))
	require.True(t, l.Allow("a"))
	require.False(t, l.Allow("a"))
}

func TestARefusedCallSpendsNoOtherAllowance(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	byIP, bySession := New(3, 100, c.now), New(1, 100, c.now)

	require.True(t, Allow(Check{byIP, "ip"}, Check{bySession, "s1"}))
	for range 5 {
		require.False(t, Allow(Check{byIP, "ip"}, Check{bySession, "s1"}))
	}

	require.True(t, Allow(Check{byIP, "ip"}, Check{bySession, "s2"}))
	require.True(t, Allow(Check{byIP, "ip"}, Check{bySession, "s3"}))
	require.False(t, Allow(Check{byIP, "ip"}, Check{bySession, "s4"}))
	require.True(t, Allow(Check{bySession, "s4"}))
}

func TestIPv6AddressesShareTheirNetwork(t *testing.T) {
	require.Equal(t, "2001:db8:1:2::/64", IPKey(netip.MustParseAddr("2001:db8:1:2:aaaa::1")))
	require.Equal(t, IPKey(netip.MustParseAddr("2001:db8:1:2::1")), IPKey(netip.MustParseAddr("2001:db8:1:2:ffff:ffff:ffff:ffff")))
	require.NotEqual(t, IPKey(netip.MustParseAddr("2001:db8:1:2::1")), IPKey(netip.MustParseAddr("2001:db8:1:3::1")))
	require.Equal(t, "212.26.0.1", IPKey(netip.MustParseAddr("212.26.0.1")))
	require.Equal(t, "212.26.0.1", IPKey(netip.MustParseAddr("::ffff:212.26.0.1")))
}

func TestAFullLimiterRefusesNewKeysUntilOldOnesIdle(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	l := New(5, 2, c.now)
	require.True(t, l.Allow("a"))
	require.True(t, l.Allow("b"))

	require.False(t, l.Allow("c"))
	require.True(t, l.Allow("a"), "known keys keep working")
	require.Equal(t, 2, l.size())

	c.at = c.at.Add(30 * time.Second)
	require.True(t, l.Allow("a"))
	c.at = c.at.Add(31 * time.Second)
	require.True(t, l.Allow("c"), "b idled out and made room")
	require.Equal(t, 2, l.size())
}

func TestAFullLimiterLooksForRoomAtMostOnceASecond(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	l := New(5, 2, c.now)
	require.True(t, l.Allow("a"))
	require.True(t, l.Allow("b"))

	c.at = c.at.Add(2 * time.Second)
	require.False(t, l.Allow("c"))
	swept := l.swept
	require.Equal(t, c.at, swept)
	c.at = c.at.Add(500 * time.Millisecond)
	for _, key := range []string{"d", "e", "f"} {
		require.False(t, l.Allow(key))
	}
	require.Equal(t, swept, l.swept, "a flood of new keys can't make every call walk the whole table")
}
