package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"remoteassist/proto"
)

const (
	maxAgentMessage = 16 << 20 // one keyframe of a large monitor
	maxTechMessage  = 16 << 10
	helloTimeout    = 20 * time.Second
	writeTimeout    = 15 * time.Second
	pingInterval    = 20 * time.Second
	pingTimeout     = 15 * time.Second
)

// Messages the technician console may send to the agent.
var techToAgentAllowed = map[string]bool{
	"mouse": true, "wheel": true, "key": true, "monitor": true,
	"quality": true, "ack": true, "keyframe": true,
}

// Messages the agent may send to the technician console.
var agentToTechAllowed = map[string]bool{
	"monitors": true, "info": true,
}

// Relay pairs one agent connection with (at most) one technician viewer per
// session and enforces the session deadline on the server side.
type Relay struct {
	cfg         *Config
	store       *Store
	audit       *Audit
	mu          sync.Mutex
	sessions    map[string]*liveSession
	codeLimiter *limiter
}

type liveSession struct {
	id     string
	rl     *Relay
	ctx    context.Context
	cancel context.CancelFunc

	agent   *websocket.Conn
	agentIP string
	host    string
	user    string

	mu       sync.Mutex
	tech     *websocket.Conn
	techUser string
	active   bool
	endsAt   time.Time
	timer    *time.Timer
	endOnce  sync.Once
	link     *Link
}

func newRelay(cfg *Config, store *Store, audit *Audit) *Relay {
	return &Relay{
		cfg:         cfg,
		store:       store,
		audit:       audit,
		sessions:    map[string]*liveSession{},
		codeLimiter: newLimiter(10, 10*time.Minute, 15*time.Minute),
	}
}

func (rl *Relay) get(id string) *liveSession {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return rl.sessions[id]
}

func (rl *Relay) remove(ls *liveSession) {
	rl.mu.Lock()
	if rl.sessions[ls.id] == ls {
		delete(rl.sessions, ls.id)
	}
	rl.mu.Unlock()
}

// ViewerConnected reports whether a technician is currently watching.
func (rl *Relay) ViewerConnected(id string) bool {
	ls := rl.get(id)
	if ls == nil {
		return false
	}
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.tech != nil
}

// End terminates an active session (technician request or shutdown).
func (rl *Relay) End(id, reason string) bool {
	ls := rl.get(id)
	if ls == nil {
		return false
	}
	ls.end(reason)
	return true
}

func (rl *Relay) Shutdown(reason string) {
	rl.mu.Lock()
	all := make([]*liveSession, 0, len(rl.sessions))
	for _, ls := range rl.sessions {
		all = append(all, ls)
	}
	rl.mu.Unlock()
	for _, ls := range all {
		ls.end(reason)
	}
}

// ---- helpers ----

func writeJSON(ctx context.Context, c *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.Write(wctx, websocket.MessageText, b)
}

func readJSON[T any](ctx context.Context, c *websocket.Conn, timeout time.Duration) (T, error) {
	var v T
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	typ, data, err := c.Read(rctx)
	if err != nil {
		return v, err
	}
	if typ != websocket.MessageText {
		return v, errors.New("expected text frame")
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return v, err
	}
	return v, nil
}

func keepalive(ctx context.Context, c *websocket.Conn, onDead func()) {
	t := time.NewTicker(pingInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, pingTimeout)
			err := c.Ping(pctx)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					onDead()
				}
				return
			}
		}
	}
}

// ---- agent side ----

