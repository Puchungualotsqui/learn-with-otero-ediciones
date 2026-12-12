package router

import (
	"sync"
	"time"
)

type loginAttempt struct {
	windowStart  time.Time
	failures     int
	blockedUntil time.Time
	lastSeen     time.Time
}

type loginLimiter struct {
	mu      sync.Mutex
	entries map[string]*loginAttempt
	max     int
	window  time.Duration
	block   time.Duration
	now     func() time.Time
}

func newLoginLimiter(max int, window, block time.Duration) *loginLimiter {
	return &loginLimiter{
		entries: make(map[string]*loginAttempt),
		max:     max,
		window:  window,
		block:   block,
		now:     time.Now,
	}
}

// allow reports whether a login attempt may proceed and, if blocked, how long
// the caller should wait.
func (l *loginLimiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.cleanupLocked(now)

	entry := l.entries[key]
	if entry == nil {
		return true, 0
	}
	if !entry.blockedUntil.IsZero() {
		if entry.blockedUntil.After(now) {
			return false, entry.blockedUntil.Sub(now)
		}
		// The block expired; start a fresh window.
		delete(l.entries, key)
		return true, 0
	}
	if now.Sub(entry.windowStart) >= l.window {
		delete(l.entries, key)
	}
	return true, 0
}

func (l *loginLimiter) failure(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	entry := l.entries[key]
	if entry == nil || now.Sub(entry.windowStart) >= l.window {
		entry = &loginAttempt{windowStart: now}
		l.entries[key] = entry
	}

	entry.failures++
	entry.lastSeen = now
	if entry.failures >= l.max {
		entry.blockedUntil = now.Add(l.block)
	}
}

func (l *loginLimiter) success(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

func (l *loginLimiter) cleanupLocked(now time.Time) {
	cutoff := now.Add(-(l.window + l.block))
	for key, entry := range l.entries {
		if entry.lastSeen.Before(cutoff) && entry.blockedUntil.Before(now) {
			delete(l.entries, key)
		}
	}
}
