package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"remoteassist/web"
)

type App struct {
	cfg     *Config
	store   *Store
	auth    *Auth
	relay   *Relay
	audit   *Audit
	landing *template.Template
	static  fs.FS
	brand   []byte
	csp     string
}

type ctxKey int

const techCtxKey ctxKey = 1

var reToken = regexp.MustCompile(`^[a-z2-7]{32}$`)

func newApp(cfg *Config, store *Store, auth *Auth, relay *Relay, audit *Audit) (*App, error) {
	static, err := fs.Sub(web.FS, "static")
	if err != nil {
		return nil, err
	}
	t, err := template.ParseFS(static, "landing.html")
	if err != nil {
		return nil, err
	}
	brand := fmt.Sprintf(":root{--primary:%s;--accent:%s;}\n", cfg.Branding.PrimaryColor, cfg.Branding.AccentColor)
	csp := strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self'",
		"img-src 'self' data: blob:",
		"connect-src 'self' wss://" + cfg.Domain,
		"frame-ancestors 'none'",
		"form-action 'self'",
		"base-uri 'none'",
		"object-src 'none'",
	}, "; ")
	return &App{cfg: cfg, store: store, auth: auth, relay: relay, audit: audit, landing: t, static: static, brand: []byte(brand), csp: csp}, nil
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.root)
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("POST /api/login", a.apiLogin)
	mux.HandleFunc("POST /api/logout", a.requireTech(a.apiLogout, false))
	mux.HandleFunc("GET /api/me", a.requireTech(a.apiMe, false))
	mux.HandleFunc("GET /api/branding", a.apiBranding)
	mux.HandleFunc("GET /api/links", a.requireTech(a.apiListLinks, false))
	mux.HandleFunc("POST /api/links", a.requireTech(a.apiCreateLink, false))
	mux.HandleFunc("GET /api/links/{id}", a.requireTech(a.apiGetLink, false))
	mux.HandleFunc("POST /api/links/{id}/revoke", a.requireTech(a.apiRevokeLink, false))
	mux.HandleFunc("POST /api/links/{id}/end", a.requireTech(a.apiEndSession, false))
	mux.HandleFunc("GET /console", a.requireTech(a.page("console.html"), true))
	mux.HandleFunc("GET /viewer", a.requireTech(a.page("viewer.html"), true))
	mux.HandleFunc("GET /ws/tech", a.requireTech(a.relay.handleTech, false))
	mux.HandleFunc("GET /ws/agent", a.relay.handleAgent)
	mux.HandleFunc("GET /j/{token}", a.landingPage)
	mux.HandleFunc("GET /d/{token}", a.download)
	mux.HandleFunc("GET /static/{file...}", a.staticFile)
	mux.HandleFunc("GET /branding.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Write(a.brand)
	})
	mux.HandleFunc("GET /logo", a.logo)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "ok\n")
	})
	return a.secureHeaders(mux)
}

// ---- middleware ----

func (a *App) secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		h.Set("Content-Security-Policy", a.csp)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/d/") || strings.HasPrefix(r.URL.Path, "/j/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects cross-site requests. Browsers always send Origin on
// POST and on WebSocket upgrades, so a missing header is treated as foreign.
func (a *App) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	host := r.Host
	return strings.EqualFold(origin, "https://"+host) || strings.EqualFold(origin, "https://"+a.cfg.Domain)
}

func (a *App) requireTech(next http.HandlerFunc, page bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var ts *techSession
		if c, err := r.Cookie(cookieName); err == nil {
			ts = a.auth.Get(c.Value)
		}
		if ts == nil {
			if page {
				http.Redirect(w, r, "/login", http.StatusFound)
			} else {
				jsonError(w, http.StatusUnauthorized, "not signed in")
			}
			return
		}
		if r.Method != http.MethodGet || strings.HasPrefix(r.URL.Path, "/ws/") {
			if !a.sameOrigin(r) {
				jsonError(w, http.StatusForbidden, "cross-origin request refused")
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), techCtxKey, ts)))
	}
}

func techFrom(r *http.Request) *techSession {
	ts, _ := r.Context().Value(techCtxKey).(*techSession)
	return ts
}

// ---- pages ----

func (a *App) root(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil && a.auth.Get(c.Value) != nil {
		http.Redirect(w, r, "/console", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/login", http.StatusFound)
}

func (a *App) loginPage(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil && a.auth.Get(c.Value) != nil {
		http.Redirect(w, r, "/console", http.StatusFound)
		return
	}
	a.serveStatic(w, r, "login.html")
}

func (a *App) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		a.serveStatic(w, r, name)
	}
}

