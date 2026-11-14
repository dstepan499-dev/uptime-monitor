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
HISTORY_RETENTION_DAYS=90
SCHEDULER_POLL_SECONDS=1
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

The dashboard supports English and Russian. Use the **EN / RU** selector in the header; the choice is saved in browser local storage. On first visit, Russian browser locales select Russian and other locales select English. If local storage is blocked, switching still works for the current page. Dates and numbers follow the selected locale. Switching languages does not reload data or reset forms and in-flight checks. User names, URLs, and unknown technical error details are not translated; server logs and Telegram messages remain in English.

- **Add website** creates an active monitor and starts an initial check. Only monitor websites you are authorized to check.
- **Refresh / Обновить** reloads saved data from the API; it does not run new website checks. It shows a busy indicator, prevents overlapping refresh requests, and displays the last successful refresh time. HTTP/network errors and the 15-second request timeout are shown without clearing the previously loaded table.
- **Lightning / Проверить сейчас** runs an immediate check for that website, saves its result, and reloads the table. The button is disabled while running and displays a spinner; a status message shows the result or request error.
- **Chart / История** displays an interactive SVG response-time graph and table for the latest 50 saved checks, not a fixed daily/weekly period. Successful checks form the line; failures break it and appear in a separate bottom lane, not as successful 0 ms responses. Select points with a mouse/touch or use Tab, arrow keys, Home/End and Enter/Space. Details include time, result, response time, HTTP code and available error information.
- **Trash / Удалить** opens a confirmation naming the website and warning that its history will be permanently deleted. Cancel receives initial focus. During deletion, duplicate requests and conflicting actions for that website are blocked; errors remain in the dialog.

Adding a website blocks duplicate submissions and closing the form during submission. Errors appear in the form without clearing entered values. Operation feedback distinguishes progress, success and failure without browser alerts. Refresh keeps a stable label and only rotates its icon for requests longer than 200 ms. A failed first load explicitly reports that no data is available; later failures preserve the last successful refresh timestamp and previously loaded data.

The dashboard schedules its next reload 15 seconds after the current reload finishes. A countdown and progress bar show the remaining time; manual refresh restarts this cycle. Automatic reloads pause in hidden tabs; returning to an overdue tab triggers one reload, not a burst of missed requests. Each active website uses its own `interval_seconds` (10–86400 seconds, default 60). The scheduler polls every `SCHEDULER_POLL_SECONDS` (default 1, allowed 1–60); this is scheduling resolution, not a global website interval. The old `CHECK_INTERVAL_SECONDS` setting is no longer used. Existing monitors immediately use their stored intervals after upgrading.

Intervals are measured from completion of the last saved check, including manual checks. Never-checked and overdue sites are eligible immediately; missed checks are not replayed. At most ten checks run concurrently, and a site cannot be checked concurrently by manual and scheduled sources in the same process. Busy manual requests return a result explaining that a check is already running. Scheduling can be delayed by polling resolution or capacity. Run only one application instance: scheduling claims are process-local.

The response-time column is an average over retained history, not the most recent check. Uptime is the percentage of successful retained checks (including manual checks), not a time-weighted availability measurement. Monitors without retained checks or available statistics display `—`, not 100% or 0 ms. The average uptime card is the unweighted mean of available per-site percentages, including paused monitors with history and excluding sites without statistics. HTTP statuses from 200 through 399 are considered successful. Sites without a recorded check have a neutral **Not checked yet** status and do not increase the Offline counter. Last-check timestamps are shown for checked sites.

SSL expiry uses exact time thresholds: green above 30 days, yellow from 7 through 30 days, red below 7 days, and **Expired** once the expiry time is reached. Less than a day is labeled explicitly. Missing or invalid dates display neutral **No data**, not proof of validity or invalidity. Certificate information comes from the last saved check, not live TLS validation.

