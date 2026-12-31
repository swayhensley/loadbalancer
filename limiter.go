package main

import (
	"context"
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Limiter stops one visitor from sending too many requests.
//
// It works like a bucket of coins, called a "token bucket". Every visitor has a bucket. Each request costs
// one coin, and coins come back at a steady speed until the bucket is full. A short rush is fine,
// but someone who keeps asking too fast runs out of coins.
type Limiter struct {
	perSecond float64
	burst     float64
	now       func() time.Time // the clock; tests use a pretend one, so they don't have to wait

	mu      sync.Mutex // only one request may change the buckets at a time
	buckets map[string]*bucket
}

// bucket holds one visitor's coins.
type bucket struct {
	coins float64
	last  time.Time // when we last counted the coins
}

// NewLimiter makes a limiter. With perSecond 0 there is no limit.
func NewLimiter(perSecond, burst float64) *Limiter {
	return &Limiter{perSecond: perSecond, burst: burst, now: time.Now, buckets: map[string]*bucket{}}
}

// Allow takes one coin. If there is none, it says no and how long until the next coin.
func (l *Limiter) Allow(visitor string) (bool, time.Duration) {
	if l.perSecond == 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.buckets[visitor]
	if b == nil {
		b = &bucket{coins: l.burst, last: now} // a new visitor starts with a full bucket
		l.buckets[visitor] = b
	}
	// No timer drops coins into buckets. We work out how many came back since last time.
	b.coins = math.Min(l.burst, b.coins+now.Sub(b.last).Seconds()*l.perSecond)
	b.last = now
	if b.coins < 1 {
		return false, time.Duration((1 - b.coins) / l.perSecond * float64(time.Second))
	}
	b.coins--
	return true, 0
}

// Protect puts the limiter in front of another handler. Too many requests get the answer 429.
func (l *Limiter) Protect(next http.Handler, metrics *Metrics) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, wait := l.Allow(visitorAddress(r))
		if !allowed {
			metrics.Limited()
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			http.Error(w, "Too many requests. Please slow down.", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// visitorAddress is the visitor's IP address, without the port.
// We don't trust the X-Forwarded-For header here: a visitor could write a new address in it every time.
func visitorAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// CleanUp forgets visitors whose bucket is full again. Without this, the memory would grow for ever.
func (l *Limiter) CleanUp(ctx context.Context, every time.Duration) {
	timer := time.NewTicker(every)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			l.forgetIdle()
		}
	}
}

// forgetIdle does one round of cleaning. A full bucket is the same as a new one, so nothing is lost.
func (l *Limiter) forgetIdle() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for visitor, b := range l.buckets {
		if b.coins+l.now().Sub(b.last).Seconds()*l.perSecond >= l.burst {
			delete(l.buckets, visitor)
		}
	}
}
