# Uptime Monitor

<p align="center"><b>Know when your websites go down — not just when they stop returning 200 OK.</b><br>Self-hosted HTTP(S) monitoring with content checks, SSL tracking, PostgreSQL history, and private workspaces.</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26.1-00ADD8?logo=go&amp;logoColor=white" alt="Go 1.26.1">
  <img src="https://img.shields.io/badge/Docker-ready-2496ED?logo=docker&amp;logoColor=white" alt="Docker ready">
  <img src="https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&amp;logoColor=white" alt="PostgreSQL 16">
  <img src="https://img.shields.io/badge/License-not_specified-lightgrey" alt="License not specified">
</p>

<p align="center"><img src="docs/images/dashboard.png" alt="Uptime Monitor Dashboard" width="850"></p>

## Features

- **Fast & flexible monitoring** — individual check intervals from 60 seconds, immediate manual checks, and persistent history.
- **Content matching** — required and forbidden keywords catch silent failures behind an otherwise healthy `200 OK` response.
- **Anti-flapping / failure confirmation** — up to two automatic rechecks before settling on a failed state.
- **SSL/TLS certificate tracking** — exact expiry thresholds, color-coded warnings, and explicit expired/no-data states.
- **Multi-user & guest workspaces** — seven-day cookie-based guest workspaces, email/password accounts, explicit guest imports, and owner-isolated data.
- **Security-focused architecture** — SSRF protection, DNS pinning, strict request budgets, and a non-root, read-only application container. Review the [threat model and limitations](#security-threat-model) before public deployment.
- **Bilingual UI** — built-in English / Russian localization, switched instantly without resetting forms or ongoing checks.

## Quick Start

**Start in three steps—no repository clone or host Go installation needed.** Requires Docker Engine with the Compose plugin, or Docker Desktop running Linux containers, and outbound access to monitored public websites. Image downloads and database initialization may take longer than 30 seconds.

### 1. Create `docker-compose.yml`

Save this in a new directory. It uses the prebuilt image `ghcr.io/dstepan499-dev/uptime-monitor:latest` and a private PostgreSQL 16 service:

```yaml
services:
  postgres:
    image: postgres:16-alpine
    restart: unless-stopped
    environment:
      POSTGRES_USER: postgres
      POSTGRES_PASSWORD: "${POSTGRES_PASSWORD:?Set POSTGRES_PASSWORD}"
      POSTGRES_DB: monitor
    volumes:
      - postgres-data:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U postgres -d monitor"]
      interval: 5s
      timeout: 5s
      retries: 5

  api:
    image: ghcr.io/dstepan499-dev/uptime-monitor:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      PORT: "8080"
      DATABASE_URL: "${DATABASE_URL:?Set DATABASE_URL with URL-encoded credentials}"
      COOKIE_SECURE: "${COOKIE_SECURE:-true}"
      SCHEDULER_POLL_SECONDS: "${SCHEDULER_POLL_SECONDS:-1}"
      HISTORY_RETENTION_DAYS: "${HISTORY_RETENTION_DAYS:-90}"
    read_only: true
    cap_drop:
      - ALL
    security_opt:
      - no-new-privileges:true
    depends_on:
      postgres:
        condition: service_healthy

volumes:
  postgres-data:
```

This path requires the GHCR image/tag to be published and accessible. If pulling fails because the package is unavailable or private, use the [source-build installation](#source-build-local-development) instead. A private package requires authorized registry access.

### 2. Create `.env` beside it

Replace the password placeholder **in both places** with the same generated secret before starting. Long random hexadecimal passwords avoid URI-escaping issues.

```dotenv
POSTGRES_PASSWORD=REPLACE_WITH_RANDOM_DATABASE_PASSWORD
DATABASE_URL=postgres://postgres:REPLACE_WITH_RANDOM_DATABASE_PASSWORD@postgres:5432/monitor?sslmode=disable
COOKIE_SECURE=false
```

Never commit `.env`; restrict access (for example, `chmod 600 .env` on Linux). These settings initialize a **new** database, not reset credentials on an existing volume. `COOKIE_SECURE=false` is only for local plain HTTP; use HTTPS and `COOKIE_SECURE=true` outside localhost.

### 3. Start and open the dashboard

```sh
docker compose up -d
```

Open **<http://127.0.0.1:8080>**. The first data request creates an isolated guest session; no registration is required. PostgreSQL is not published on the host, and the dashboard is loopback-bound.

Need diagnostics? Run `docker compose ps` and `docker compose logs --tail=100 api postgres`. For public access, follow [Production Deployment & VPS](#production-deployment-vps), rather than exposing the plain-HTTP application port.

## Table of Contents

- [Configuration & Environment](#configuration-environment)
  - [Environment variables](#environment-variables)
  - [Database credentials and TLS](#database-credentials-tls)
  - [Source builds and local development](#source-build-local-development)
- [Using the Dashboard](#using-the-dashboard)
  - [Dashboard actions](#dashboard-actions)
  - [Refresh and scheduling](#refresh-scheduling)
  - [Uptime, response time, and SSL](#statistics-ssl)
  - [Pausing and resuming](#pausing-resuming)
  - [Localization and accessibility](#localization-accessibility)
- [Content Checks & Failure Confirmation](#content-checks-failure-confirmation)
  - [Content matching](#content-matching)
  - [Failure confirmation](#failure-confirmation)
- [Guests, Accounts & API](#guests-accounts-api)
  - [Workspace lifecycle](#workspace-lifecycle)
  - [Account API](#account-api)
- [Security & Threat Model](#security-threat-model)
- [Production Deployment & VPS](#production-deployment-vps)
  - [Linux VPS and private access](#linux-vps-private-access)
  - [Public HTTPS reverse proxy](#https-reverse-proxy)
- [Maintenance, Backups & Upgrades](#maintenance-backups-upgrades)
  - [Routine operations and updates](#routine-operations)
  - [History retention](#history-retention)
  - [Legacy NULL-owners migration](#legacy-owners-migration)
  - [Database backup and restore](#database-backup-restore)
- [Testing & Validation](#testing-validation)
  - [Running tests and smoke checks](#running-tests-smoke-checks)

<a id="configuration-environment"></a>
## Configuration & Environment

<a id="environment-variables"></a>
### Environment variables

The application does **not** load `.env` itself. Compose reads it for interpolation and passes only variables listed in the service's `environment` block. Local `go run` execution requires exported variables.

| Variable | Default | Purpose / accepted values |
| --- | --- | --- |
| `DATABASE_URL` | Required; no default | PostgreSQL URI. In Compose, use `postgres:5432/monitor` with matching credentials; percent-encode reserved characters in URI credentials. |
| `PORT` | `8080` | HTTP listen port. Both Compose examples set it to `8080`; changing the container port also requires updating the port mapping/proxy. |
| `COOKIE_SECURE` | `true` | Secure session cookies; use `true` with HTTPS. Set `false` only for local HTTP or a private, loopback-bound HTTP SSH tunnel. Invalid boolean values stop startup. |
| `SCHEDULER_POLL_SECONDS` | `1` | Scheduler polling resolution, **not** a global check interval. Allowed: `1–60` seconds. Invalid values stop startup. |
| `HISTORY_RETENTION_DAYS` | `90` | History retention. Allowed: `0–36500`; `0` disables cleanup. Invalid values stop startup. Cleanup starts immediately at startup. |
| `LEGACY_OWNER_EMAIL` | Unset | Optional, paired with `LEGACY_OWNER_PASSWORD`, to claim NULL-owned legacy monitors. Must be a new, not-yet-registered email. Remove after migration. |
| `LEGACY_OWNER_PASSWORD` | Unset | Unique `12–72`-byte password for the legacy owner's new account. Both legacy settings must be valid when either is supplied. Remove after migration. |
| `POSTGRES_PASSWORD` | Required by Compose | PostgreSQL bootstrap password; must match `DATABASE_URL`. Initializes a new volume, not rotates an existing password. |
| `POSTGRES_USER` | `postgres` in these Compose files | PostgreSQL image bootstrap role, explicitly set in the service configuration, not interpolated from `.env`. |
| `POSTGRES_DB` | `monitor` in these Compose files | PostgreSQL image bootstrap database, explicitly set in the service configuration, not interpolated from `.env`. |
| `TEST_DATABASE_URL` | Unset; integration tests skip | Dedicated test database URI for optional repository integration tests. Not a production server setting. |

`ADMIN_USER`, `ADMIN_PASSWORD`, and the old `CHECK_INTERVAL_SECONDS` setting are no longer used. Legacy shared Basic Auth has been replaced by session cookies. Global Telegram delivery is disabled in this multi-user version; old shared-chat credentials do not enable it.

The Quick Start forwards core settings. For legacy ownership migration with that file, also add these entries to `api.environment` (the repository Compose already includes them):

```yaml
      LEGACY_OWNER_EMAIL: "${LEGACY_OWNER_EMAIL:-}"
      LEGACY_OWNER_PASSWORD: "${LEGACY_OWNER_PASSWORD:-}"
```

<a id="database-credentials-tls"></a>
### Database credentials and TLS

Use the same database password in both settings and keep only one `DATABASE_URL` entry in `.env`. Long random hexadecimal passwords avoid URI escaping issues. Never overwrite existing credentials to reset a deployed database.

Changing `POSTGRES_PASSWORD` does **not** change the password of an existing database volume. Rotate existing credentials explicitly; do not delete a volume containing data. Compose still uses the bootstrap PostgreSQL superuser: production deployments should supply a separate application role with only the necessary schema/table privileges. The application currently creates its schema at startup. If PostgreSQL is outside a trusted isolated network, configure certificate-verified database TLS instead of `sslmode=disable`.

<a id="source-build-local-development"></a>
### Source builds and local development

Use this path to build from source or when the prebuilt package is unavailable. Git is required to clone/update; **Go 1.26.1** is needed for local development and validation, but not on the host for Docker builds. Outbound access to monitored public websites is required; legacy optional Telegram connectivity is unused while delivery is disabled. The current implementation branch is `feature/pinger`:

```sh
git clone --branch feature/pinger https://github.com/dstepan499-dev/uptime-monitor.git
cd uptime-monitor
# Create .env using the Quick Start example, then:
docker compose config --quiet
docker compose up --build -d
docker compose ps
docker compose logs --tail=100 api postgres
```

The repository's Compose uses `build: .`, rather than the GHCR image. Optional `.env` settings include:

```dotenv
HISTORY_RETENTION_DAYS=90
SCHEDULER_POLL_SECONDS=1
```

Run `docker compose up --build -d`. The dashboard is bound to `127.0.0.1:8080`; PostgreSQL is not published on the host. A reverse proxy must preserve the original `Host`, forward to the loopback port and terminate HTTPS. For non-Docker execution, export the variables and run `go run ./cmd/server` (not `go run .`). The Go server itself listens on all interfaces; restrict access with a firewall or proxy.

The application does not load `.env` itself: Compose reads it for interpolation, while a local `go run ./cmd/server` requires exported environment variables. For local execution, use a reachable database host in `DATABASE_URL`; the hostname `postgres` belongs to the Compose network.

<a id="using-the-dashboard"></a>
## Using the Dashboard

<a id="dashboard-actions"></a>
### Dashboard actions

- **Add website** creates an active monitor and starts an initial check. Only monitor websites you are authorized to check.
- **Refresh / Обновить** reloads saved data from the API; it does not run new website checks. It shows a busy indicator, prevents overlapping refresh requests, and displays the last successful refresh time. HTTP/network errors and the 15-second request timeout are shown without clearing the previously loaded table.
- **Lightning / Проверить сейчас** runs an immediate check for that website, saves its result, and reloads the table. The button is disabled while running and displays a spinner; a status message shows the result or request error.
- **Chart / История** displays an interactive SVG response-time graph and table for the latest 50 saved checks, not a fixed daily/weekly period. Successful checks form the line; failures break it and appear in a separate bottom lane, not as successful 0 ms responses. Select points with a mouse/touch or use Tab, arrow keys, Home/End and Enter/Space. Details include time, result, response time, HTTP code and available error information.
- **Pause / Play** pauses or resumes automatic checks without deleting settings or history; see [Pausing and resuming](#pausing-resuming).
- **Trash / Удалить** opens a confirmation naming the website and warning that its history will be permanently deleted. Cancel receives initial focus. During deletion, duplicate requests and conflicting actions for that website are blocked; errors remain in the dialog.

Adding a website blocks duplicate submissions and closing the form during submission. Errors appear in the form without clearing entered values. Operation feedback distinguishes progress, success and failure without browser alerts. Refresh keeps a stable label and only rotates its icon for requests longer than 200 ms. A failed first load explicitly reports that no data is available; later failures preserve the last successful refresh timestamp and previously loaded data.

<a id="refresh-scheduling"></a>
### Refresh and scheduling

The dashboard schedules its next reload 15 seconds after the current reload finishes. A countdown and progress bar show the remaining time; manual refresh restarts this cycle. Automatic reloads pause in hidden tabs; returning to an overdue tab triggers one reload, not a burst of missed requests. Each active website uses its own `interval_seconds` (60–86400 seconds for new/updated monitors, default 60). The scheduler polls every `SCHEDULER_POLL_SECONDS` (default 1, allowed 1–60); this is scheduling resolution, not a global website interval. The old `CHECK_INTERVAL_SECONDS` setting is no longer used. Claimed legacy monitors keep their stored intervals.

Intervals are measured from completion of the last saved check, including manual checks. Never-checked and overdue sites are eligible immediately; missed checks are not replayed. At most ten checks run concurrently, and a site cannot be checked concurrently by manual and scheduled sources in the same process. Busy manual requests return a result explaining that a check is already running. Scheduling can be delayed by polling resolution or capacity. Run only one application instance: scheduling claims are process-local.

<a id="statistics-ssl"></a>
### Uptime, response time, and SSL

The response-time column is an average over retained history, not the most recent check. Uptime is the percentage of successful retained checks (including manual checks), not a time-weighted availability measurement. Monitors without retained checks or available statistics display `—`, not 100% or 0 ms. The average uptime card is the unweighted mean of available per-site percentages, including paused monitors with history and excluding sites without statistics. HTTP statuses from 200 through 399 are considered successful. Sites without a recorded check have a neutral **Not checked yet** status and do not increase the Offline counter. Last-check timestamps are shown for checked sites.

SSL expiry uses exact time thresholds: green above 30 days, yellow from 7 through 30 days, red below 7 days, and **Expired** once the expiry time is reached. Less than a day is labeled explicitly. Missing or invalid dates display neutral **No data**, not proof of validity or invalidity. Certificate information comes from the last saved check, not live TLS validation.

A successful HTTP code is not sufficient when configured content checks fail. Confirmation requests are excluded from uptime and response-time averages; the original failed check still counts. See [Content Checks & Failure Confirmation](#content-checks-failure-confirmation).

<a id="pausing-resuming"></a>
### Pausing and resuming

Use the pause/play button beside a website to pause or resume automatic checks without deleting its settings or history. Paused websites have a neutral status and a separate counter; they are excluded from UP/DOWN totals. Historical uptime and response statistics still include their retained checks.

Manual checks remain available while paused and do not resume automatic monitoring or send Telegram alerts. An automatic check already running when paused may finish and save its result. Pausing also stops automatic SSL expiry checks, so certificate information may become stale. Normal history retention still applies.

The state is stored in the existing `is_active` database column and survives restarts; no new migration is required. Resume uses the normal scheduler and stored interval. The first check after a state change establishes a fresh UP/DOWN notification baseline instead of reporting changes across an unobserved gap. The notification logic may generate SSL expiry warnings again after resuming, but Telegram delivery remains disabled in this multi-user version.

API: `PATCH /api/v1/websites/{id}/monitoring` with `Content-Type: application/json`, `X-Requested-With: UptimeMonitor`, existing session authentication, and body `{"is_active":false}` (pause) or `{"is_active":true}` (resume). Only scheduling state is updated. Missing or foreign sites return 404.

<a id="localization-accessibility"></a>
### Localization and accessibility

The dashboard supports English and Russian. Use the **EN / RU** selector in the header; the choice is saved in browser local storage. On first visit, Russian browser locales select Russian and other locales select English. If local storage is blocked, switching still works for the current page. Dates and numbers follow the selected locale. Switching languages does not reload data or reset forms and in-flight checks. User names, URLs, and unknown technical error details are not translated; server logs and Telegram messages remain in English.

Action buttons have localized tooltips on hover and keyboard focus. Account buttons share hover, focus and press effects. A short Online pulse indicates a newly received successful result for a previously displayed monitor; initial loading and language changes do not restart it. Reduced-motion preferences disable motion effects. Native modal dialogs contain focus, block background interaction and scrolling, support Escape when not submitting, and restore focus on close. History, Add website, Create account and Sign in also close when both press and release occur outside their panel; dragging a text selection outside does not close them. Form dialogs cannot close while submitting. Use a modern browser supporting the HTML `dialog` element.

<a id="content-checks-failure-confirmation"></a>
## Content Checks & Failure Confirmation

<a id="content-matching"></a>
### Content matching

The Add website form supports optional **Required text** and **Forbidden text** fields (`required_keyword` / `forbidden_keyword` in the create/update API). Each field accepts up to 512 UTF-8 bytes. Matching is a case-insensitive literal substring search in the returned HTML, not a regular expression or a rendered DOM. Both conditions must hold, in addition to an HTTP status from 200 through 399. Identical required and forbidden strings are rejected. JavaScript is not executed: a broken client-rendered React application may still pass. Prefer stable text or a dedicated readiness endpoint.

When content checks are enabled, reading the response body is covered by the website timeout and limited to 2 MiB after HTTP decompression. Larger bodies and read failures are unsuccessful checks, even if the required string appeared earlier. Content mismatch preserves the actual HTTP code (including 200) and records the reason in history. The dashboard uses the check outcome rather than the HTTP code alone.

<a id="failure-confirmation"></a>
### Failure confirmation

```text
Initial check fails
  → wait 5 seconds after completion
  → confirmation #1
      → success: stop and display the successful result
      → failure: wait 5 seconds after completion
          → confirmation #2: use its final result
```

For active monitors, an unsuccessful check triggers up to two confirmation requests, each after a 5-second pause from the preceding request's completion. The first successful confirmation stops the sequence. While waiting, the dashboard displays **Confirming failure** instead of counting the site as Online or Offline. Confirmation requests share the same per-site claim and ten-worker capacity as scheduled/manual checks. At the maximum 10-second request timeout, a sequence can take about 40 seconds, excluding time waiting for capacity. A reverse proxy must allow these longer manual check responses.

The original failed measurement remains in history and contributes to uptime; confirmation requests are marked separately and excluded from both uptime and average response statistics. The displayed final state uses the last completed result. Paused monitors can still be checked manually, but do not run confirmation sequences. Pausing or updating a monitor invalidates pending notification state; cancellation stops waiting for further retries. Schema upgrades are applied idempotently at startup; the matching standalone migration is `migrations/000004_content_checks.up.sql`.

Existing notification transitions receive only the final confirmed outcome, not intermediate failures. Telegram remains disabled in this multi-user version. Recovery is currently accepted after one successful check; incident persistence across restarts and multiple-success recovery confirmation are not implemented.

<a id="guests-accounts-api"></a>
## Guests, Accounts & API

<a id="workspace-lifecycle"></a>
### Workspace lifecycle

| | Guest workspace | Account |
| --- | --- | --- |
| Monitor quota | **3** | **10** |
| Access | This browser's cookie | Email/password login and session cookie |
| Lifetime | **7 days from creation** | Sessions last **30 days** |
| Recovery | No guest recovery after cookies are cleared | Password recovery is not implemented |

- Guests have up to 3 monitors, accessible only through their browser cookie, for 7 days from creation. Closing the page does not stop checks. Clearing cookies loses access; there is no guest recovery. Expired guest monitors stop scheduling immediately and are removed in hourly batches (up to 100 owners per run), together with their history.
- Registration upgrades the current guest workspace in place, preserving monitor IDs and history. Accounts have up to 10 monitors and 30-day sessions. Passwords must be 12–72 UTF-8 bytes and are hashed with bcrypt; passwords and raw session tokens are never stored in the database.
- Signing into an existing account does not merge lists. An explicit **Import guest websites** button offers import for one hour; import preserves history and respects the account quota. Signing out discards this browser's pending import capability. A successful login rotates both the account and guest-transfer tokens.
- Email addresses are normalized to lowercase. **Email verification, password recovery, account deletion and email changes are not implemented.** This is an initial account system, not a complete public-launch identity solution. Never reuse an important password here.
- All user-facing monitor operations are owner-scoped, including history, stats, manual checks and mutations. Foreign IDs return 404. Session tokens use HttpOnly, SameSite=Lax cookies and store only SHA-256 hashes server-side. Mutations require the existing same-origin/custom-header checks.

- Run one application instance. There is no global monitor/storage quota yet: resource sizing, registration abuse protection and independent monitoring are required before public exposure.

<a id="account-api"></a>
### Account API

| Method | Endpoint | Purpose |
| --- | --- | --- |
| `GET` | `/api/v1/auth/me` | Initializes/returns the session. |
| `POST` | `/api/v1/auth/register` | Registers an account, upgrading the current guest workspace; JSON `email` and `password`. |
| `POST` | `/api/v1/auth/login` | Signs into an existing account; JSON `email` and `password`. |
| `POST` | `/api/v1/auth/logout` | Revokes the current session. |
| `POST` | `/api/v1/auth/import` | Imports a pending guest workspace. |

All POST requests require `X-Requested-With: UptimeMonitor`; clients must retain cookies. JSON requests should use `Content-Type: application/json`. No bearer tokens or Basic Auth are accepted by the running server. An expired session returns 401 and clears the cookie; reload/retry a GET to start a fresh guest session.

<a id="security-threat-model"></a>
## Security & Threat Model

- The HTML dashboard and `GET /healthz` are public. Data endpoints use isolated guest or account sessions; `/healthz` is a liveness check only.
- Mutation requests require `X-Requested-With: UptimeMonitor`. The dashboard sends this automatically. Cross-site browser requests are rejected; no cross-origin API access is enabled.
- Bounded in-memory per-peer, per-owner and global budgets protect requests, guest creation and authentication; see the request budgets below for values and proxy caveats. A reverse proxy should provide additional limits. Restarting the process resets budgets.
- JSON bodies are limited to 16 KiB. Names and URLs are limited to 255 bytes, timeout to 1–10 seconds, new/updated intervals to 60–86400 seconds and log pages to 500 records.
- Only public HTTP/HTTPS targets on standard ports are supported. Private, loopback, link-local, reserved and transition address ranges are blocked at connection time; resolved addresses are pinned for dialing. Redirects are revalidated. Environment proxies are not used for monitoring requests. Existing targets are subject to the same policy.
- TLS verification is never disabled. Certificate expiry comes from the final verified HTTPS response; no expiry is displayed for an invalid certificate or final plain-HTTP response.
- All check sources share a maximum of 10 concurrent network checks. The initial check has an independent bounded context.
- Container builds exclude local secrets and the runtime uses a non-root account, read-only filesystem and no Linux capabilities.

The dashboard still uses external CDN assets and inline scripts; its CSP is therefore not a strict no-inline policy. Owner isolation and per-owner monitor quotas are implemented; team roles, audit logging, readiness checks and global storage/monitor quotas remain future work. Network egress rules are recommended as defense in depth. Legacy global Telegram sending is deliberately disabled to avoid leaking user data into a shared chat.

**Request budgets and proxy caveats**

| Operation | Per-owner / per-peer-IP budget | Global budget |
| --- | --- | --- |
| Manual checks | 10/minute per owner | Shared network-check capacity |
| Protected requests | 180/minute per peer IP | 3000/minute |
| Guest creation | 5/minute per peer IP | 100/minute |
| Login / registration | 10/minute per peer IP | 100/minute |

Limits are process-local and reset on restart. The application does not trust forwarded IP headers: a reverse proxy's clients share its peer-IP budget. Configure additional edge limits; anonymous session rotation can bypass per-owner quotas. New/updated intervals must be 60–86400 seconds; stored legacy intervals are preserved.

<a id="production-deployment-vps"></a>
## Production Deployment & VPS

<a id="linux-vps-private-access"></a>
### Linux VPS and private access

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
7. Open the guest workspace or register, add an authorized public target, and verify manual checks and automatic history updates. For an HTTP-only SSH tunnel set `COOKIE_SECURE=false` only when the application remains loopback-bound and inaccessible externally. A fresh VPS has an empty database; local monitors do not transfer automatically.

Alternatively, use the prebuilt-image Quick Start in `/opt/uptime-monitor` without cloning; create the Compose file and `.env` there, then run `docker compose up -d`. The source-build and image installations use different [update commands](#routine-operations).

<a id="https-reverse-proxy"></a>
### Public HTTPS reverse proxy

For public access, use a domain and an HTTPS reverse proxy instead of publishing the plain-HTTP application port, and set `COOKIE_SECURE=true`. Keep the database private. Review the account limitations and edge rate limits before public deployment.

1. Point your domain to the VPS and configure a reverse proxy with a valid TLS certificate. Expose HTTPS, not port 8080 or PostgreSQL.
2. Forward requests to `http://127.0.0.1:8080` and **preserve the original `Host` header**. The proxy terminates HTTPS; the application stays loopback-bound.
3. Set `COOKIE_SECURE=true` in `.env`, recreate the API using `docker compose up -d api`, and visit the HTTPS URL.
4. Allow long upstream responses for failure confirmation: about **40 seconds** at maximum request timeouts, plus capacity waits. Avoid short proxy timeouts on manual checks.
5. Add edge request/registration limits. Forwarded IP headers do not change the application's peer-IP accounting; proxy clients share that budget.

Use an independent external check for the monitoring server itself.

<a id="maintenance-backups-upgrades"></a>
## Maintenance, Backups & Upgrades

> **Back up before upgrades, migration, or enabling history cleanup.** Retention runs immediately at startup unless `HISTORY_RETENTION_DAYS=0`.
>
> **Do not run `docker compose down -v` unless you intend to delete the database volume. A Docker volume is not a backup.**

<a id="routine-operations"></a>
### Routine operations and updates

Run from the deployed Compose directory (add `sudo` before Docker if needed):

```sh
# Diagnostics
docker compose ps
docker compose logs --tail=100 api postgres

# Stop containers while preserving the database volume
docker compose down
```

**Prebuilt-image installation:** back up, pull the application image, then recreate its container:

```sh
docker compose config --quiet
docker compose pull api
docker compose up -d api
docker compose logs --tail=100 api
```

**Source-build installation:** back up, update the deployed branch, then rebuild/recreate the API:

```sh
git pull --ff-only
docker compose config --quiet
docker compose up --build -d api
docker compose logs --tail=100 api
```

Confirm `/healthz` responds, sign in, and verify the language selector and new check history after deployment.

**Refreshing the browser is not enough to apply source changes.** `dashboard.html` is embedded in the Go binary using `go:embed`. Rebuild the image and recreate the container; `docker compose restart api` alone does not rebuild it. After deployment, use Ctrl+F5 if the browser still displays an older page.

Retention runs immediately on startup. To postpone deletion, set `HISTORY_RETENTION_DAYS=0` before recreating the API. Schema initialization errors now stop startup instead of allowing a partially functional service to run; inspect the API logs if startup fails.

For prebuilt installations, pull an image containing the change rather than rebuilding locally.

<a id="history-retention"></a>
### History retention

`HISTORY_RETENTION_DAYS` defaults to **90**; set it to **0** to disable cleanup. Allowed values are 0–36500; invalid configuration stops startup. Compose forwards this setting from `.env`. Cleanup runs at startup and every 24 hours, removing records strictly older than the UTC cutoff in batches of 1,000 with a two-minute limit per run. Failed or incomplete runs are logged and retried at the next scheduled run. Large backlogs may require several runs. The standalone `checked_at` index is created automatically at startup; SQL migration `000002_retention_index.up.sql` documents the same change. Index creation can delay startup on large existing databases; plan a maintenance window.

**Back up existing history before enabling retention.** Deleted details cannot be recovered without a backup. No aggregation is performed: uptime and average response time use only retained records. The latest website status and certificate information are not removed. PostgreSQL can reuse freed space, but cleanup does not necessarily shrink database files on disk.

A 60-second interval produces approximately **1,440 scheduled records per day per website**, plus manual and confirmation checks; a preserved legacy 30-second interval produces approximately **2,880**. Actual frequency also depends on check duration and capacity. Watch disk usage even with retention enabled.

<a id="legacy-owners-migration"></a>
<details><summary><b>Upgrading an existing installation (Legacy NULL-owners migration)</b></summary>

### Identity migration and explicit ownership

Back up first. Startup automatically adds `owners`, `sessions` and `websites.owner_id` (documented by `migrations/000003_identity.up.sql`). Existing NULL-owned monitors and history are retained, hidden from users and excluded from scheduling. To claim them, set `LEGACY_OWNER_EMAIL` to a **new, not-yet-registered** email and `LEGACY_OWNER_PASSWORD` to a unique 12–72-byte password, then rebuild/start. This creates the initial owner and assigns all unowned monitors transactionally; it does not overwrite an existing account. Remove those two environment secrets after a successful migration. Without these settings, legacy records remain quarantined rather than being assigned to the first visitor. Migration does not delete existing history, but normal configured retention still applies.

This update replaces shared Basic Auth with isolated guest workspaces and email/password accounts. It adds an automatic identity migration and changes API authentication to session cookies. Follow the ownership-claim procedure above to claim legacy monitors before using the checklist below:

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

For an image installation, use the image update commands instead of `git pull`/`--build`. If using the Quick Start Compose, first add both legacy settings to `api.environment` as shown in [Configuration](#environment-variables). Remove those two secrets after successful migration and recreate the API so they no longer remain in its environment.

</details>

<a id="database-backup-restore"></a>
<details><summary><b>Database Backup & Restore (Linux Bash & Windows PowerShell)</b></summary>

### Backup policy and Linux Bash

Run from the deployed Compose directory. These examples use the current bootstrap role `postgres` and database `monitor`; adapt them if you configured other names.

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

Archives also contain account/session data: treat them as sensitive. Restrict the Windows backup directory using appropriate filesystem permissions. Leftover `.partial` files from a failed Linux backup are incomplete, not valid archives.

### Linux Bash: test restoration to a new database

Supply the absolute path of an existing completed archive. This creates a uniquely named database, never the live `monitor` database. Do not point the application at the restored test database.

```sh
(
  set -e
  printf 'Absolute path to the completed .dump archive: '
  IFS= read -r backup
  test -f "$backup"
  restore_db="monitor_restore_$(date +%Y%m%d%H%M%S)_$$"
  docker compose exec -T postgres createdb -U postgres "$restore_db"
  docker compose exec -T postgres pg_restore -U postgres --dbname="$restore_db" --exit-on-error --no-owner --no-privileges < "$backup"
  docker compose exec -T postgres psql -U postgres -d "$restore_db" -v ON_ERROR_STOP=1 -c 'SELECT count(*) AS websites FROM websites; SELECT count(*) AS checks FROM check_logs;'
  printf 'Restored test database: %s\nInspect it before removing it.\n' "$restore_db"
)
```

### Windows PowerShell: test restoration to a new database

```powershell
$backup = Read-Host 'Absolute path to the completed .dump archive'
if (-not (Test-Path -LiteralPath $backup -PathType Leaf)) { throw 'Backup file not found' }
$restoreDb = 'monitor_restore_' + (Get-Date -Format 'yyyyMMddHHmmss') + '_' + $PID
docker compose cp $backup postgres:/tmp/monitor-restore.dump
if ($LASTEXITCODE -ne 0) { throw 'Backup copy failed' }
docker compose exec -T postgres createdb -U postgres $restoreDb
if ($LASTEXITCODE -ne 0) { throw 'Test database creation failed' }
docker compose exec -T postgres pg_restore -U postgres --dbname=$restoreDb --exit-on-error --no-owner --no-privileges /tmp/monitor-restore.dump
if ($LASTEXITCODE -ne 0) { throw 'Test restore failed; inspect the test database and logs' }
docker compose exec -T postgres psql -U postgres -d $restoreDb -v ON_ERROR_STOP=1 -c 'SELECT count(*) AS websites FROM websites; SELECT count(*) AS checks FROM check_logs;'
if ($LASTEXITCODE -ne 0) { throw 'Restored data validation failed' }
Write-Output "Restored test database: $restoreDb. Inspect it before removing it."
```

Inspect expected records and schema, not just row counts. The test database consumes disk space and contains sensitive data: remove only that specific database after validation. For real recovery, stop the API, preserve the damaged database/volume, restore into a new database, verify it, and deliberately update `DATABASE_URL` before restarting. Never overwrite the only remaining copy of your data or run test restoration against production.

</details>

<a id="testing-validation"></a>
## Testing & Validation

Use a source checkout for these commands. Go checks require **Go 1.26.1**; dashboard tests use **Node.js 22** with no third-party packages.

<a id="running-tests-smoke-checks"></a>
<details><summary><b>Running Tests & Smoke Checks</b></summary>

### Dashboard unit tests

```sh
node tests/dashboard-i18n.cjs
```

Or, without a host Node.js installation, from the repository directory:

```sh
docker run --rm --mount type=bind,source="${PWD}",target=/app,readonly --workdir /app node:22-alpine node tests/dashboard-i18n.cjs
```

Coverage includes localization, mutation feedback and duplicate requests, SSL thresholds and statistics, refresh scheduling, tooltips, modal lifecycle, result pulses and chart calculations/selection. These are DOM-stub unit tests, not a substitute for checking layout, native focus containment, animations and pointer/keyboard interactions in a real browser.

### Go checks

```sh
go test ./...
go vet ./...
go build ./cmd/server
```

Tests use local isolated HTTP servers; production public-address restrictions remain enabled in `PingWebsite`.

### End-to-end authentication smoke test

For an end-to-end HTTP smoke test, start the server against an **isolated disposable database**, with `COOKIE_SECURE=false` and `PORT=18089`, then run `powershell.exe -NoProfile -ExecutionPolicy Bypass -File tests/auth-smoke.ps1`. The test creates a guest monitor and a uniquely named test account; it must not run against production. It checks private guest history, registration preserving monitors, logout and login. It makes a normal initial check of `https://example.com`.

### Optional PostgreSQL integration tests

Optional repository integration tests use `TEST_DATABASE_URL`. Retention uses a session-local temporary table; identity tests create a uniquely named schema and drop only that schema afterwards. Use a dedicated test database/account with schema-create permission and run `go test -v ./internal/repository -run 'TestRetentionPostgres|TestIdentityPostgres' -count=1`. Identity coverage includes migration, ownership, registration rollback, quotas, import with history and expired-guest cleanup.

</details>