Action buttons have localized tooltips on hover and keyboard focus. A short Online pulse indicates a newly received successful result for a previously displayed monitor; initial loading and language changes do not restart it. Reduced-motion preferences disable motion effects. Native modal dialogs contain focus, block background interaction and scrolling, support Escape when not submitting, and restore focus on close. History also closes when both press and release occur outside its panel; dragging a text selection outside does not close it. Use a modern browser supporting the HTML `dialog` element.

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

## Pausing monitoring

Use the pause/play button beside a website to pause or resume automatic checks without deleting its settings or history. Paused websites have a neutral status and a separate counter; they are excluded from UP/DOWN totals. Historical uptime and response statistics still include their retained checks.

Manual checks remain available while paused and do not resume automatic monitoring or send Telegram alerts. An automatic check already running when paused may finish and save its result. Pausing also stops automatic SSL expiry checks, so certificate information may become stale. Normal history retention still applies.

The state is stored in the existing `is_active` database column and survives restarts; no new migration is required. Resume uses the normal scheduler and stored interval. The first check after a state change establishes a fresh UP/DOWN notification baseline instead of reporting changes across an unobserved gap. SSL expiry warnings may be sent again after resuming.

API: `PATCH /api/v1/websites/{id}/monitoring` with `Content-Type: application/json`, `X-Requested-With: UptimeMonitor`, existing authentication, and body `{"is_active":false}` (pause) or `{"is_active":true}` (resume). Only scheduling state is updated. Missing sites return 404.

## Maintenance and backups

### Applying this update

The current dashboard update adds dialogs, mutation feedback, SSL/status indicators, an automatic-refresh countdown and a response-time graph. It requires no new database migration or API configuration. Installations upgrading from before individual scheduling, retention and the EN / RU dashboard should also review the configuration steps below. Before updating an existing installation:

1. Back up the database using the commands below and store a copy off-server.
2. Remove the obsolete `CHECK_INTERVAL_SECONDS` setting from your local `.env`. Add `SCHEDULER_POLL_SECONDS=1` and `HISTORY_RETENTION_DAYS=90` (or `0` to leave history untouched). Local `.env` files are not tracked or updated by Git. Keep only one `DATABASE_URL` entry, using the `postgres` hostname for Compose.
3. Pull the current branch, validate Compose, and rebuild/recreate the API:

   ```sh
   git pull --ff-only
   docker compose config --quiet
   docker compose up --build -d api
   docker compose logs --tail=100 api
   ```

4. Confirm `/healthz` responds, sign in to the dashboard, and verify the language selector and new check history. Existing monitors now use their stored intervals rather than the previous global interval.

**Refreshing the browser is not enough to apply source changes.** `dashboard.html` is embedded in the Go binary using `go:embed`. Rebuild the image and recreate the container; `docker compose restart api` alone does not rebuild it. After deployment, use Ctrl+F5 if the browser still displays an older page.

Retention runs immediately on startup. To postpone deletion, set `HISTORY_RETENTION_DAYS=0` before recreating the API. Schema initialization errors now stop startup instead of allowing a partially functional service to run; inspect the API logs if startup fails.

### Routine operations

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

For Windows PowerShell, avoid redirecting a binary `pg_dump -Fc` stream through PowerShell. Create the dump inside the database container, then copy it to a protected directory outside the repository:

```powershell
$backupDir = Join-Path $HOME 'uptime-monitor-backups'
New-Item -ItemType Directory -Path $backupDir -Force | Out-Null
$backup = Join-Path $backupDir ("monitor-" + (Get-Date -Format 'yyyyMMdd-HHmmss') + '.dump')
docker compose exec -T postgres pg_dump -U postgres -d monitor -Fc -f /tmp/monitor-backup.dump
if ($LASTEXITCODE -ne 0) { throw 'Database backup failed' }
docker compose cp postgres:/tmp/monitor-backup.dump $backup
if ($LASTEXITCODE -ne 0) { throw 'Backup copy failed' }
docker compose exec -T postgres pg_restore --list /tmp/monitor-backup.dump
if ($LASTEXITCODE -ne 0) { throw 'Backup archive could not be read' }
```

