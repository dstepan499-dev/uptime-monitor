# Uptime Monitor

Go HTTP(S) availability monitor with PostgreSQL history, a web dashboard and optional Telegram alerts.

## Configuration and startup

The server requires `DATABASE_URL`, `ADMIN_USER` and `ADMIN_PASSWORD` (at least 16 bytes). Use a unique randomly generated password. The dashboard uses browser HTTP Basic authentication; API clients use the same credentials. Never expose Basic authentication over plain HTTP outside localhost: use an HTTPS reverse proxy or VPN.

For Docker Compose, put these variables in a local `.env` file (never commit it):

- `POSTGRES_PASSWORD`: a generated PostgreSQL password.
- `DATABASE_URL`: a PostgreSQL URI pointing to `postgres:5432/monitor`, with the matching credentials. Percent-encode reserved characters in URI credentials. For the current Compose bootstrap configuration the username is `postgres`.
- `ADMIN_USER` and `ADMIN_PASSWORD`: dashboard credentials.
- Optional `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID`.

Run `docker compose up --build -d`. The dashboard is bound to `127.0.0.1:8080`; PostgreSQL is not published on the host. A reverse proxy must preserve the original `Host`, forward to the loopback port and terminate HTTPS. For non-Docker execution, export the variables and run `go run ./cmd/server` (not `go run .`). The Go server itself listens on all interfaces; restrict access with a firewall or proxy.

Changing `POSTGRES_PASSWORD` does **not** change the password of an existing database volume. Rotate existing credentials explicitly; do not delete a volume containing data. Compose still uses the bootstrap PostgreSQL superuser: production deployments should supply a separate application role with only the necessary schema/table privileges. The application currently creates its schema at startup. If PostgreSQL is outside a trusted isolated network, configure certificate-verified database TLS instead of `sslmode=disable`.

## Security behavior

- The dashboard and API require authentication; `GET /healthz` remains public and is a liveness check only.
- Mutation requests require `X-Requested-With: UptimeMonitor`. The dashboard sends this automatically. Cross-site browser requests are rejected; no cross-origin API access is enabled.
- A shared in-memory budget allows 120 protected requests per minute, including failed authentication. It is intended for a small single-admin deployment, not multi-tenant use. A reverse proxy should provide additional connection and authentication rate limits. Restarting the process resets the budget.
- JSON bodies are limited to 16 KiB. Names and URLs are limited to 255 bytes, timeout to 1–10 seconds, interval to 10–86400 seconds and log pages to 500 records.
- Only public HTTP/HTTPS targets on standard ports are supported. Private, loopback, link-local, reserved and transition address ranges are blocked at connection time; resolved addresses are pinned for dialing. Redirects are revalidated. Environment proxies are not used for monitoring requests. Existing targets are subject to the same policy.
- TLS verification is never disabled. Certificate expiry comes from the final verified HTTPS response; no expiry is displayed for an invalid certificate or final plain-HTTP response.
- All check sources share a maximum of 10 concurrent network checks. The initial check has an independent bounded context.
- Container builds exclude local secrets and the runtime uses a non-root account, read-only filesystem and no Linux capabilities.

The dashboard still uses external CDN assets and inline scripts; its CSP is therefore not a strict no-inline policy. No application-level permissions or multi-user roles are implemented. Individual monitor intervals are stored but the scheduler currently uses `CHECK_INTERVAL_SECONDS` (default 30). History retention, monitor quotas, readiness checks, and audit logging remain future work. Network egress rules are recommended as defense in depth.

## Validation

Run `go test ./...`, `go vet ./...` and `go build ./cmd/server`. Tests use local isolated HTTP servers; production public-address restrictions remain enabled in `PingWebsite`.