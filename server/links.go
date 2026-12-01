package main

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type LinkState string

const (
	StateNew        LinkState = "new"             // created, not downloaded yet
	StateDownloaded LinkState = "downloaded"      // exe downloaded at least once
	StateConnected  LinkState = "agent_connected" // agent online, consent dialog showing
	StateActive     LinkState = "active"          // consent granted, session running
	StateEnded      LinkState = "ended"           // session finished (any reason); token burned
	StateDenied     LinkState = "denied"          // client denied or did not answer; token burned
	StateExpired    LinkState = "expired"         // never used within the link TTL; token burned
	StateRevoked    LinkState = "revoked"         // technician revoked before use; token burned
)

// unused: the token may still be downloaded and used to start a session.
func (s LinkState) unused() bool { return s == StateNew || s == StateDownloaded }

// live: the link is not yet burned.
func (s LinkState) live() bool { return s.unused() || s == StateConnected || s == StateActive }

type Session struct {
	StartedAt   time.Time  `json:"started_at"`
	EndsAt      time.Time  `json:"ends_at"`
	DurationMin int        `json:"duration_min"`
	ClientHost  string     `json:"client_host"`
	ClientUser  string     `json:"client_user"`
	ClientIP    string     `json:"client_ip"`
	ClientOS    string     `json:"client_os"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	EndReason   string     `json:"end_reason,omitempty"`
}

type Link struct {
	ID            string     `json:"id"`
	Token         string     `json:"token"`
	Code          string     `json:"code"`
	ClientName    string     `json:"client_name"`
	Note          string     `json:"note,omitempty"`
	Technician    string     `json:"technician"`
	TechDisplay   string     `json:"tech_display"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	State         LinkState  `json:"state"`
	Downloads     int        `json:"downloads"`
	DownloadedAt  *time.Time `json:"downloaded_at,omitempty"`
	AgentAttempts int        `json:"agent_attempts"`
	Session       *Session   `json:"session,omitempty"`
	EndReason     string     `json:"end_reason,omitempty"`
}

func (l *Link) clone() *Link {
	c := *l
	if l.Session != nil {
		s := *l.Session
		c.Session = &s
	}
	return &c
}

// Store keeps every link in memory and persists the full set to a JSON file
// on each change (atomic rename). Volumes are small: a few links per day.
type Store struct {
	mu    sync.Mutex
	path  string
	links map[string]*Link
	audit *Audit
}

const (
	maxAgentAttempts = 5
	retainLinksFor   = 90 * 24 * time.Hour
)

var errLinkState = errors.New("link is not in the expected state")

func openStore(path string, audit *Audit) (*Store, error) {
	s := &Store{path: path, links: map[string]*Link{}, audit: audit}
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		var list []*Link
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, err
		}
		for _, l := range list {
			s.links[l.ID] = l
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, err
	}
	// Sessions cannot survive a restart: the relay connections are gone.
	now := time.Now()
	changed := false
	for _, l := range s.links {
		switch l.State {
		case StateConnected:
			l.State = StateDownloaded
			l.UpdatedAt = now
			changed = true
		case StateActive:
			l.State = StateEnded
			l.EndReason = "server_restart"
			l.UpdatedAt = now
			if l.Session != nil {
				t := now
				l.Session.EndedAt = &t
				l.Session.EndReason = "server_restart"
			}
			audit.Log("session_ended", F{"link": l.ID, "technician": l.Technician, "reason": "server_restart"})
			changed = true
		}
	}
	if changed {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	cutoff := time.Now().Add(-retainLinksFor)
	list := make([]*Link, 0, len(s.links))
	for id, l := range s.links {
		if !l.State.live() && l.UpdatedAt.Before(cutoff) {
			delete(s.links, id)
			continue
		}
		list = append(list, l)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.Before(list[j].CreatedAt) })
	b, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// ---- identifiers ----

const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789" // no I, L, O, 0, 1

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return b
}

// newToken returns 32 lowercase base32 characters (160 bits). The agent reads
// it back from its own file name, so it must be file-name safe.
func newToken() string {
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randomBytes(20)))
}