func (a *App) staticFile(w http.ResponseWriter, r *http.Request) {
	name := path.Clean(r.PathValue("file"))
	if name == "landing.html" || strings.HasSuffix(name, ".html") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	a.serveStatic(w, r, name)
}

func (a *App) serveStatic(w http.ResponseWriter, r *http.Request, name string) {
	f, err := a.static.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "read error", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func (a *App) logo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=3600")
	if a.cfg.Branding.LogoFile != "" {
		if f, err := os.Open(a.cfg.Branding.LogoFile); err == nil {
			defer f.Close()
			if st, err := f.Stat(); err == nil {
				http.ServeContent(w, r, a.cfg.Branding.LogoFile, st.ModTime(), f)
				return
			}
		}
	}
	a.serveStatic(w, r, "logo.svg")
}

type landingData struct {
	Valid      bool
	Company    string
	Product    string
	Technician string
	ClientName string
	Code       string
	DownloadURL string
	ExpiresAt  string
	MaxMinutes int
	Phone      string
	Email      string
}

func (a *App) landingPage(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	d := landingData{Company: a.cfg.Branding.Company, Product: a.cfg.Branding.Product, MaxMinutes: a.cfg.Limits.MaxSessionMinutes, Phone: a.cfg.Branding.SupportPhone, Email: a.cfg.Branding.SupportEmail}
	var link *Link
	if reToken.MatchString(token) {
		link = a.store.ByToken(token)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if link == nil || !link.State.unused() || time.Now().After(link.ExpiresAt) {
		w.WriteHeader(http.StatusGone)
		_ = a.landing.Execute(w, d)
		return
	}
	d.Valid = true
	d.Technician = link.TechDisplay
	d.ClientName = link.ClientName
	d.Code = formatCode(link.Code)
	d.DownloadURL = "/d/" + link.Token
	d.ExpiresAt = link.ExpiresAt.UTC().Format("2 Jan 2006 15:04 MST")
	_ = a.landing.Execute(w, d)
}

func (a *App) download(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	var link *Link
	if reToken.MatchString(token) {
		link = a.store.ByToken(token)
	}
	if link == nil || !link.State.unused() || time.Now().After(link.ExpiresAt) {
		http.Error(w, "This support link is no longer valid. Ask your technician for a new one.", http.StatusGone)
		return
	}
	f, err := os.Open(a.cfg.AgentPath)
	if err != nil {
		log.Printf("download: agent exe: %v", err)
		http.Error(w, "The support program is not available right now.", http.StatusServiceUnavailable)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, "The support program is not available right now.", http.StatusServiceUnavailable)
		return
	}
	if _, err := a.store.MarkDownloaded(link.ID, F{"client_ip": clientIP(r), "user_agent": truncate(r.UserAgent(), 200)}); err != nil {
		http.Error(w, "This support link is no longer valid.", http.StatusGone)
		return
	}
	name := "RemoteAssist-" + link.Token + ".exe"
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, st.ModTime(), f)
}

// ---- API ----

type linkView struct {
	ID              string    `json:"id"`
	ClientName      string    `json:"client_name"`
	Note            string    `json:"note,omitempty"`
	Technician      string    `json:"technician"`
	State           LinkState `json:"state"`
	CreatedAt       time.Time `json:"created_at"`
	ExpiresAt       time.Time `json:"expires_at"`
	URL             string    `json:"url,omitempty"`
	Code            string    `json:"code,omitempty"`
	Downloads       int       `json:"downloads"`
	Session         *Session  `json:"session,omitempty"`
	EndReason       string    `json:"end_reason,omitempty"`
	ViewerConnected bool      `json:"viewer_connected"`
}

func (a *App) view(l *Link) linkView {
	v := linkView{
		ID: l.ID, ClientName: l.ClientName, Note: l.Note, Technician: l.TechDisplay, State: l.State,
		CreatedAt: l.CreatedAt, ExpiresAt: l.ExpiresAt, Downloads: l.Downloads, Session: l.Session, EndReason: l.EndReason,
	}
	if l.State.unused() {
		v.URL = a.cfg.publicURL() + "/j/" + l.Token
		v.Code = formatCode(l.Code)
	}
	if l.State == StateActive {
		v.ViewerConnected = a.relay.ViewerConnected(l.ID)
	}
	return v
}

func (a *App) apiBranding(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, F{
		"company": a.cfg.Branding.Company, "product": a.cfg.Branding.Product, "domain": a.cfg.Domain,
		"max_minutes": a.cfg.Limits.MaxSessionMinutes, "default_minutes": a.cfg.Limits.DefaultSessionMinutes,
		"duration_options": a.cfg.Limits.DurationOptions, "link_ttl_hours": a.cfg.Limits.LinkTTLHours,
		"version": serverVersion,
	})
}

