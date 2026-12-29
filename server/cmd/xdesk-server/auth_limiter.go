package main

import (
	"container/list"
	"crypto/sha256"
	"strings"
	"sync"
	"time"
)

const maxAuthWindows = 4096
const authWindow = time.Minute
const accountLoginLimit = 10

// Independent per-key windows. At capacity admit the next key by recycling
// the least recent single attempt first, protecting active repeat limits.
// Both lookup and eviction are constant time, and no input string is retained.
type authRateLimiter struct {
	mu           sync.Mutex
	windows      map[[32]byte]*list.Element
	once, repeat list.List
}

type authAttempts struct {
	id         [32]byte
	timestamps []time.Time
}

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{windows: make(map[[32]byte]*list.Element)}
}

func (l *authRateLimiter) remove(e *list.Element) {
	a := e.Value.(*authAttempts)
	if len(a.timestamps) > 1 {
		l.repeat.Remove(e)
	} else {
		l.once.Remove(e)
	}
	delete(l.windows, a.id)
}

func (l *authRateLimiter) allow(key string, limit int) bool {
	return l.allowAt(key, limit, time.Now())
}

func (l *authRateLimiter) allowAt(key string, limit int, now time.Time) bool {
	if limit <= 0 {
		return false
	}
	id := sha256.Sum256([]byte(key))
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-authWindow)
	current := l.windows[id]
	var attempts *authAttempts
	if current != nil {
		attempts = current.Value.(*authAttempts)
		entries := attempts.timestamps
		start := 0
		for start < len(entries) && !entries[start].After(cutoff) {
			start++
		}
		if len(entries)-start >= limit {
			return false
		}
		l.remove(current)
		attempts.timestamps = entries[:copy(entries, entries[start:])]
	} else {
		if len(l.windows) >= maxAuthWindows {
			oldest := l.once.Front()
			repeat := l.repeat.Front()
			if repeat != nil {
				ts := repeat.Value.(*authAttempts).timestamps
				if oldest == nil || !ts[len(ts)-1].After(cutoff) {
					oldest = repeat
				}
			}
			l.remove(oldest)
		}
		attempts = &authAttempts{id: id}
	}
	attempts.timestamps = append(attempts.timestamps, now)
	q := &l.once
	if len(attempts.timestamps) > 1 {
		q = &l.repeat
	}
	l.windows[id] = q.PushBack(attempts)
	return true
}

func loginAccountKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}
