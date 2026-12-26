package ratelimit

import (
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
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

func TestAFullLimiterStillLetsANewVisitorIn(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	const room = 100_000
	l := New(2, room, c.now)

	flood := func(wave byte, count int) (refused int) {
		attacker := netip.MustParseAddr("2001:db8::1").As16()
		attacker[3] = wave
		for i := range count {
			attacker[4], attacker[5], attacker[6], attacker[7] = byte(i>>24), byte(i>>16), byte(i>>8), byte(i)
			if !l.Allow(IPKey(netip.AddrFrom16(attacker))) {
				refused++
			}
		}
		return refused
	}
	require.Zero(t, flood(0, room))
	require.Equal(t, room, l.size())

	payer := IPKey(netip.MustParseAddr("212.26.0.1"))
	require.True(t, l.Allow(payer), "a full table never turns a new visitor away")
	require.Equal(t, room, l.size(), "the table never grows past its room")

	require.Zero(t, flood(1, room-1))
	require.True(t, l.Allow(payer), "a visitor seen more recently than the flood keeps their own count")
	require.False(t, l.Allow(payer), "and their own limit")
	require.Equal(t, room, l.size())
}

func TestACallerOverOneLimitTakesNoRoomInAnother(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	bySession, byIP := New(1, 3, c.now), New(1, 100, c.now)
	for _, session := range []string{"s1", "s2", "s3"} {
		require.True(t, Allow(Check{bySession, session}, Check{byIP, "payer of " + session}))
	}
	require.True(t, byIP.Allow("attacker"))

	for i := range 1000 {
		require.False(t, Allow(Check{bySession, fmt.Sprintf("made-up-%d", i)}, Check{byIP, "attacker"}))
	}
	require.Equal(t, 3, bySession.size())
	for _, session := range []string{"s1", "s2", "s3"} {
		require.False(t, bySession.Allow(session), "%s keeps its count: a caller already over their own limit cannot push real sessions out with made-up ones", session)
	}
}

func TestALimiterNeedsRoomAndAnAllowance(t *testing.T) {
	require.Panics(t, func() { New(0, 100, time.Now) })
	require.Panics(t, func() { New(10, 0, time.Now) })
}

func TestAFullLimiterForgetsTheKeyUsedLongestAgo(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	l := New(1, 2, c.now)
	require.True(t, l.Allow("a"))
	c.at = c.at.Add(time.Second)
	require.True(t, l.Allow("b"))
	c.at = c.at.Add(time.Second)
	require.False(t, l.Allow("a"), "a refused call still counts as use")

	c.at = c.at.Add(time.Second)
	require.True(t, l.Allow("c"))
	require.Equal(t, 2, l.size())
	require.False(t, l.Allow("a"), "a was used after b, so b made room")
	require.True(t, l.Allow("b"), "b was forgotten and starts again")
}

func TestIdleKeysLeaveOnceAMinutePassesSinceTheirLastCall(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	l := New(1, 100, c.now)
	for _, key := range []string{"a", "b", "c"} {
		require.True(t, l.Allow(key))
		c.at = c.at.Add(20 * time.Second)
	}
	require.Equal(t, 3, l.size())

	require.True(t, l.Allow("d"))
	require.Equal(t, 3, l.size(), "a idled for a minute and left")
	c.at = c.at.Add(41 * time.Second)
	require.True(t, l.Allow("e"))
	require.Equal(t, 2, l.size(), "b and c left; d has not idled a full minute yet")
	require.False(t, l.Allow("d"))
}

func TestManyCallersAtOnceNeverOverspendOrOutgrowTheTable(t *testing.T) {
	c := &clock{at: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	const (
		perMinute = 50
		strict    = 10
		room      = 64
		callers   = 32
		calls     = 2_000
	)
	loose, tight, flooded := New(perMinute, room, c.now), New(strict, room, c.now), New(perMinute, room, c.now)

	var alone, paired, evicted atomic.Int64
	var wg sync.WaitGroup
	for caller := range callers {
		wg.Go(func() {
			for i := range calls {
				if loose.Allow("payer") {
					alone.Add(1)
				}
				if Allow(Check{loose, "pair"}, Check{tight, "pair"}) {
					paired.Add(1)
				}
				if Allow(Check{flooded, "pair"}, Check{tight, "other pair"}) {
					evicted.Add(1)
				}
				flooded.Allow(fmt.Sprintf("flood-%d-%d", caller, i))
				if size := flooded.size(); size > room {
					t.Errorf("the table holds %d keys, more than its room of %d", size, room)
					return
				}
			}
		})
	}
	wg.Wait()

	require.EqualValues(t, perMinute, alone.Load(), "one key gets exactly its allowance however many callers race for it")
	require.EqualValues(t, strict, paired.Load(), "a call checked against two limiters gets exactly the stricter allowance")
	require.EqualValues(t, strict, evicted.Load(), "also when the first limiter keeps forgetting the key under a flood")
	spare := 0
	for loose.Allow("pair") {
		spare++
	}
	require.Equal(t, perMinute-strict, spare, "every call the stricter limiter refused gave its place in the other one back")
	require.Equal(t, room, flooded.size())
	require.Len(t, flooded.keys, flooded.byUse.Len())
}
