# Contributing

Remote Assist is an attended remote support tool. Contributions must preserve the
safety properties in [SECURITY.md](SECURITY.md): attended-only access, one-time
links, enforced session time limits, the always-visible session indicator, no
persistence, and the full audit log. A change that weakens any of these will not be
accepted.

## Building

```bash
go test ./...                                   # unit and relay tests
CGO_ENABLED=0 go build -o remoteassist ./server    # server (any OS/arch)
bash deploy/build-agent.sh https://your.server  # Windows agent
```

Requires Go 1.27 or newer. The agent is Windows-only and uses Win32 syscalls
directly; it builds with `CGO_ENABLED=0` and needs no C toolchain or Windows SDK.

## Before opening a pull request

- `go vet ./...` and `go test ./...` pass.
- No secrets, credentials, certificates, or real client data in the diff.
- Security-relevant changes explain their effect on the guarantees in SECURITY.md.

## Reporting security issues

Please do not open a public issue for a vulnerability. Contact the Example Company SOC
directly, with the audit-log lines for any affected link id.