func (rl *Relay) handleAgent(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		log.Printf("ws/agent: accept from %s: %v", ip, err)
		return
	}
	c.SetReadLimit(maxAgentMessage)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer c.CloseNow()

	hello, err := readJSON[proto.Hello](ctx, c, helloTimeout)
	if err != nil || hello.Type != "hello" {
		c.Close(websocket.StatusPolicyViolation, "expected hello")
		return
	}
	reject := func(code, msg, why string) {
		rl.audit.Log("token_rejected", F{"client_ip": ip, "hostname": hello.Hostname, "reason": why})
		_ = writeJSON(ctx, c, proto.Control{Type: "error", Reason: code, Message: msg})
		c.Close(websocket.StatusPolicyViolation, code)
	}
	const invalidMsg = "This support link is no longer valid. Please ask your technician for a new one."

	var link *Link
	switch {
	case hello.Token != "":
		link = rl.store.ByToken(hello.Token)
	case hello.Code != "":
		if blocked, _ := rl.codeLimiter.Blocked(ip); blocked {
			reject("rate_limited", "Too many wrong codes from this network. Please wait 15 minutes and try again.", "code_rate_limited")
			return
		}
		link = rl.store.ByCode(hello.Code)
		if link == nil {
			rl.codeLimiter.Fail(ip)
		}
	}
	if link == nil || !link.State.unused() || time.Now().After(link.ExpiresAt) {
		reject("link_invalid", invalidMsg, "unknown_or_burned")
		return
	}

	ls := &liveSession{id: link.ID, rl: rl, ctx: ctx, cancel: cancel, agent: c, agentIP: ip, host: hello.Hostname, user: hello.User}
	rl.mu.Lock()
	if _, busy := rl.sessions[link.ID]; busy {
		rl.mu.Unlock()
		reject("busy", "This support link is already in use on another computer.", "busy")
		return
	}
	rl.sessions[link.ID] = ls
	rl.mu.Unlock()
	defer rl.remove(ls)

	agentFields := F{"client_ip": ip, "hostname": hello.Hostname, "client_user": hello.User, "client_os": hello.OS, "agent_version": hello.Version}
	link, err = rl.store.ClaimAgent(link.ID, agentFields)
	if err != nil {
		reject("link_invalid", invalidMsg, "claim_failed")
		return
	}
	ls.link = link

	lim := rl.cfg.Limits
	info := proto.SessionInfo{
		Type:           "session_info",
		Technician:     link.TechDisplay,
		Company:        rl.cfg.Branding.Company,
		Product:        rl.cfg.Branding.Product,
		ClientName:     link.ClientName,
		MaxMinutes:     lim.MaxSessionMinutes,
		DefaultMinutes: lim.DefaultSessionMinutes,
		Options:        lim.DurationOptions,
		Color:          rl.cfg.Branding.PrimaryColor,
	}
	if err := writeJSON(ctx, c, info); err != nil {
		rl.store.ReleaseAgent(link.ID, F{"client_ip": ip})
		return
	}

	consent, err := readJSON[proto.Consent](ctx, c, time.Duration(lim.ConsentTimeoutMinutes)*time.Minute)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			rl.store.Deny(link.ID, "consent_timeout", agentFields)
			_ = writeJSON(ctx, c, proto.Control{Type: "bye", Reason: "consent_timeout"})
			c.Close(websocket.StatusNormalClosure, "consent timeout")
		} else {
			rl.store.ReleaseAgent(link.ID, F{"client_ip": ip})
		}
		return
	}
	if consent.Type != "consent" {
		rl.store.ReleaseAgent(link.ID, F{"client_ip": ip})
		c.Close(websocket.StatusPolicyViolation, "expected consent")
		return
	}
	if !consent.Granted {
		rl.store.Deny(link.ID, "client_denied", agentFields)
		_ = writeJSON(ctx, c, proto.Control{Type: "bye", Reason: "denied"})
		c.Close(websocket.StatusNormalClosure, "denied")
		return
	}
	minutes := consent.Minutes
	if minutes <= 0 || minutes > lim.MaxSessionMinutes || minutes > hardMaxSessionMinutes || !containsInt(lim.DurationOptions, minutes) {
		rl.store.Deny(link.ID, "invalid_duration", merge(F{"minutes": minutes}, agentFields))
		_ = writeJSON(ctx, c, proto.Control{Type: "error", Reason: "invalid_duration", Message: "The requested session length is not allowed."})
		c.Close(websocket.StatusPolicyViolation, "invalid duration")
		return
	}

	now := time.Now()
	sess := &Session{
		StartedAt:   now,
		EndsAt:      now.Add(time.Duration(minutes) * time.Minute),
		DurationMin: minutes,
		ClientHost:  hello.Hostname,
		ClientUser:  hello.User,
		ClientIP:    ip,
		ClientOS:    hello.OS,
	}
	if _, err := rl.store.StartSession(link.ID, sess); err != nil {
		c.Close(websocket.StatusInternalError, "cannot start session")
		return
	}
	ls.mu.Lock()
	ls.active = true
	ls.endsAt = sess.EndsAt
	ls.timer = time.AfterFunc(time.Until(sess.EndsAt), func() { ls.end("ttl_expired") })
	ls.mu.Unlock()

	if err := writeJSON(ctx, c, proto.SessionStart{Type: "session_start", EndsAt: sess.EndsAt.Unix(), Technician: link.TechDisplay, Company: rl.cfg.Branding.Company}); err != nil {
		ls.end("agent_disconnected")
		return
	}
	go keepalive(ctx, c, func() { ls.end("agent_timeout") })

	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			ls.end("agent_disconnected")
			return
		}
		switch typ {
		case websocket.MessageBinary:
			ls.toTech(websocket.MessageBinary, data)
		case websocket.MessageText:
			var m struct {
				Type   string `json:"type"`
				Reason string `json:"reason"`
			}
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			switch {
			case m.Type == "bye":
				// The agent enforces the deadline too; if its timer won the race, say so.
				if m.Reason == "ttl_expired" {
					ls.end("ttl_expired")
				} else {
					ls.end("client_ended")
				}
				return
			case agentToTechAllowed[m.Type]:
				ls.toTech(websocket.MessageText, data)
			}
		}
	}
}

// ---- technician side ----

