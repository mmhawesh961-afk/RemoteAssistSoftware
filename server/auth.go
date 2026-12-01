package main

import (
	"crypto/subtle"
	"encoding/hex"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const cookieName = "__Host-ras"

type techSession struct {
	Username string
	Display  string
	Created  time.Time
	LastSeen time.Time
}

// Auth holds technician logins (in memory; a restart logs everyone out).
type Auth struct {
	cfg       *Config
	mu        sync.Mutex
	sessions  map[string]*techSession
	limiter   *limiter
	dummyHash []byte
}

func newAuth(cfg *Config) *Auth {
	dummy, _ := bcrypt.GenerateFromPassword([]byte("not-a-real-password"), 12)
	return &Auth{
		cfg:       cfg,
		sessions:  map[string]*techSession{},
		limiter:   newLimiter(cfg.Limits.LoginMaxFailures, 15*time.Minute, time.Duration(cfg.Limits.LoginLockMinutes)*time.Minute),
		dummyHash: dummy,
	}
}

// Login verifies the password. It always runs a bcrypt comparison so that an
// unknown username takes as long as a wrong password.
func (a *Auth) Login(username, password string) (*Technician, bool) {
	t := a.cfg.technician(username)
	hash := a.dummyHash
	if t != nil && !t.Disabled {
		hash = []byte(t.PasswordHash)
	}
	err := bcrypt.CompareHashAndPassword(hash, []byte(password))
	if err != nil || t == nil || t.Disabled {
		return nil, false
	}
	return t, true
}

func (a *Auth) NewSession(t *Technician) string {
	id := hex.EncodeToString(randomBytes(32))
	now := time.Now()
	a.mu.Lock()
	a.sessions[id] = &techSession{Username: t.Username, Display: t.DisplayName, Created: now, LastSeen: now}
	a.mu.Unlock()
	return id
}

func (a *Auth) Get(id string) *techSession {
	if len(id) != 64 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var found *techSession
	// Constant-time scan: session ids are high-entropy, this is belt and braces.
	for k, s := range a.sessions {
		if subtle.ConstantTimeCompare([]byte(k), []byte(id)) == 1 {
			found = s
		}
	}
	if found == nil {
		return nil
	}
	now := time.Now()
	if now.Sub(found.Created) > time.Duration(a.cfg.Limits.TechSessionHours)*time.Hour {
		delete(a.sessions, id)
		return nil
	}
	if t := a.cfg.technician(found.Username); t == nil || t.Disabled {
		delete(a.sessions, id)
		return nil
	}
	found.LastSeen = now
	return found
}

func (a *Auth) Delete(id string) {
	a.mu.Lock()
	delete(a.sessions, id)
	a.mu.Unlock()
}

// ---- failure limiter (login and code guessing) ----

type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	lock   time.Duration
	m      map[string]*bucket
	calls  int
}

type bucket struct {
	fails       []time.Time
	lockedUntil time.Time
}

func newLimiter(max int, window, lock time.Duration) *limiter {
	return &limiter{max: max, window: window, lock: lock, m: map[string]*bucket{}}
}

func (l *limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.m[key]
	if b == nil {
		return false, 0
	}
	if rem := time.Until(b.lockedUntil); rem > 0 {
		return true, rem
	}
	return false, 0
}

func (l *limiter) Fail(key string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	if l.calls%500 == 0 {
		for k, b := range l.m {
			if now.After(b.lockedUntil) && (len(b.fails) == 0 || now.Sub(b.fails[len(b.fails)-1]) > l.window) {
				delete(l.m, k)
			}
		}
	}
	b := l.m[key]
	if b == nil {
		b = &bucket{}
		l.m[key] = b
	}
	keep := b.fails[:0]
	for _, t := range b.fails {
		if now.Sub(t) <= l.window {
			keep = append(keep, t)
		}
	}
	b.fails = append(keep, now)
	if len(b.fails) >= l.max {
		b.lockedUntil = now.Add(l.lock)
		b.fails = b.fails[:0]
	}
}

func (l *limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}
