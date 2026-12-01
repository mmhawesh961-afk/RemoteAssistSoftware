# Remote Assist — security model

This document lists the guarantees the tool is built around, so that clients and reviewers can
check them. Each one is enforced in code; the file references point to where.

## What makes this a support tool and not a remote-access trojan

| Guarantee | How it is enforced |
|---|---|
| **No unattended access, ever.** | Every session starts with the client running the exe and clicking *Allow* on a dialog that shows the technician's name, the company, and the duration. The server will not relay a single frame or input event before that answer arrives (`server/relay.go`, consent phase). The agent has no listening socket and no way to be started remotely. |
| **One-time links.** | A link is a 160-bit random token. It is burned the moment a session starts, is denied, expires, or is revoked (`server/links.go`, `LinkState`). A burned token is refused by the landing page, the download and the agent handshake. Unused links expire after 24 h (configurable, max 72 h). The 8-character fallback code only resolves while the link is unused and is rate-limited per source IP. |
| **Session time limit.** | The client chooses 15 min–2 h in the dialog. The server rejects any value outside the configured list or above 120 minutes (`hardMaxSessionMinutes`, cannot be raised by configuration), stores the deadline, and closes the relay when it arrives. The agent runs its own timer from the same answer and exits on its own, so a compromised or absent server cannot extend a session. |
| **Always-visible indicator.** | During the session an always-on-top banner shows "<Technician> from <Company> is connected · ends at HH:MM" with an *End session* button. Closing the banner ends the session (`agent/dialogs.go`). |
| **No persistence.** | The agent is a single portable exe that runs as the signed-in user. It creates no service, scheduled task, run key, file or registry entry; it does not copy itself; it requests no elevation (`asInvoker`). When the session ends the process exits and the token is dead server-side, so the file is inert. Deleting it is optional. |
| **Client keeps control.** | Technician input is injected with `SendInput` like any other device; the client's own mouse and keyboard are never blocked (`agent/input.go`). The client can close the banner at any moment. |
| **No hiding, no evasion.** | Visible windows, a normal process name, a version resource that names the company, no anti-debugging, no AV tricks, no privilege escalation. The exe cannot see UAC prompts or the lock screen because it runs unelevated (Windows UIPI). |
| **Full audit trail.** | `audit.log` (JSON lines) records link creation, download (IP, user agent), agent connection (IP, hostname, Windows user, OS), consent granted/denied with minutes, session start/end with reason and duration, technician connect/disconnect, link expiry/revocation, logins and failed logins. |

## Transport and server hardening

* Single port, TLS only: HTTPS and WebSockets on 443. TLS 1.2+, HTTP/1.1 only. Certificates from
  Let's Encrypt via TLS-ALPN-01, so no port 80 is ever opened.
* Technician authentication: bcrypt (cost 12) password hashes in the config file; session cookie
  `__Host-ras` with `Secure`, `HttpOnly`, `SameSite=Strict`; 12 h lifetime; cleared on restart.
* Login throttling: 5 failures per source IP locks that IP for 15 minutes; a constant-time dummy
  bcrypt comparison hides whether a username exists.
* CSRF: every state-changing request and the viewer WebSocket must carry an `Origin` header equal
  to the server's own origin. The agent WebSocket accepts no browser `Origin` at all.
* Headers: `Strict-Transport-Security`, `Content-Security-Policy` (`default-src 'self'`, no inline
  scripts or styles, `frame-ancestors 'none'`), `X-Frame-Options: DENY`,
  `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`.
* Relay is strict: only an allow-list of message types crosses from technician to agent (`mouse`,
  `wheel`, `key`, `monitor`, `quality`, `ack`, `keyframe`) and from agent to technician
  (`monitors`, `info`, binary frames). Everything else is dropped. Message sizes are capped.
* One viewer per session, and only the technician who created the link can view it.
* systemd unit: dedicated unprivileged user, `CAP_NET_BIND_SERVICE` only, `NoNewPrivileges`,
  `ProtectSystem=strict` (writable only in `/var/lib/remoteassist`), `PrivateTmp`,
  `MemoryDenyWriteExecute`, seccomp `@system-service`, restricted address families.
* State files are `0600`/`0640`; the config holds only password hashes.

## What the technician can and cannot do

Can: see the chosen monitor, move the mouse, click, scroll, type; switch monitors; change picture
quality; end the session.

Cannot: connect without a fresh link and the client's click; extend a session; reconnect after the
client ended it; run anything while no technician is watching (the agent stops capturing when the
viewer disconnects); see or control UAC prompts, the lock screen or elevated windows; transfer
files; use the clipboard; hear audio; act without the always-on-top banner.

## Known limitations and residual risks

* The exe is not yet code-signed, so SmartScreen warns. Train clients to download only from a link
  sent by the technician, and sign the exe before wide use.
* A link is as secret as the channel it is sent over. Anyone with the link can download the exe,
  but still cannot start a session on a computer without a human clicking Allow there.
* The technician console is only as safe as the technicians' passwords; enable SSO/MFA when the
  Entra ID integration lands, and keep the technician list short.
* A client who leaves the consent dialog open does not grant access; after 5 minutes without an
  answer the request is treated as denied.
* Screen content and input travel through the relay server in TLS. The server never stores
  frames; it only forwards them.

## Reporting

Security issues: contact the Example Company SOC. Please include the audit-log lines for the
affected link id.
