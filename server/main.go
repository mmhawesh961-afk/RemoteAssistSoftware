// remoteassist is the relay server for the Remote Assist attended remote support tool.
//
// It serves the technician console, the branded client landing pages, the
// agent download and the two WebSocket relays, all on one TLS port.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"
)

const serverVersion = "1.0.0"

func main() {
	log.SetFlags(0) // journald adds timestamps
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "hash-password":
			err = hashPasswordCmd()
		case "gen-dev-cert":
			err = genDevCertCmd(os.Args[2:])
		case "version":
			fmt.Println("remoteassist", serverVersion)
		default:
			goto serve
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
serve:
	cfgPath := flag.String("config", "/etc/remoteassist/config.json", "path to the JSON config file")
	check := flag.Bool("check", false, "validate the config and exit")
	flag.Parse()

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if *check {
		fmt.Println("config OK")
		return
	}
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		log.Fatalf("data dir: %v", err)
	}
	if _, err := os.Stat(cfg.AgentPath); err != nil {
		log.Printf("warning: agent exe not found at %s (downloads will fail until it is built)", cfg.AgentPath)
	}
	if len(cfg.Technicians) == 0 {
		log.Printf("warning: no technicians configured; nobody can log in")
	}

	audit, err := openAudit(filepath.Join(cfg.DataDir, "audit.log"))
	if err != nil {
		log.Fatalf("audit log: %v", err)
	}
	store, err := openStore(filepath.Join(cfg.DataDir, "links.json"), audit)
	if err != nil {
		log.Fatalf("link store: %v", err)
	}
	auth := newAuth(cfg)
	relay := newRelay(cfg, store, audit)
	app, err := newApp(cfg, store, auth, relay, audit)
	if err != nil {
		log.Fatalf("app: %v", err)
	}

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		// HTTP/1.1 only: WebSocket upgrades need it and h2 buys nothing here.
		NextProtos: []string{"http/1.1"},
	}
	certFile, keyFile := "", ""
	switch cfg.TLS.Mode {
	case "autocert":
		if err := os.MkdirAll(cfg.TLS.CacheDir, 0o700); err != nil {
			log.Fatalf("autocert cache: %v", err)
		}
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(cfg.Domain),
			Cache:      autocert.DirCache(cfg.TLS.CacheDir),
			Email:      cfg.TLS.Email,
		}
		tlsCfg.GetCertificate = m.GetCertificate
		tlsCfg.NextProtos = append(tlsCfg.NextProtos, acme.ALPNProto)
	case "files":
		certFile, keyFile = cfg.TLS.CertFile, cfg.TLS.KeyFile
	}

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           app.routes(),
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          log.New(filterTLSNoise{}, "http: ", 0),
	}

	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				store.Sweep(now)
			}
		}
	}()
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		log.Printf("shutting down")
		close(stop)
		relay.Shutdown("server_shutdown")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	audit.Log("server_started", F{"version": serverVersion, "domain": cfg.Domain, "listen": cfg.Listen, "tls_mode": cfg.TLS.Mode})
	log.Printf("remoteassist %s listening on %s for %s (tls: %s)", serverVersion, cfg.Listen, cfg.publicURL(), cfg.TLS.Mode)
	err = srv.ListenAndServeTLS(certFile, keyFile)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("listen: %v", err)
	}
	audit.Log("server_stopped", F{})
	_ = audit.Close()
}

// filterTLSNoise drops the handshake errors internet scanners generate all day.
type filterTLSNoise struct{}

func (filterTLSNoise) Write(p []byte) (int, error) {
	s := string(p)
	if strings.Contains(s, "TLS handshake error") {
		return len(p), nil
	}
	log.Print(strings.TrimSpace(s))
	return len(p), nil
}

func hashPasswordCmd() error {
	read := func(prompt string) ([]byte, error) {
		fmt.Fprint(os.Stderr, prompt)
		if term.IsTerminal(int(os.Stdin.Fd())) {
			b, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			return b, err
		}
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return nil, err
		}
		return []byte(strings.TrimRight(line, "\r\n")), nil
	}
	p1, err := read("Password: ")
	if err != nil {
		return err
	}
	if len(p1) < 12 {
		return errors.New("use at least 12 characters")
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		p2, err := read("Repeat: ")
		if err != nil {
			return err
		}
		if !bytes.Equal(p1, p2) {
			return errors.New("passwords do not match")
		}
	}
	h, err := bcrypt.GenerateFromPassword(p1, 12)
	if err != nil {
		return err
	}
	fmt.Println(string(h))
	return nil
}
