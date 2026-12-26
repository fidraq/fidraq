package ratelimit

import (
	"container/list"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const ipv6Network = 64

type Limiter struct {
	mu        sync.Mutex
	perMinute int
	maxKeys   int
	refill    time.Duration
	now       func() time.Time
	keys      map[string]*list.Element
	byUse     *list.List
}

type bucket struct {
	key     string
	limiter *rate.Limiter
	used    time.Time
}

type Check struct {
	Limiter *Limiter
	Key     string
}

func New(perMinute, maxKeys int, now func() time.Time) *Limiter {
	if perMinute < 1 || maxKeys < 1 {
		panic("ratelimit: a limiter needs at least 1 call per minute and room for at least 1 key")
	}
	return &Limiter{
		perMinute: perMinute,
		maxKeys:   maxKeys,
		refill:    time.Minute,
		now:       now,
		keys:      map[string]*list.Element{},
		byUse:     list.New(),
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
	for _, c := range checks {
		if c.Limiter.spent(c.Key) {
			return false
		}
	}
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
	l.forgetIdle(now)
	b := l.bucket(key)
	b.used = now
	r := b.limiter.ReserveN(now, 1)
	if !r.OK() || r.DelayFrom(now) > 0 {
		r.CancelAt(now)
		return nil, now, false
	}
	return r, now, true
}

func (l *Limiter) spent(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.keys[key]
	if !ok {
		return false
	}
	now := l.now()
	b := e.Value.(*bucket)
	if now.Sub(b.used) >= l.refill || b.limiter.TokensAt(now) >= 1 {
		return false
	}
	b.used = now
	l.byUse.MoveToFront(e)
	return true
}

func (l *Limiter) bucket(key string) *bucket {
	if e, ok := l.keys[key]; ok {
		l.byUse.MoveToFront(e)
		return e.Value.(*bucket)
	}
	for len(l.keys) >= l.maxKeys {
		l.forget(l.byUse.Back())
	}
	b := &bucket{key: key, limiter: rate.NewLimiter(rate.Limit(float64(l.perMinute)/l.refill.Seconds()), l.perMinute)}
	l.keys[key] = l.byUse.PushFront(b)
	return b
}

func (l *Limiter) forgetIdle(now time.Time) {
	for e := l.byUse.Back(); e != nil && now.Sub(e.Value.(*bucket).used) >= l.refill; e = l.byUse.Back() {
		l.forget(e)
	}
}

func (l *Limiter) forget(e *list.Element) {
	delete(l.keys, l.byUse.Remove(e).(*bucket).key)
}

func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.keys)
}
