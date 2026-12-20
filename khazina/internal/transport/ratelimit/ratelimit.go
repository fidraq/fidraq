package ratelimit

import (
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	ipv6Network  = 64
	fullSweepGap = time.Second
)

type Limiter struct {
	mu        sync.Mutex
	perMinute int
	maxKeys   int
	refill    time.Duration
	now       func() time.Time
	keys      map[string]*bucket
	swept     time.Time
}

type bucket struct {
	limiter *rate.Limiter
	used    time.Time
}

type Check struct {
	Limiter *Limiter
	Key     string
}

func New(perMinute, maxKeys int, now func() time.Time) *Limiter {
	return &Limiter{
		perMinute: perMinute,
		maxKeys:   maxKeys,
		refill:    time.Minute,
		now:       now,
		keys:      map[string]*bucket{},
		swept:     now(),
	}
}

func IPKey(ip netip.Addr) string {
	network := Network(ip)
	if network.IsSingleIP() {
		return network.Addr().String()
	}
	return network.String()
}

func Network(ip netip.Addr) netip.Prefix {
	ip = ip.Unmap()
	if ip.Is4() {
		return netip.PrefixFrom(ip, ip.BitLen())
	}
	return netip.PrefixFrom(ip, ipv6Network).Masked()
}

func (l *Limiter) Allow(key string) bool {
	return Allow(Check{Limiter: l, Key: key})
}

func Allow(checks ...Check) bool {
	taken := make([]*rate.Reservation, 0, len(checks))
	at := make([]time.Time, 0, len(checks))
	for _, c := range checks {
		r, now, ok := c.Limiter.reserve(c.Key)
		if !ok {
			for i, t := range taken {
				t.CancelAt(at[i])
			}
			return false
		}
		taken = append(taken, r)
		at = append(at, now)
	}
	return true
}

func (l *Limiter) reserve(key string) (*rate.Reservation, time.Time, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now, false)
	b, ok := l.keys[key]
	if !ok {
		if len(l.keys) >= l.maxKeys && now.Sub(l.swept) >= fullSweepGap {
			l.sweep(now, true)
		}
		if len(l.keys) >= l.maxKeys {
			return nil, now, false
		}
		b = &bucket{limiter: rate.NewLimiter(rate.Limit(float64(l.perMinute)/l.refill.Seconds()), l.perMinute)}
		l.keys[key] = b
	}
	b.used = now
	r := b.limiter.ReserveN(now, 1)
	if !r.OK() || r.DelayFrom(now) > 0 {
		r.CancelAt(now)
		return nil, now, false
	}
	return r, now, true
}

func (l *Limiter) sweep(now time.Time, force bool) {
	if !force && now.Sub(l.swept) < l.refill {
		return
	}
	for key, b := range l.keys {
		if now.Sub(b.used) >= l.refill {
			delete(l.keys, key)
		}
	}
	l.swept = now
}

func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.keys)
}