func newCode() string {
	b := randomBytes(8)
	out := make([]byte, 8)
	for i := range out {
		out[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(out)
}

// NormalizeCode uppercases and strips separators so "k7pm-3xqd" matches.
func NormalizeCode(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToUpper(s) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func formatCode(c string) string {
	if len(c) == 8 {
		return c[:4] + "-" + c[4:]
	}
	return c
}

// ---- queries ----

func (s *Store) Get(id string) *Link {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.links[id]; ok {
		return l.clone()
	}
	return nil
}

func (s *Store) ByToken(token string) *Link {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.links {
		if l.Token == token {
			return l.clone()
		}
	}
	return nil
}

// ByCode only matches links whose token is still unused, so a burned code can
// never resolve to anything.
func (s *Store) ByCode(code string) *Link {
	code = NormalizeCode(code)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.links {
		if l.Code == code && l.State.unused() && time.Now().Before(l.ExpiresAt) {
			return l.clone()
		}
	}
	return nil
}

func (s *Store) ListFor(tech string, limit int) []*Link {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Link, 0, 64)
	for _, l := range s.links {
		if l.Technician == tech {
			out = append(out, l.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ---- mutations ----

func (s *Store) Create(tech *Technician, clientName, note string, ttl time.Duration) (*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	l := &Link{
		ID:          hex.EncodeToString(randomBytes(6)),
		Token:       newToken(),
		ClientName:  clientName,
		Note:        note,
		Technician:  tech.Username,
		TechDisplay: tech.DisplayName,
		CreatedAt:   now,
		ExpiresAt:   now.Add(ttl),
		UpdatedAt:   now,
		State:       StateNew,
	}
	for {
		l.Code = newCode()
		clash := false
		for _, o := range s.links {
			if o.Code == l.Code && o.State.live() {
				clash = true
				break
			}
		}
		if !clash {
			break
		}
	}
	s.links[l.ID] = l
	if err := s.saveLocked(); err != nil {
		delete(s.links, l.ID)
		return nil, err
	}
	s.audit.Log("link_created", F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName, "expires_at": l.ExpiresAt.UTC().Format(time.RFC3339)})
	return l.clone(), nil
}

// update applies fn under the lock and persists. fn returns false to abort.
func (s *Store) update(id string, fn func(l *Link) bool) (*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[id]
	if !ok {
		return nil, errors.New("link not found")
	}
	if !fn(l) {
		return nil, errLinkState
	}
	l.UpdatedAt = time.Now()
	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	return l.clone(), nil
}

func (s *Store) MarkDownloaded(id string, extra F) (*Link, error) {
	l, err := s.update(id, func(l *Link) bool {
		if !l.State.unused() || time.Now().After(l.ExpiresAt) {
			return false
		}
		now := time.Now()
		l.State = StateDownloaded
		l.Downloads++
		l.DownloadedAt = &now
		return true
	})
	if err == nil {
		s.audit.Log("link_downloaded", merge(F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName, "downloads": l.Downloads}, extra))
	}
	return l, err
}

// ClaimAgent moves an unused link to agent_connected. After too many agent
// connections without an answer the link is revoked.
func (s *Store) ClaimAgent(id string, extra F) (*Link, error) {
	var revoked bool
	l, err := s.update(id, func(l *Link) bool {
		if !l.State.unused() || time.Now().After(l.ExpiresAt) {
			return false
		}
		l.AgentAttempts++
		if l.AgentAttempts > maxAgentAttempts {
			l.State = StateRevoked
			l.EndReason = "too_many_attempts"
			revoked = true
			return true
		}
		l.State = StateConnected
		return true
	})
	if err != nil {
		return l, err
	}
	if revoked {
		s.audit.Log("link_revoked", merge(F{"link": l.ID, "technician": l.Technician, "reason": "too_many_attempts"}, extra))
		return l, errLinkState
	}
	s.audit.Log("agent_connected", merge(F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName, "attempt": l.AgentAttempts}, extra))
	return l, nil
}

// ReleaseAgent is used when the agent disappears before the client answered:
// nothing happened, so the link goes back to downloaded.
func (s *Store) ReleaseAgent(id string, extra F) {
	l, err := s.update(id, func(l *Link) bool {
		if l.State != StateConnected {
			return false
		}
		l.State = StateDownloaded
		return true
	})
	if err == nil {
		s.audit.Log("agent_disconnected_before_consent", merge(F{"link": l.ID, "technician": l.Technician}, extra))
	}
}

func (s *Store) Deny(id, reason string, extra F) {
	l, err := s.update(id, func(l *Link) bool {
		if l.State != StateConnected {
			return false
		}
		l.State = StateDenied
		l.EndReason = reason
		return true
	})
	if err == nil {
		s.audit.Log("consent_denied", merge(F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName, "reason": reason}, extra))
	}
}

func (s *Store) StartSession(id string, sess *Session) (*Link, error) {
	l, err := s.update(id, func(l *Link) bool {
		if l.State != StateConnected {
			return false
		}
		l.State = StateActive
		c := *sess
		l.Session = &c
		return true
	})
	if err == nil {
		s.audit.Log("consent_granted", F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName, "minutes": sess.DurationMin, "client_ip": sess.ClientIP, "hostname": sess.ClientHost, "client_user": sess.ClientUser})
		s.audit.Log("session_started", F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName, "ends_at": sess.EndsAt.UTC().Format(time.RFC3339), "client_ip": sess.ClientIP, "hostname": sess.ClientHost})
	}
	return l, err
}

func (s *Store) EndSession(id, reason string) {
	l, err := s.update(id, func(l *Link) bool {
		if l.State != StateActive {
			return false
		}
		now := time.Now()
		l.State = StateEnded
		l.EndReason = reason
		if l.Session != nil {
			l.Session.EndedAt = &now
			l.Session.EndReason = reason
		}
		return true
	})
	if err == nil {
		f := F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName, "reason": reason}
		if l.Session != nil {
			f["client_ip"] = l.Session.ClientIP
			f["hostname"] = l.Session.ClientHost
			f["duration_sec"] = int(l.Session.EndedAt.Sub(l.Session.StartedAt).Seconds())
		}
		s.audit.Log("session_ended", f)
	}
}

func (s *Store) Revoke(id, tech string) error {
	l, err := s.update(id, func(l *Link) bool {
		if l.Technician != tech || !l.State.unused() {
			return false
		}
		l.State = StateRevoked
		l.EndReason = "technician_revoked"
		return true
	})
	if err == nil {
		s.audit.Log("link_revoked", F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName, "reason": "technician_revoked"})
	}
	return err
}

// Sweep expires unused links past their TTL.
func (s *Store) Sweep(now time.Time) {
	s.mu.Lock()
	var expired []*Link
	for _, l := range s.links {
		if l.State.unused() && now.After(l.ExpiresAt) {
			l.State = StateExpired
			l.EndReason = "link_expired"
			l.UpdatedAt = now
			expired = append(expired, l.clone())
		}
	}
	var err error
	if len(expired) > 0 {
		err = s.saveLocked()
	}
	s.mu.Unlock()
	if err != nil {
		s.audit.Log("store_error", F{"error": err.Error()})
	}
	for _, l := range expired {
		s.audit.Log("link_expired", F{"link": l.ID, "technician": l.Technician, "client_name": l.ClientName})
	}
}

func merge(a, b F) F {
	for k, v := range b {
		a[k] = v
	}
	return a
}
