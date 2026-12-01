package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// hardMaxSessionMinutes is the ceiling the server enforces regardless of
// configuration. Nothing in the config can raise it.
const hardMaxSessionMinutes = 120

type Config struct {
	Listen      string       `json:"listen"`
	Domain      string       `json:"domain"`
	DataDir     string       `json:"data_dir"`
	AgentPath   string       `json:"agent_path"`
	TLS         TLSConfig    `json:"tls"`
	Branding    Branding     `json:"branding"`
	Limits      Limits       `json:"limits"`
	Technicians []Technician `json:"technicians"`
}

type TLSConfig struct {
	Mode     string `json:"mode"` // "autocert" (Let's Encrypt, TLS-ALPN-01) or "files"
	CacheDir string `json:"cache_dir"`
	Email    string `json:"email"`
	CertFile string `json:"cert_file"`
	KeyFile  string `json:"key_file"`
}

type Branding struct {
	Company      string `json:"company"`
	Product      string `json:"product"`
	PrimaryColor string `json:"primary_color"`
	AccentColor  string `json:"accent_color"`
	LogoFile     string `json:"logo_file"`
	SupportPhone string `json:"support_phone"`
	SupportEmail string `json:"support_email"`
}

type Limits struct {
	LinkTTLHours          int   `json:"link_ttl_hours"`
	MaxSessionMinutes     int   `json:"max_session_minutes"`
	DefaultSessionMinutes int   `json:"default_session_minutes"`
	DurationOptions       []int `json:"duration_options"`
	ConsentTimeoutMinutes int   `json:"consent_timeout_minutes"`
	TechSessionHours      int   `json:"tech_session_hours"`
	LoginMaxFailures      int   `json:"login_max_failures"`
	LoginLockMinutes      int   `json:"login_lock_minutes"`
}

type Technician struct {
	Username     string `json:"username"`
	DisplayName  string `json:"display_name"`
	PasswordHash string `json:"password_hash"`
	Disabled     bool   `json:"disabled,omitempty"`
}

var (
	reHostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	reColor    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	reUsername = regexp.MustCompile(`^[a-z0-9._-]{2,32}$`)
)

func defaultConfig() *Config {
	return &Config{
		Listen:  ":443",
		DataDir: "/var/lib/remoteassist",
		TLS:     TLSConfig{Mode: "autocert"},
		Branding: Branding{
			Company:      "Example Company",
			Product:      "Remote Assist",
			PrimaryColor: "#0b2a4a",
			AccentColor:  "#1e88e5",
		},
		Limits: Limits{
			LinkTTLHours:          24,
			MaxSessionMinutes:     120,
			DefaultSessionMinutes: 120,
			DurationOptions:       []int{15, 30, 60, 120},
			ConsentTimeoutMinutes: 5,
			TechSessionHours:      12,
			LoginMaxFailures:      5,
			LoginLockMinutes:      15,
		},
	}
}

func loadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := defaultConfig()
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func (c *Config) validate() error {
	c.Domain = strings.ToLower(strings.TrimSpace(c.Domain))
	if !reHostname.MatchString(c.Domain) && c.Domain != "localhost" {
		return errors.New("domain must be a public hostname, e.g. support.example.com")
	}
	if c.Domain == "localhost" && c.TLS.Mode == "autocert" {
		return errors.New("localhost needs tls.mode \"files\" (see: remoteassist gen-dev-cert)")
	}
	if c.Listen == "" {
		c.Listen = ":443"
	}
	if c.DataDir == "" {
		return errors.New("data_dir is required")
	}
	if c.AgentPath == "" {
		c.AgentPath = filepath.Join(c.DataDir, "agent", "RemoteAssist.exe")
	}
	switch c.TLS.Mode {
	case "autocert":
		if c.TLS.CacheDir == "" {
			c.TLS.CacheDir = filepath.Join(c.DataDir, "autocert")
		}
	case "files":
		if c.TLS.CertFile == "" || c.TLS.KeyFile == "" {
			return errors.New("tls.cert_file and tls.key_file are required in files mode")
		}
	default:
		return errors.New(`tls.mode must be "autocert" or "files"`)
	}
	if c.Branding.Company == "" || c.Branding.Product == "" {
		return errors.New("branding.company and branding.product are required")
	}
	if !reColor.MatchString(c.Branding.PrimaryColor) || !reColor.MatchString(c.Branding.AccentColor) {
		return errors.New("branding colours must be #rrggbb")
	}
	l := &c.Limits
	if l.LinkTTLHours < 1 || l.LinkTTLHours > 72 {
		return errors.New("limits.link_ttl_hours must be 1..72")
	}
	if l.MaxSessionMinutes < 5 || l.MaxSessionMinutes > hardMaxSessionMinutes {
		return fmt.Errorf("limits.max_session_minutes must be 5..%d", hardMaxSessionMinutes)
	}
	if len(l.DurationOptions) == 0 {
		return errors.New("limits.duration_options must not be empty")
	}
	opts := l.DurationOptions[:0]
	for _, o := range l.DurationOptions {
		if o >= 5 && o <= l.MaxSessionMinutes {
			opts = append(opts, o)
		}
	}
	if len(opts) == 0 {
		return errors.New("limits.duration_options has no value within max_session_minutes")
	}
	sort.Ints(opts)
	l.DurationOptions = opts
	if l.DefaultSessionMinutes > l.MaxSessionMinutes || !containsInt(opts, l.DefaultSessionMinutes) {
		l.DefaultSessionMinutes = opts[len(opts)-1]
	}
	if l.ConsentTimeoutMinutes < 1 || l.ConsentTimeoutMinutes > 30 {
		return errors.New("limits.consent_timeout_minutes must be 1..30")
	}
	if l.TechSessionHours < 1 || l.TechSessionHours > 72 {
		return errors.New("limits.tech_session_hours must be 1..72")
	}
	if l.LoginMaxFailures < 1 {
		l.LoginMaxFailures = 5
	}
	if l.LoginLockMinutes < 1 {
		l.LoginLockMinutes = 15
	}
	seen := map[string]bool{}
	for i := range c.Technicians {
		t := &c.Technicians[i]
		t.Username = strings.ToLower(strings.TrimSpace(t.Username))
		if !reUsername.MatchString(t.Username) {
			return fmt.Errorf("technician %q: username must match %s", t.Username, reUsername)
		}
		if seen[t.Username] {
			return fmt.Errorf("technician %q listed twice", t.Username)
		}
		seen[t.Username] = true
		if t.DisplayName == "" {
			t.DisplayName = t.Username
		}
		if !strings.HasPrefix(t.PasswordHash, "$2") {
			return fmt.Errorf("technician %q: password_hash must be a bcrypt hash (run: remoteassist hash-password)", t.Username)
		}
	}
	return nil
}

func containsInt(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func (c *Config) publicURL() string { return "https://" + c.Domain }

func (c *Config) technician(username string) *Technician {
	for i := range c.Technicians {
		if c.Technicians[i].Username == username {
			return &c.Technicians[i]
		}
	}
	return nil
}
