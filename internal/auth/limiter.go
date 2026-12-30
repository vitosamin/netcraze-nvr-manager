package auth

import (
	"sync"
	"time"
)

type limiterEntry struct {
	failures int
	first    time.Time
	blocked  time.Time
}

// Limiter is a small per-IP login rate limiter. It is intentionally in-memory:
// a reboot clears it, but an attacker cannot bypass it through an API path.
type Limiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	entries map[string]*limiterEntry
	lastGC  time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	if max < 3 {
		max = 5
	}
	if window <= 0 {
		window = 10 * time.Minute
	}
	return &Limiter{max: max, window: window, entries: map[string]*limiterEntry{}, lastGC: time.Now()}
}

func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.gcLocked(now)
	e, ok := l.entries[key]
	if !ok {
		return true, 0
	}
	if now.Before(e.blocked) {
		return false, e.blocked.Sub(now)
	}
	if now.Sub(e.first) > l.window {
		delete(l.entries, key)
		return true, 0
	}
	return true, 0
}

func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	e, ok := l.entries[key]
	if !ok || now.Sub(e.first) > l.window {
		e = &limiterEntry{first: now}
		l.entries[key] = e
	}
	e.failures++
	if e.failures >= l.max {
		e.blocked = now.Add(l.window)
	}
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

func (l *Limiter) gcLocked(now time.Time) {
	if now.Sub(l.lastGC) < time.Minute {
		return
	}
	l.lastGC = now
	for k, e := range l.entries {
		if now.After(e.blocked) && now.Sub(e.first) > l.window {
			delete(l.entries, k)
		}
	}
	// Bound memory even under a distributed attack.
	for len(l.entries) > 4096 {
		for k := range l.entries {
			delete(l.entries, k)
			break
		}
	}
}