func (rl *Relay) handleTech(w http.ResponseWriter, r *http.Request) {
	tech := techFrom(r)
	id := r.URL.Query().Get("id")
	link := rl.store.Get(id)
	if link == nil || link.Technician != tech.Username {
		jsonError(w, http.StatusNotFound, "link not found")
		return
	}
	ls := rl.get(id)
	if ls == nil {
		jsonError(w, http.StatusConflict, "session is not active")
		return
	}
	ls.mu.Lock()
	active := ls.active
	ls.mu.Unlock()
	if !active {
		jsonError(w, http.StatusConflict, "waiting for the client's consent")
		return
	}
	c, err := websocket.Accept(w, r, nil) // Origin must match Host
	if err != nil {
		log.Printf("ws/tech: accept: %v", err)
		return
	}
	c.SetReadLimit(maxTechMessage)
	defer c.CloseNow()

	if !ls.attachTech(c, tech.Username) {
		_ = writeJSON(ls.ctx, c, proto.Control{Type: "error", Reason: "viewer_busy", Message: "Another viewer is already connected to this session."})
		c.Close(websocket.StatusPolicyViolation, "viewer busy")
		return
	}
	ip := clientIP(r)
	rl.audit.Log("tech_connected", F{"link": id, "technician": tech.Username, "tech_ip": ip})
	defer func() {
		if ls.detachTech(c) {
			rl.audit.Log("tech_disconnected", F{"link": id, "technician": tech.Username, "tech_ip": ip})
			ls.toAgent(proto.Control{Type: "viewer", Connected: false})
		}
	}()

	ls.mu.Lock()
	endsAt := ls.endsAt
	ls.mu.Unlock()
	_ = writeJSON(ls.ctx, c, F{
		"type": "session", "ends_at": endsAt.Unix(), "client_name": link.ClientName,
		"hostname": ls.host, "client_user": ls.user, "technician": link.TechDisplay,
	})
	ls.toAgent(proto.Control{Type: "viewer", Connected: true})

	tctx, tcancel := context.WithCancel(ls.ctx)
	defer tcancel()
	go keepalive(tctx, c, func() { c.CloseNow() })

	for {
		_, data, err := c.Read(ls.ctx)
		if err != nil {
			return
		}
		var m struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch {
		case m.Type == "end":
			ls.end("technician_ended")
			return
		case techToAgentAllowed[m.Type]:
			ls.toAgentRaw(data)
		}
	}
}

func (ls *liveSession) attachTech(c *websocket.Conn, user string) bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if ls.tech != nil {
		return false
	}
	ls.tech = c
	ls.techUser = user
	return true
}

func (ls *liveSession) detachTech(c *websocket.Conn) bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if ls.tech != c {
		return false
	}
	ls.tech = nil
	ls.techUser = ""
	return true
}

func (ls *liveSession) toTech(typ websocket.MessageType, data []byte) {
	ls.mu.Lock()
	t := ls.tech
	ls.mu.Unlock()
	if t == nil {
		return // no viewer: frames are dropped, the agent is told to stop capturing
	}
	wctx, cancel := context.WithTimeout(ls.ctx, writeTimeout)
	err := t.Write(wctx, typ, data)
	cancel()
	if err != nil {
		t.CloseNow()
	}
}

func (ls *liveSession) toAgent(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	ls.toAgentRaw(b)
}

func (ls *liveSession) toAgentRaw(data []byte) {
	wctx, cancel := context.WithTimeout(ls.ctx, writeTimeout)
	err := ls.agent.Write(wctx, websocket.MessageText, data)
	cancel()
	if err != nil && ls.ctx.Err() == nil {
		ls.end("agent_write_failed")
	}
}

// end closes the session exactly once: records it, tells both sides, closes.
func (ls *liveSession) end(reason string) {
	ls.endOnce.Do(func() {
		ls.mu.Lock()
		if ls.timer != nil {
			ls.timer.Stop()
		}
		active := ls.active
		tech := ls.tech
		ls.mu.Unlock()
		if active {
			ls.rl.store.EndSession(ls.id, reason)
		}
		ls.rl.remove(ls)
		// Tell both sides first (synchronous writes), then run the close
		// handshakes in parallel: Close waits for the peer, and one slow or
		// dead peer must not delay the other side's notification.
		wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if tech != nil {
			b, _ := json.Marshal(proto.Control{Type: "ended", Reason: reason})
			_ = tech.Write(wctx, websocket.MessageText, b)
		}
		b, _ := json.Marshal(proto.Control{Type: "bye", Reason: reason})
		_ = ls.agent.Write(wctx, websocket.MessageText, b)
		var wg sync.WaitGroup
		closeConn := func(c *websocket.Conn) {
			defer wg.Done()
			done := make(chan struct{})
			go func() {
				_ = c.Close(websocket.StatusNormalClosure, reason)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				c.CloseNow()
			}
		}
		wg.Add(1)
		go closeConn(ls.agent)
		if tech != nil {
			wg.Add(1)
			go closeConn(tech)
		}
		go func() {
			wg.Wait()
			ls.cancel()
		}()
	})
}
