# Remote Assist

A small, branded, **attended** remote support tool: a technician creates a one-time link, the
client downloads a portable program, reads a consent dialog that names the technician and the
company, picks how long the session may last, and clicks Allow. A banner stays on screen until the
session ends. Nothing is installed and nothing stays behind.

Everything runs over **TCP 443** (HTTPS + WebSocket). There is no other port, no agent service,
no unattended mode. See [SECURITY.md](SECURITY.md) for the safeguards and the audit trail.

Licensed under the [MIT License](LICENSE). Release builds of the agent are code-signed for free
by the [SignPath Foundation](https://signpath.org); see [SIGNING.md](SIGNING.md).

```
remoteassist/
├── server/   Go relay server (HTTPS, technician console, link store, WebSocket relay, audit log)
├── agent/    Go Windows agent (native Win32 UI, GDI capture, SendInput) — no cgo, single exe
├── proto/    message and frame definitions shared by both
├── web/      technician console, login page, client landing page (embedded in the server)
└── deploy/   systemd unit, install script, example config, build scripts
```

## How a session works

1. Technician signs in at `https://<domain>/login` and creates a link for a client. They get a
   URL (`/j/<token>`) and an 8-character fallback code.
2. The client opens the URL, reads the branded page and downloads `RemoteAssist-<token>.exe`.
   The token is in the file name, so the exe needs no configuration (browser suffixes such as
   ` (1)` are tolerated; if the name was mangled the exe asks for the code instead).
3. The exe connects to `wss://<domain>/ws/agent`, the server looks up the token and sends the
   technician's name. The **consent dialog** appears: technician, company, what will happen, a
   duration dropdown (15 m / 30 m / 1 h / 2 h), Allow / Deny.
4. On Allow the server starts the session with a hard deadline and **burns the token**. The
   technician opens the viewer from the console: screen tiles stream agent → server → browser,
   mouse/keyboard events go the other way. One viewer per session.
5. The session ends when the client closes the banner or clicks *End session*, when the
   technician ends it, or when the deadline arrives. The server closes the relay **and** the agent
   has its own local timer, so either side alone is enough. The exe exits; the link is dead.

## Requirements

* Server: Linux x86-64 (built for a RHEL 9-family host), a public DNS name pointing at it, TCP 443
  reachable from the internet. Go 1.26+ to build (the install script fetches it).
* Agent: Windows 10 1703 or later, 64-bit. Runs as the signed-in user, no admin rights.
* Technician: any current browser.

## Build

```bash
# server (Linux, static binary)
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o remoteassist ./server

# agent: the server URL is baked in at build time
bash deploy/build-agent.sh https://support.example.com dist/RemoteAssist.exe
```

On Windows: `.\deploy\build.ps1 -ServerUrl https://support.example.com`.

Optional: embed the icon, version info and manifest (per-monitor DPI, common-controls v6,
`asInvoker`) with [go-winres](https://github.com/tc-hib/go-winres):

```bash
cd agent && go run github.com/tc-hib/go-winres@latest make --in winres/winres.json
```

This writes `rsrc_windows_amd64.syso`, which `go build` picks up automatically. Without it the
agent still works (it sets DPI awareness at runtime); the controls just use the classic theme.

## Deploy (fresh server)

```bash
# on the box, from the repository root
sudo bash deploy/install.sh support.example.com admin@example.com
```

The script installs Go, creates the `remoteassist` system user, builds both binaries, writes
`/etc/remoteassist/config.json` from the example (with no technicians yet), installs the hardened
systemd unit (`deploy/remoteassist.service`: dedicated user, `CAP_NET_BIND_SERVICE` only,
`NoNewPrivileges`, `ProtectSystem=strict`, seccomp filter) and opens 443/tcp in firewalld.

**Also open 443/tcp in the cloud provider security group** (cloud console → subnet → security list → ingress rules).
Managed cloud hosts often have a second firewall at the provider; the script can only do firewalld.

The first HTTPS request triggers the Let's Encrypt certificate via TLS-ALPN-01 on port 443, so
port 80 is never needed. Certificates are cached in `/var/lib/remoteassist/autocert`. Watch
`journalctl -u remoteassist -f` the first time.

Upgrade: pull the new source, re-run the same install command. Config and data are kept.

## Configuration

`/etc/remoteassist/config.json` (see [deploy/config.example.json](deploy/config.example.json)):

| Key | Meaning |
|---|---|
| `domain` | Public hostname. Used for the certificate, links, Origin checks and the agent URL. |
| `listen` | Address to bind, default `:443`. |
| `data_dir` | Holds `links.json`, `audit.log`, `autocert/`, `agent/`. |
| `agent_path` | The exe served to clients. Rebuild it whenever `domain` changes. |
| `tls.mode` | `autocert` (Let's Encrypt) or `files` (`cert_file` + `key_file`). |
| `branding.*` | Company and product names, two colours, optional logo file (PNG/SVG), phone and e-mail shown on the client page. |
| `limits.link_ttl_hours` | Unused links expire after this (default 24, max 72). |
| `limits.max_session_minutes` | Hard cap. The server refuses anything above it and never above 120. |
| `limits.duration_options` | Choices in the consent dropdown; values above the cap are dropped. |
| `limits.consent_timeout_minutes` | Unanswered consent dialog counts as a denial after this. |
| `technicians[]` | `username`, `display_name` (shown to clients), bcrypt `password_hash`. |

Validate with `remoteassist -config /etc/remoteassist/config.json -check`. Restart after changes.

### Adding a technician

```bash
/opt/remoteassist/bin/remoteassist hash-password     # prompts twice, prints a bcrypt hash
sudo nano /etc/remoteassist/config.json           # add {"username","display_name","password_hash"}
sudo systemctl restart remoteassist
```

Usernames are lower-case `[a-z0-9._-]`, passwords at least 12 characters. Set `"disabled": true`
to lock an account without deleting it. Technician logins last `tech_session_hours` (default 12)
and are lost on restart. Entra ID SSO is planned, not implemented.

### Branding

* `branding.company` and `branding.product` appear in the console, the client page, the consent
  dialog, the session banner and the exe's version info.
* `primary_color` colours the header and the agent's session banner; `accent_color` the buttons.
* `logo_file` replaces the default shield at `/logo` (console, login, client page).
* The exe icon and version strings live in `agent/winres/` (rebuild with go-winres).
* The client page text is `web/static/landing.html`; styles in `web/static/*.css`.

## Operating

* Console: `https://<domain>/console`. Links show status, who downloaded, session countdown,
  whether a viewer is attached. *Revoke* kills an unused link; *End* stops a live session.
* Audit log: `/var/lib/remoteassist/audit.log`, one JSON object per line. Events:
  `server_started`, `login_ok`, `login_failed`, `logout`, `link_created`, `link_downloaded`,
  `agent_connected`, `consent_granted`, `consent_denied`, `session_started`, `tech_connected`,
  `tech_disconnected`, `session_ended` (with `reason` and `duration_sec`), `link_expired`,
  `link_revoked`, `token_rejected`, `agent_disconnected_before_consent`. Fields include
  technician, client name, client IP, hostname, Windows user, chosen minutes.
  Rotate it with logrotate `copytruncate`.
* `links.json` is the link store (90-day retention for finished links). Back it up with the
  audit log if you need history.
* Health: `GET /healthz` returns `ok`.

## Viewer tips

Click the screen to give it keyboard focus. Most shortcuts are forwarded; the browser keeps a few
for itself (Ctrl+W, Ctrl+T, Alt+F4). *Refresh* forces a full redraw. *Low* quality halves the
resolution for slow links. The remote cursor is drawn as a black arrow.

## Known limits (v1, by design)

* The agent runs unelevated, so it cannot see or control **UAC prompts, the lock screen or
  elevated windows** (Windows UIPI). Ask the client to handle those.
* **SmartScreen** warns about an unsigned exe, and corporate ASR policies can block it outright.
  Signing fixes both; this project signs release builds free via the SignPath Foundation
  ([SIGNING.md](SIGNING.md)). The token in the file name does not affect the signature.
* Windows only. One viewer per session. No file transfer, chat, clipboard or audio.
* Multiple monitors are supported one at a time (monitor picker in the viewer).

## Development

Local run without Let's Encrypt:

```bash
go run ./server gen-dev-cert ./dev localhost
# config: "domain": "localhost", "listen": ":8443", "tls": {"mode":"files","cert_file":"dev/dev-cert.pem","key_file":"dev/dev-key.pem"}
go run ./server -config dev/config.json
```

Tests: `go test ./...` (the relay tests spin up an in-process HTTP server; run them where that
is allowed).