Listing the archive checks readability, not successful restoration; test restoring to a separate database as well. Backup archives contain website details and history: restrict file access and do not commit them to Git.

### History retention

`HISTORY_RETENTION_DAYS` defaults to **90**; set it to **0** to disable cleanup. Allowed values are 0–36500; invalid configuration stops startup. Compose forwards this setting from `.env`. Cleanup runs at startup and every 24 hours, removing records strictly older than the UTC cutoff in batches of 1,000 with a two-minute limit per run. Failed or incomplete runs are logged and retried at the next scheduled run. Large backlogs may require several runs. The standalone `checked_at` index is created automatically at startup; SQL migration `000002_retention_index.up.sql` documents the same change. Index creation can delay startup on large existing databases; plan a maintenance window.

**Back up existing history before enabling retention.** Deleted details cannot be recovered without a backup. No aggregation is performed: uptime and average response time use only retained records. The latest website status and certificate information are not removed. PostgreSQL can reuse freed space, but cleanup does not necessarily shrink database files on disk.

For example, a 30-second interval adds approximately 2,880 scheduled records per day per website, plus manual checks. Watch disk usage even with retention enabled. Use an independent external check for the monitoring server itself.

## Security behavior

- The dashboard and API require authentication; `GET /healthz` remains public and is a liveness check only.
- Mutation requests require `X-Requested-With: UptimeMonitor`. The dashboard sends this automatically. Cross-site browser requests are rejected; no cross-origin API access is enabled.
- A shared in-memory budget allows 120 protected requests per minute, including failed authentication. It is intended for a small single-admin deployment, not multi-tenant use. A reverse proxy should provide additional connection and authentication rate limits. Restarting the process resets the budget.
- JSON bodies are limited to 16 KiB. Names and URLs are limited to 255 bytes, timeout to 1–10 seconds, interval to 10–86400 seconds and log pages to 500 records.
- Only public HTTP/HTTPS targets on standard ports are supported. Private, loopback, link-local, reserved and transition address ranges are blocked at connection time; resolved addresses are pinned for dialing. Redirects are revalidated. Environment proxies are not used for monitoring requests. Existing targets are subject to the same policy.
- TLS verification is never disabled. Certificate expiry comes from the final verified HTTPS response; no expiry is displayed for an invalid certificate or final plain-HTTP response.
- All check sources share a maximum of 10 concurrent network checks. The initial check has an independent bounded context.
- Container builds exclude local secrets and the runtime uses a non-root account, read-only filesystem and no Linux capabilities.

The dashboard still uses external CDN assets and inline scripts; its CSP is therefore not a strict no-inline policy. No application-level permissions or multi-user roles are implemented. Monitor quotas, readiness checks, and audit logging remain future work. Network egress rules are recommended as defense in depth.

## Validation

Dashboard logic can be tested without third-party packages using `node tests/dashboard-i18n.cjs` (Node.js 22), or `docker run --rm --mount type=bind,source="${PWD}",target=/app,readonly --workdir /app node:22-alpine node tests/dashboard-i18n.cjs`. Coverage includes localization, mutation feedback and duplicate requests, SSL thresholds and statistics, refresh scheduling, tooltips, modal lifecycle, result pulses and chart calculations/selection. These are DOM-stub unit tests, not a substitute for checking layout, native focus containment, animations and pointer/keyboard interactions in a real browser.

Run `go test ./...`, `go vet ./...` and `go build ./cmd/server`. Tests use local isolated HTTP servers; production public-address restrictions remain enabled in `PingWebsite`.

The optional repository integration test uses `TEST_DATABASE_URL` to connect to PostgreSQL and creates a session-local temporary table; it does not delete persistent history. Use a dedicated test database/account and run `go test -v ./internal/repository -run TestRetentionPostgres -count=1` with that environment variable set.