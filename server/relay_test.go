package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/bcrypt"

	"remoteassist/proto"
)

const testPassword = "correct horse battery staple"

type testEnv struct {
	t      *testing.T
	app    *App
	srv    *httptest.Server
	cookie string
	origin string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	cfg := defaultConfig()
	cfg.Domain = "localhost"
	cfg.TLS = TLSConfig{Mode: "files", CertFile: "x", KeyFile: "x"}
	cfg.DataDir = dir
	cfg.AgentPath = filepath.Join(dir, "agent.exe")
	cfg.Limits.ConsentTimeoutMinutes = 1
	cfg.Technicians = []Technician{{Username: "ali", DisplayName: "Ali", PasswordHash: string(hash)}}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.AgentPath, []byte("MZ fake agent"), 0o644); err != nil {
		t.Fatal(err)
	}
	audit, err := openAudit(filepath.Join(dir, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := openStore(filepath.Join(dir, "links.json"), audit)
	if err != nil {
		t.Fatal(err)
	}
	relay := newRelay(cfg, store, audit)
	app, err := newApp(cfg, store, newAuth(cfg), relay, audit)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.routes())
	t.Cleanup(func() {
		relay.Shutdown("test_end")
		srv.Close()
	})
	e := &testEnv{t: t, app: app, srv: srv}
	e.origin = "https://" + strings.TrimPrefix(srv.URL, "http://")
	return e
}

func (e *testEnv) req(method, path string, body any, withCookie bool) (*http.Response, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r, _ := http.NewRequest(method, e.srv.URL+path, rd)
	r.Header.Set("Content-Type", "application/json")
	if method != http.MethodGet {
		r.Header.Set("Origin", e.origin)
	}
	if withCookie && e.cookie != "" {
		r.Header.Set("Cookie", cookieName+"="+e.cookie)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (e *testEnv) login() {
	e.t.Helper()
	resp, body := e.req("POST", "/api/login", F{"username": "ali", "password": testPassword}, false)
	if resp.StatusCode != 200 {
		e.t.Fatalf("login: %d %s", resp.StatusCode, body)
	}
	for _, c := range resp.Cookies() {
		if c.Name == cookieName {
			e.cookie = c.Value
		}
	}
	if e.cookie == "" {
		e.t.Fatal("no session cookie")
	}
}

func (e *testEnv) createLink(name string) linkView {
	e.t.Helper()
	resp, body := e.req("POST", "/api/links", F{"client_name": name, "note": "ticket 1"}, true)
	if resp.StatusCode != 200 {
		e.t.Fatalf("create link: %d %s", resp.StatusCode, body)
	}
	var v linkView
	_ = json.Unmarshal(body, &v)
	return v
}

func (e *testEnv) linkState(id string) LinkState {
	return e.app.store.Get(id).State
}

func tokenOf(v linkView) string { return v.URL[strings.LastIndex(v.URL, "/")+1:] }

func wsURL(e *testEnv, path string) string {
	return "ws://" + strings.TrimPrefix(e.srv.URL, "http://") + path
}

func (e *testEnv) dialAgent() *websocket.Conn {
	e.t.Helper()
	c, _, err := websocket.Dial(context.Background(), wsURL(e, "/ws/agent"), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { c.CloseNow() })
	return c
}

func (e *testEnv) dialTech(id string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	h.Set("Cookie", cookieName+"="+e.cookie)
	h.Set("Origin", e.origin)
	c, resp, err := websocket.Dial(context.Background(), wsURL(e, "/ws/tech?id="+id), &websocket.DialOptions{HTTPHeader: h})
	if c != nil {
		e.t.Cleanup(func() { c.CloseNow() })
	}
	return c, resp, err
}

func sendJ(t *testing.T, c *websocket.Conn, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

func recvJ(t *testing.T, c *websocket.Conn) proto.Control {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	typ, b, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("expected text, got %v", typ)
	}
	var m proto.Control
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("bad json %q: %v", b, err)
	}
	return m
}

func recvBin(t *testing.T, c *websocket.Conn) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	typ, b, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if typ != websocket.MessageBinary {
		t.Fatalf("expected binary, got %v %s", typ, b)
	}
	return b
}

// agentConsent runs hello + consent and returns the agent connection.
func (e *testEnv) agentConsent(token, code string, granted bool, minutes int) (*websocket.Conn, proto.Control) {
	e.t.Helper()
	c := e.dialAgent()
	sendJ(e.t, c, proto.Hello{Type: "hello", Token: token, Code: code, Hostname: "PC-1", User: "bob", OS: "Windows 11", Version: "test", Proto: 1})
	m := recvJ(e.t, c)
	if m.Type != "session_info" {
		return c, m
	}
	sendJ(e.t, c, proto.Consent{Type: "consent", Granted: granted, Minutes: minutes})
	return c, recvJ(e.t, c)
}

