# Security Policy

## Supported Versions

OkShield is currently in pre-`v0.1.0` active development. Security fixes are applied to the latest commit on `main`:

| Version | Supported |
| --- | --- |
| `main` (pre-`v0.1.0`) | Yes |

---

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues or pull requests.**

Report vulnerabilities privately using GitHub Security Advisories:

- https://github.com/CarlosArguelloDev/okshield/security/advisories/new

Include as much of the following as you can:

- A clear description of the issue and potential impact
- Steps to reproduce or a minimal proof of concept
- Affected version (`okshield -version`), OS/arch, and Docker transport (`unix://`, `tcp://`, `https://`, `ssh://`, `npipe://`)
- Any suggested fix or mitigation

### What to Expect

- Best-effort acknowledgement within **7 days**.
- Confirmation, triage, and a fix timeline once the issue is reproduced.
- Coordinated disclosure after a fix is merged to `main` (with credit to the reporter if desired).

---

## Security Boundaries & Operator Guidance

- **Docker daemon privileges:** Access to the Docker Engine API is effectively root-equivalent on the Docker host. Grant access only to trusted operators and use `-readonly` when auditing production hosts to disable mutating TUI actions.
- **Encrypted remote transports:** Prefer `ssh://` or `https://` with mTLS (`DOCKER_TLS_VERIFY=1` and `DOCKER_CERT_PATH`) instead of unencrypted `tcp://:2375`.
- **Environment variable redaction:** OkShield masks common secret-bearing env keys (and credentialed URI values) as `KEY=***` in container details, but you should still treat terminal output and screenshots from production hosts as sensitive.
- **Untrusted log & metadata input:** OkShield strips ANSI CSI/OSC and ASCII control characters from logs, healthcheck outputs, `top` output, and environment values before rendering; please report any escape sequence or parsing bypass privately.
- **No mandatory disk writes:** OkShield operates in memory and does not persist container logs, metrics, or Docker credentials to disk.
