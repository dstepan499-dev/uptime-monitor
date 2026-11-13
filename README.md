# Uptime Monitor

Go HTTP(S) availability monitor with PostgreSQL history, a web dashboard and optional Telegram alerts.

## Configuration and startup

### Requirements

- Docker Engine with the Docker Compose plugin, or Docker Desktop running Linux containers.
- Git to clone and update the repository.
- Go 1.26.1 for local development and validation; a host Go installation is not required for Docker builds.
- Outbound network access to monitored public websites and, optionally, Telegram.

The server requires `DATABASE_URL`, `ADMIN_USER` and `ADMIN_PASSWORD` (at least 16 bytes). Use a unique randomly generated password. The dashboard uses browser HTTP Basic authentication; API clients use the same credentials. Never expose Basic authentication over plain HTTP outside localhost: use an HTTPS reverse proxy or VPN.

For Docker Compose, put these variables in a local `.env` file (never commit it):

- `POSTGRES_PASSWORD`: a generated PostgreSQL password.
- `DATABASE_URL`: a PostgreSQL URI pointing to `postgres:5432/monitor`, with the matching credentials. Percent-encode reserved characters in URI credentials. For the current Compose bootstrap configuration the username is `postgres`.
- `ADMIN_USER` and `ADMIN_PASSWORD`: dashboard credentials.
- Optional `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID`.

Example `.env` structure (replace every placeholder before starting):

```dotenv
POSTGRES_PASSWORD=REPLACE_WITH_RANDOM_DATABASE_PASSWORD
DATABASE_URL=postgres://postgres:REPLACE_WITH_RANDOM_DATABASE_PASSWORD@postgres:5432/monitor?sslmode=disable
ADMIN_USER=admin
ADMIN_PASSWORD=REPLACE_WITH_DIFFERENT_RANDOM_ADMIN_PASSWORD
```

Use the same database password in both database settings. Long random hexadecimal passwords avoid URI escaping issues. These settings are for a new database; do not overwrite existing credentials to reset a deployed database. Restrict access to `.env` (for example, `chmod 600 .env` on Linux).

From the repository directory:

```sh
docker compose config --quiet
docker compose up --build -d
docker compose ps
docker compose logs --tail=100 api postgres
```

Open <http://127.0.0.1:8080/> in a browser and enter `ADMIN_USER` and `ADMIN_PASSWORD` when prompted. An unauthenticated request returns `401 Authentication required`; authenticating a command-line client does not sign the browser in. If an embedded browser does not display the Basic Auth prompt, try a regular browser.

Run `docker compose up --build -d`. The dashboard is bound to `127.0.0.1:8080`; PostgreSQL is not published on the host. A reverse proxy must preserve the original `Host`, forward to the loopback port and terminate HTTPS. For non-Docker execution, export the variables and run `go run ./cmd/server` (not `go run .`). The Go server itself listens on all interfaces; restrict access with a firewall or proxy.

The application does not load `.env` itself: Compose reads it for interpolation, while a local `go run ./cmd/server` requires exported environment variables. For local execution, use a reachable database host in `DATABASE_URL`; the hostname `postgres` belongs to the Compose network.

Changing `POSTGRES_PASSWORD` does **not** change the password of an existing database volume. Rotate existing credentials explicitly; do not delete a volume containing data. Compose still uses the bootstrap PostgreSQL superuser: production deployments should supply a separate application role with only the necessary schema/table privileges. The application currently creates its schema at startup. If PostgreSQL is outside a trusted isolated network, configure certificate-verified database TLS instead of `sslmode=disable`.

## Using the dashboard

- **Add website** creates an active monitor and starts an initial check. Only monitor websites you are authorized to check.
- **Refresh / Обновить** reloads saved data from the API; it does not run new website checks. It shows a busy indicator, prevents overlapping refresh requests, and displays the last successful refresh time. HTTP/network errors and the 15-second request timeout are shown without clearing the previously loaded table.
- **Lightning / Проверить сейчас** runs an immediate check for that website, saves its result, and reloads the table. The button is disabled while running and displays a spinner; a status message shows the result or request error.
- **Chart / История** displays the latest 50 saved checks.
- **Trash / Удалить** deletes the monitor and its saved history after confirmation.