func TestFullSessionFlow(t *testing.T) {
	e := newTestEnv(t)
	e.login()
	v := e.createLink("ACME Finance")
	if v.State != StateNew || v.URL == "" || len(v.Code) != 9 {
		t.Fatalf("bad link view: %+v", v)
	}
	token := tokenOf(v)

	// landing + download
	resp, body := e.req("GET", "/j/"+token, nil, false)
	if resp.StatusCode != 200 || !strings.Contains(string(body), v.Code) || !strings.Contains(string(body), "Ali") {
		t.Fatalf("landing: %d", resp.StatusCode)
	}
	resp, body = e.req("GET", "/d/"+token, nil, false)
	if resp.StatusCode != 200 || string(body) != "MZ fake agent" {
		t.Fatalf("download: %d %q", resp.StatusCode, body)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "RemoteAssist-"+token+".exe") {
		t.Fatalf("content-disposition: %s", cd)
	}
	if e.linkState(v.ID) != StateDownloaded {
		t.Fatalf("state after download: %s", e.linkState(v.ID))
	}

	// agent connects and the client grants 15 minutes
	agent, start := e.agentConsent(token, "", true, 15)
	if start.Type != "session_start" {
		t.Fatalf("expected session_start, got %+v", start)
	}
	if e.linkState(v.ID) != StateActive {
		t.Fatalf("state: %s", e.linkState(v.ID))
	}
	l := e.app.store.Get(v.ID)
	if l.Session == nil || l.Session.DurationMin != 15 || l.Session.ClientHost != "PC-1" {
		t.Fatalf("session: %+v", l.Session)
	}
	if d := time.Until(l.Session.EndsAt); d < 14*time.Minute || d > 15*time.Minute {
		t.Fatalf("ends_at %v from now", d)
	}

	// the download link is burned the moment a session is live
	if resp, _ := e.req("GET", "/d/"+token, nil, false); resp.StatusCode != http.StatusGone {
		t.Fatalf("download during session: %d", resp.StatusCode)
	}

	// technician viewer
	tech, _, err := e.dialTech(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m := recvJ(t, tech); m.Type != "session" {
		t.Fatalf("expected session, got %+v", m)
	}
	if m := recvJ(t, agent); m.Type != "viewer" || !m.Connected {
		t.Fatalf("expected viewer connected, got %+v", m)
	}

	// second viewer is refused
	tech2, _, err := e.dialTech(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m := recvJ(t, tech2); m.Type != "error" || m.Reason != "viewer_busy" {
		t.Fatalf("second viewer: %+v", m)
	}

	// frames flow agent -> tech, acks flow back
	frame := proto.EncodeFrame(nil, proto.FrameHeader{FrameID: 7, Width: 100, Height: 50, CursorX: -1, CursorY: -1, Keyframe: true},
		[]proto.Tile{{X: 0, Y: 0, W: 64, H: 50, JPEG: []byte("jpegdata")}})
	ctx := context.Background()
	if err := agent.Write(ctx, websocket.MessageBinary, frame); err != nil {
		t.Fatal(err)
	}
	got := recvBin(t, tech)
	if !bytes.Equal(got, frame) {
		t.Fatal("frame mismatch")
	}
	hdr, tiles, err := proto.DecodeFrame(got)
	if err != nil || hdr.FrameID != 7 || len(tiles) != 1 || string(tiles[0].JPEG) != "jpegdata" {
		t.Fatalf("decode: %v %+v", err, hdr)
	}
	sendJ(t, tech, proto.Control{Type: "evil", Message: "should be dropped"})
	sendJ(t, tech, proto.Control{Type: "ack", Frame: 7})
	if m := recvJ(t, agent); m.Type != "ack" || m.Frame != 7 {
		t.Fatalf("expected ack 7 (evil dropped), got %+v", m)
	}
	sendJ(t, tech, proto.Control{Type: "mouse", Action: "move", X: 0.5, Y: 0.5})
	if m := recvJ(t, agent); m.Type != "mouse" || m.X != 0.5 {
		t.Fatalf("expected mouse, got %+v", m)
	}

	// technician ends the session
	sendJ(t, tech, proto.Control{Type: "end"})
	if m := recvJ(t, agent); m.Type != "bye" || m.Reason != "technician_ended" {
		t.Fatalf("agent bye: %+v", m)
	}
	if m := recvJ(t, tech); m.Type != "ended" {
		t.Fatalf("tech ended: %+v", m)
	}
	waitState(t, e, v.ID, StateEnded)
	l = e.app.store.Get(v.ID)
	if l.EndReason != "technician_ended" || l.Session.EndedAt == nil {
		t.Fatalf("end record: %+v", l)
	}

	// token is burned: agent, landing, download all refuse
	_, m := e.agentConsent(token, "", true, 15)
	if m.Type != "error" || m.Reason != "link_invalid" {
		t.Fatalf("reuse: %+v", m)
	}
	if resp, _ := e.req("GET", "/j/"+token, nil, false); resp.StatusCode != http.StatusGone {
		t.Fatalf("landing after use: %d", resp.StatusCode)
	}
	if resp, _ := e.req("GET", "/d/"+token, nil, false); resp.StatusCode != http.StatusGone {
		t.Fatalf("download after use: %d", resp.StatusCode)
	}

	// audit trail
	audit, _ := os.ReadFile(filepath.Join(e.app.cfg.DataDir, "audit.log"))
	for _, ev := range []string{"login_ok", "link_created", "link_downloaded", "agent_connected", "consent_granted", "session_started", "tech_connected", "session_ended", "token_rejected"} {
		if !strings.Contains(string(audit), `"event":"`+ev+`"`) {
			t.Errorf("audit log missing %s", ev)
		}
	}
}

func waitState(t *testing.T, e *testEnv, id string, want LinkState) {
	t.Helper()
	for i := 0; i < 50; i++ {
		if e.linkState(id) == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("state %s, want %s", e.linkState(id), want)
}

func TestConsentDeniedBurnsToken(t *testing.T) {
	e := newTestEnv(t)
	e.login()
	v := e.createLink("Deny Co")
	token := tokenOf(v)
	_, m := e.agentConsent(token, "", false, 0)
	if m.Type != "bye" || m.Reason != "denied" {
		t.Fatalf("deny: %+v", m)
	}
	waitState(t, e, v.ID, StateDenied)
	_, m = e.agentConsent(token, "", true, 15)
	if m.Type != "error" {
		t.Fatalf("reuse after deny: %+v", m)
	}
}

func TestCodeFallbackAndRateLimit(t *testing.T) {
	e := newTestEnv(t)
	e.login()
	v := e.createLink("Code Co")
	// wrong codes are counted
	for i := 0; i < 3; i++ {
		_, m := e.agentConsent("", "AAAA-AAAA", true, 15)
		if m.Type != "error" {
			t.Fatalf("wrong code accepted: %+v", m)
		}
	}
	// the printed code (with dash, lower case) works
	_, m := e.agentConsent("", strings.ToLower(v.Code), true, 30)
	if m.Type != "session_start" {
		t.Fatalf("code login: %+v", m)
	}
	waitState(t, e, v.ID, StateActive)
}

func TestInvalidDurationRejected(t *testing.T) {
	e := newTestEnv(t)
	e.login()
	v := e.createLink("Greedy")
	_, m := e.agentConsent(tokenOf(v), "", true, 999)
	if m.Type != "error" || m.Reason != "invalid_duration" {
		t.Fatalf("got %+v", m)
	}
	waitState(t, e, v.ID, StateDenied)
	_, m = e.agentConsent(tokenOf(v), "", true, 45) // not in the options list either
	if m.Type != "error" {
		t.Fatalf("burned token reused: %+v", m)
	}
}

func TestTTLExpiryClosesBothSides(t *testing.T) {
	e := newTestEnv(t)
	e.login()
	v := e.createLink("TTL Co")
	agent, m := e.agentConsent(tokenOf(v), "", true, 15)
	if m.Type != "session_start" {
		t.Fatal(m)
	}
	tech, _, err := e.dialTech(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	recvJ(t, tech)  // session
	recvJ(t, agent) // viewer
	ls := e.app.relay.get(v.ID)
	ls.mu.Lock()
	ls.timer.Reset(10 * time.Millisecond) // simulate the deadline arriving
	ls.mu.Unlock()
	if m := recvJ(t, agent); m.Type != "bye" || m.Reason != "ttl_expired" {
		t.Fatalf("agent: %+v", m)
	}
	if m := recvJ(t, tech); m.Type != "ended" || m.Reason != "ttl_expired" {
		t.Fatalf("tech: %+v", m)
	}
	waitState(t, e, v.ID, StateEnded)
	if e.app.relay.get(v.ID) != nil {
		t.Fatal("live session not removed")
	}
}

func TestAgentLeavingBeforeAnswerKeepsLinkUsable(t *testing.T) {
	e := newTestEnv(t)
	e.login()
	v := e.createLink("Flaky")
	c := e.dialAgent()
	sendJ(t, c, proto.Hello{Type: "hello", Token: tokenOf(v)})
	if m := recvJ(t, c); m.Type != "session_info" {
		t.Fatal(m)
	}
	waitState(t, e, v.ID, StateConnected)
	c.CloseNow()
	waitState(t, e, v.ID, StateDownloaded)
	_, m := e.agentConsent(tokenOf(v), "", true, 15)
	if m.Type != "session_start" {
		t.Fatalf("retry: %+v", m)
	}
}

func TestLinkExpiryAndRevoke(t *testing.T) {
	e := newTestEnv(t)
	e.login()
	v := e.createLink("Old")
	e.app.store.mu.Lock()
	e.app.store.links[v.ID].ExpiresAt = time.Now().Add(-time.Minute)
	e.app.store.mu.Unlock()
	e.app.store.Sweep(time.Now())
	if e.linkState(v.ID) != StateExpired {
		t.Fatalf("state %s", e.linkState(v.ID))
	}
	if resp, _ := e.req("GET", "/j/"+tokenOf(v), nil, false); resp.StatusCode != http.StatusGone {
		t.Fatalf("expired landing: %d", resp.StatusCode)
	}
	v2 := e.createLink("Revoked")
	if resp, _ := e.req("POST", "/api/links/"+v2.ID+"/revoke", F{}, true); resp.StatusCode != 200 {
		t.Fatalf("revoke: %d", resp.StatusCode)
	}
	if _, m := e.agentConsent(tokenOf(v2), "", true, 15); m.Type != "error" {
		t.Fatalf("revoked token used: %+v", m)
	}
}

func TestAuthAndOriginChecks(t *testing.T) {
	e := newTestEnv(t)
	// no cookie
	if resp, _ := e.req("GET", "/api/links", nil, false); resp.StatusCode != 401 {
		t.Fatalf("unauth: %d", resp.StatusCode)
	}
	if resp, _ := e.req("GET", "/console", nil, false); resp.StatusCode != 302 {
		t.Fatalf("console redirect: %d", resp.StatusCode)
	}
	// missing Origin on login
	r, _ := http.NewRequest("POST", e.srv.URL+"/api/login", strings.NewReader(`{"username":"ali","password":"x"}`))
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("no-origin login: %d", resp.StatusCode)
	}
	// wrong password x5 -> locked
	for i := 0; i < 5; i++ {
		if resp, _ := e.req("POST", "/api/login", F{"username": "ali", "password": "wrong"}, false); resp.StatusCode != 401 {
			t.Fatalf("attempt %d: %d", i, resp.StatusCode)
		}
	}
	if resp, _ := e.req("POST", "/api/login", F{"username": "ali", "password": testPassword}, false); resp.StatusCode != 429 {
		t.Fatalf("expected lockout, got %d", resp.StatusCode)
	}
	// security headers
	resp, _ = e.req("GET", "/login", nil, false)
	for _, h := range []string{"Content-Security-Policy", "Strict-Transport-Security", "X-Frame-Options", "X-Content-Type-Options"} {
		if resp.Header.Get(h) == "" {
			t.Errorf("missing header %s", h)
		}
	}
	// another technician cannot see the link
	e.app.auth.limiter.Reset("127.0.0.1") // lift the lockout from above
	e.login()
	v := e.createLink("Mine")
	e.app.cfg.Technicians = append(e.app.cfg.Technicians, Technician{Username: "eve", DisplayName: "Eve", PasswordHash: e.app.cfg.Technicians[0].PasswordHash})
	resp, body := e.req("POST", "/api/login", F{"username": "eve", "password": testPassword}, false)
	if resp.StatusCode != 200 {
		t.Fatalf("eve login: %d %s", resp.StatusCode, body)
	}
	for _, c := range resp.Cookies() {
		if c.Name == cookieName {
			e.cookie = c.Value
		}
	}
	if resp, _ := e.req("GET", "/api/links/"+v.ID, nil, true); resp.StatusCode != 404 {
		t.Fatalf("eve sees ali's link: %d", resp.StatusCode)
	}
}

func TestStoreRestartRecovery(t *testing.T) {
	dir := t.TempDir()
	audit, _ := openAudit(filepath.Join(dir, "audit.log"))
	path := filepath.Join(dir, "links.json")
	s, err := openStore(path, audit)
	if err != nil {
		t.Fatal(err)
	}
	tech := &Technician{Username: "ali", DisplayName: "Ali"}
	l, _ := s.Create(tech, "A", "", time.Hour)
	if _, err := s.ClaimAgent(l.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartSession(l.ID, &Session{StartedAt: time.Now(), EndsAt: time.Now().Add(time.Hour), DurationMin: 60}); err != nil {
		t.Fatal(err)
	}
	s2, err := openStore(path, audit)
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Get(l.ID)
	if got.State != StateEnded || got.EndReason != "server_restart" {
		t.Fatalf("after restart: %+v", got)
	}
}
