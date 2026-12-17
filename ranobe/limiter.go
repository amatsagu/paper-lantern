package ranobe

import (
	"math/rand/v2"
	"sync"
	"time"
)

// Limiter spaces requests evenly over time, with a little jitter, so a burst
// of calls can never hammer RanobeDB and get the IP throttled or banned.
type Limiter struct {
	mu       sync.Mutex
	interval time.Duration
	jitter   time.Duration
	next     time.Time
}

// NewLimiter allows at most requests per `per` (e.g. 50 per minute).
func NewLimiter(requests int, per time.Duration) *Limiter {
	if requests <= 0 {
		requests = 1
	}
	interval := per / time.Duration(requests)
	return &Limiter{interval: interval, jitter: interval / 5}
}

// Wait blocks until the caller may issue the next request.
func (l *Limiter) Wait() {
	l.mu.Lock()
	now := time.Now()
	if l.next.Before(now) {
		l.next = now
	}
	wait := l.next.Sub(now)
	extra := l.interval
	if l.jitter > 0 {
		extra += time.Duration(rand.Int64N(int64(l.jitter) + 1))
	}
	l.next = l.next.Add(extra)
	l.mu.Unlock()
	if wait > 0 {
		time.Sleep(wait)
	}
}

// Interval is the base spacing between requests (useful for logs/tests).
func (l *Limiter) Interval() time.Duration { return l.interval }
