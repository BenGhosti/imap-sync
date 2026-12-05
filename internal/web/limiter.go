package web

import (
	"sync"
	"time"
)

// loginLimiter tracks failed login attempts per key (IP + username) in memory.
// It is intentionally simple: one process, small map, no persistence.
type loginLimiter struct {
	mu        sync.Mutex
	entries   map[string]*attempt
	max       int
	window    time.Duration
	lockout   time.Duration
	lastSweep time.Time
}

type attempt struct {
	count int
	first time.Time
	last  time.Time
	until time.Time
}

func newLoginLimiter(max int, window, lockout time.Duration) *loginLimiter {
	return &loginLimiter{
		entries:   make(map[string]*attempt),
		max:       max,
		window:    window,
		lockout:   lockout,
		lastSweep: time.Now(),
	}
}

// Allow reports whether a login attempt may proceed. When blocked it returns
// the remaining lockout duration.
func (l *loginLimiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked()

	a := l.entries[key]
	if a == nil {
		return true, 0
	}
	now := time.Now()
	if a.until.After(now) {
		return false, a.until.Sub(now)
	}
	if now.Sub(a.first) > l.window {
		delete(l.entries, key)
		return true, 0
	}
	return true, 0
}

// Fail records a failed attempt.
func (l *loginLimiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	a := l.entries[key]
	if a == nil || now.Sub(a.first) > l.window {
		l.entries[key] = &attempt{count: 1, first: now, last: now}
		return
	}
	a.count++
	a.last = now
	if a.count >= l.max {
		a.until = now.Add(l.lockout)
	}
}

// Reset clears the state after a successful login.
func (l *loginLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

func (l *loginLimiter) sweepLocked() {
	now := time.Now()
	if now.Sub(l.lastSweep) < 5*time.Minute {
		return
	}
	l.lastSweep = now
	for key, a := range l.entries {
		if now.Sub(a.last) > l.window+l.lockout {
			delete(l.entries, key)
		}
	}
}

// checkLoginLimit enforces both the per-IP and the per-IP+username bucket.
func (s *Server) checkLoginLimit(ipKey, userKey string) (bool, time.Duration) {
	if ok, wait := s.limiter.Allow(userKey); !ok {
		return false, wait
	}
	if ok, wait := s.ipLimiter.Allow(ipKey); !ok {
		return false, wait
	}
	return true, 0
}

func (s *Server) failLogin(ipKey, userKey string) {
	s.limiter.Fail(userKey)
	s.ipLimiter.Fail(ipKey)
}

func (s *Server) resetLogin(ipKey, userKey string) {
	s.limiter.Reset(userKey)
	s.ipLimiter.Reset(ipKey)
}