func (a *App) apiLogin(w http.ResponseWriter, r *http.Request) {
	if !a.sameOrigin(r) {
		jsonError(w, http.StatusForbidden, "cross-origin request refused")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "bad request")
		return
	}
	ip := clientIP(r)
	if blocked, rem := a.auth.limiter.Blocked(ip); blocked {
		jsonError(w, http.StatusTooManyRequests, fmt.Sprintf("Too many failed sign-ins. Try again in %d minutes.", int(rem.Minutes())+1))
		return
	}
	username := strings.ToLower(strings.TrimSpace(req.Username))
	t, ok := a.auth.Login(username, req.Password)
	if !ok {
		a.auth.limiter.Fail(ip)
		a.audit.Log("login_failed", F{"username": truncate(username, 64), "tech_ip": ip})
		time.Sleep(300 * time.Millisecond)
		jsonError(w, http.StatusUnauthorized, "Invalid username or password.")
		return
	}
	a.auth.limiter.Reset(ip)
	id := a.auth.NewSession(t)
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: id, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: a.cfg.Limits.TechSessionHours * 3600,
	})
	a.audit.Log("login_ok", F{"technician": t.Username, "tech_ip": ip})
	jsonOK(w, F{"username": t.Username, "display_name": t.DisplayName})
}

func (a *App) apiLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		a.auth.Delete(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	a.audit.Log("logout", F{"technician": techFrom(r).Username, "tech_ip": clientIP(r)})
	jsonOK(w, F{"ok": true})
}

func (a *App) apiMe(w http.ResponseWriter, r *http.Request) {
	t := techFrom(r)
	jsonOK(w, F{"username": t.Username, "display_name": t.Display})
}

func (a *App) apiListLinks(w http.ResponseWriter, r *http.Request) {
	t := techFrom(r)
	links := a.store.ListFor(t.Username, 300)
	out := make([]linkView, 0, len(links))
	for _, l := range links {
		out = append(out, a.view(l))
	}
	jsonOK(w, F{"links": out, "now": time.Now().Unix()})
}

func (a *App) apiCreateLink(w http.ResponseWriter, r *http.Request) {
	t := techFrom(r)
	var req struct {
		ClientName string `json:"client_name"`
		Note       string `json:"note"`
	}
	if err := readBody(w, r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "bad request")
		return
	}
	req.ClientName = cleanText(req.ClientName, 80)
	req.Note = cleanText(req.Note, 500)
	if req.ClientName == "" {
		jsonError(w, http.StatusBadRequest, "client name is required")
		return
	}
	tech := a.cfg.technician(t.Username)
	if tech == nil {
		jsonError(w, http.StatusUnauthorized, "unknown technician")
		return
	}
	l, err := a.store.Create(tech, req.ClientName, req.Note, time.Duration(a.cfg.Limits.LinkTTLHours)*time.Hour)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "could not save link")
		return
	}
	jsonOK(w, a.view(l))
}

func (a *App) ownLink(w http.ResponseWriter, r *http.Request) *Link {
	l := a.store.Get(r.PathValue("id"))
	if l == nil || l.Technician != techFrom(r).Username {
		jsonError(w, http.StatusNotFound, "link not found")
		return nil
	}
	return l
}

func (a *App) apiGetLink(w http.ResponseWriter, r *http.Request) {
	if l := a.ownLink(w, r); l != nil {
		jsonOK(w, a.view(l))
	}
}

func (a *App) apiRevokeLink(w http.ResponseWriter, r *http.Request) {
	l := a.ownLink(w, r)
	if l == nil {
		return
	}
	if err := a.store.Revoke(l.ID, techFrom(r).Username); err != nil {
		jsonError(w, http.StatusConflict, "only unused links can be revoked")
		return
	}
	jsonOK(w, a.view(a.store.Get(l.ID)))
}

func (a *App) apiEndSession(w http.ResponseWriter, r *http.Request) {
	l := a.ownLink(w, r)
	if l == nil {
		return
	}
	if !a.relay.End(l.ID, "technician_ended") {
		jsonError(w, http.StatusConflict, "no active session")
		return
	}
	jsonOK(w, a.view(a.store.Get(l.ID)))
}

// ---- small helpers ----

func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data")
	}
	return nil
}

func jsonOK(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(F{"error": msg})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// cleanText trims, drops control characters and caps the length in runes.
func cleanText(s string, max int) string {
	s = strings.TrimSpace(s)
	var sb strings.Builder
	n := 0
	for _, r := range s {
		if r == utf8.RuneError || (r < 0x20 && r != '\n') || r == 0x7f {
			continue
		}
		if n >= max {
			break
		}
		sb.WriteRune(r)
		n++
	}
	return strings.TrimSpace(sb.String())
}