The dashboard reloads saved data automatically every 15 seconds. The scheduler uses a separate global check interval: `CHECK_INTERVAL_SECONDS`, defaulting to 30 seconds and currently set to 30 in Compose. Per-website intervals are stored but are not yet used by the scheduler.

The response-time column is an average over saved history, not the most recent check. Uptime is the percentage of successful saved checks (including manual checks), not a time-weighted availability measurement. No-history monitors currently display 100%; that is not evidence of availability. HTTP statuses from 200 through 399 are considered successful.

## Private VPS deployment

A small Ubuntu/Debian VPS with 2 vCPU, 2–4 GB RAM and 30–40 GB SSD is a reasonable starting point for a few monitors; actual capacity depends on workload and history size. Checks run from the VPS network, not the administrator's computer.

1. Install Git and Docker Engine with the Compose plugin using the official instructions for your distribution: <https://docs.docker.com/engine/install/>.
2. Configure SSH-key access and a firewall. For tunnel-only access, allow your SSH port and keep ports 8080 and 5432 closed externally. Preserve SSH access before enabling firewall rules.
3. Clone the repository into `/opt/uptime-monitor` using an account with write access to that directory. The current implementation branch is `feature/pinger`:

   ```sh
   git clone --branch feature/pinger https://github.com/dstepan499-dev/uptime-monitor.git /opt/uptime-monitor
   cd /opt/uptime-monitor
   ```

   Private repositories require authorized access, such as a read-only deploy key. Do not copy your primary private SSH key to the server.
4. Create `/opt/uptime-monitor/.env` with fresh secrets and start Compose using the commands above. Use `sudo docker` if your server account does not have Docker permissions. The existing Compose configuration automatically creates the application tables and uses a persistent PostgreSQL volume.
5. Check liveness on the server:

   ```sh
   curl --fail --show-error http://127.0.0.1:8080/healthz
   ```

   Expected response: `{"status":"ok"}`. This does not check database readiness or scheduler progress.
6. From your own computer, open an SSH tunnel (replace the username and server address):

   ```sh
   ssh -N -L 18080:127.0.0.1:8080 ubuntu@SERVER_IP
   ```

   Keep the SSH session open and visit <http://127.0.0.1:18080/>. The remote connection is encrypted by SSH; port 18080 avoids a conflict with a local instance on 8080.
7. Sign in, add an authorized public target, and verify manual checks, automatic history updates and Telegram delivery if configured. A fresh VPS has an empty database; local monitors do not transfer automatically.

For public access, use a domain and an HTTPS reverse proxy instead of publishing the plain-HTTP application port. Keep the database private. This is intended as a small single-admin deployment, not a public multi-user service.

## Maintenance and backups

Run these commands from the deployed repository directory (add `sudo` before Docker commands if needed):

```sh
# Diagnostics
docker compose ps
docker compose logs --tail=100 api postgres

# Update the currently deployed branch after taking a backup
git pull --ff-only
docker compose up --build -d api

# Stop containers while preserving the database volume
docker compose down
```

**Do not run `docker compose down -v` unless you intend to delete the database volume.** A Docker volume is not a backup.

Example manual backup on Linux, using the current Compose bootstrap database role:

```sh
cd /opt/uptime-monitor
mkdir -p /opt/uptime-monitor/backups
chmod 700 /opt/uptime-monitor/backups
(
  set -e
  umask 077
  backup="/opt/uptime-monitor/backups/monitor-$(date +%F-%H%M%S).dump"
  docker compose exec -T postgres pg_dump -U postgres -d monitor -Fc > "$backup.partial"
  mv "$backup.partial" "$backup"
)
```

Schedule backups, copy them off-server, and test restoration into a separate test database. Protect `.env` separately in a secrets manager or other secure storage. Backups stored only on the VPS do not protect against losing that VPS.

History has no automatic retention yet. At a 30-second interval, each continuously active monitor adds approximately 2,880 scheduled check records per day, plus manual checks. Watch disk usage and plan retention before long-term operation. Use an independent external check for the monitoring server itself.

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