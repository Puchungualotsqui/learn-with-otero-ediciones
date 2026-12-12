# Otero Ediciones school platform

Go + templ + HTMX + Alpine.js + Tailwind/daisyUI platform for managing classes,
assignments, submissions, resources, and users.

## Stack

- Go standard library `net/http` with a `http.ServeMux` route table and middleware
- SQLite via `modernc.org/sqlite` (WAL mode)
- `templ` components and HTMX partial rendering
- Alpine.js for small client-side state
- Tailwind CSS 4.3.5 + daisyUI 5.1.13
- PDF.js 6.5.438, HTMX, Alpine and flatpickr vendored under `static/vendor/`
- Backblaze B2 for assignment/submission files and private learning resources
- `qpdf` for PDF watermarking
- `poppler-utils` (`pdftoppm`) to rasterize resource pages on demand so the
  browser never receives a PDF file
- Structured JSON telemetry via `log/slog`

## Requirements

- Go 1.26 or newer
- `qpdf` and `poppler-utils` on the machine that runs the server
- `templ` CLI for template development: `go install github.com/a-h/templ/cmd/templ@v0.3.1118`
- The standalone Tailwind binary at `static/css/tailwindcss` (or any Tailwind v4 CLI)

## Local setup

1. Copy the example environment file and fill it in:

   ```sh
   cp .env-example .env
   chmod 600 .env
   ```

2. Generate templates and CSS:

   ```sh
   templ generate
   ./static/css/tailwindcss -i static/css/input.css -o static/css/output.css
   ```

3. Run the application:

   ```sh
   go run .
   ```

   The server listens on `LISTEN_ADDR` (default `:3000`).

4. Run the checks:

   ```sh
   go test ./...
   go vet ./...
   ```

The `.env` file is ignored by git. Never commit it. `.env-example` documents all
required keys and is intentionally committed.

## Testing

There are two layers, because they test different failure modes:

- **Go tests** (`testing`, `httptest`) cover routing, authentication, CSRF,
  rate limiting, database queries, migrations, and server-rendered behavior.
- **Playwright browser tests** cover what `go test` cannot see: HTMX swaps,
  Alpine.js, CSP/SRI script loading, CSS/cursor behavior, form interactions, and
  the actual browser console.

Run the complete suite manually:

```sh
./tests.sh
```

The script installs the locked npm dependencies, ensures Chromium is installed,
runs `go build`, `go vet`, the Go tests, and the Playwright browser suite.

The individual commands are also available:

```sh
go test -count=1 ./...
go vet ./...
```

```sh
npm ci
npx playwright install chromium
npm run test:e2e
```

`npm run test:e2e:ui` opens the interactive Playwright runner.

The browser suite starts `cmd/testserver`, which creates a temporary SQLite
database and uses deterministic seed data. It does **not** call B2 or SMTP and
never touches production. Seed accounts:

- admin: `admin` / `admin-test-password`
- professor: `prof1` / `password`
- student: `student1` / `password`

The current browser suite covers login, admin authorization, admin user/class
creation, the role-select cursor regression, assignment creation, student text
submission, calendar HTMX navigation, PDF.js 6 rendering, and console/CSP errors.
Asset upload and B2 integration tests still need a storage fake or a staging B2
bucket and are the next testing layer to add.

The browser suite is intentionally local-only (it mutates its own temporary DB);
for a deployed smoke test, use a separate read-only smoke account/test rather
than running this suite against production. `./tests.sh` is the manual entry
point for the full suite.

## Environment variables

| Variable | Purpose |
| --- | --- |
| `LISTEN_ADDR` | HTTP listen address, default `:3000` |
| `DB_PATH` | SQLite path, default `data/school.sqlite` |
| `TZ` | Process timezone; academic dates use `America/La_Paz` explicitly |
| `LOG_LEVEL` | `debug`, `info`, `warn`, or `error`; default `info` |
| `COOKIE_SECURE` | Set `true` when served over HTTPS |
| `SEED_DEMO` | Set `true` only to create demo users/classes on a new DB |
| `TRUST_PROXY` | Trust `X-Forwarded-For` for client IPs/rate limiting |
| `LOGIN_MAX_ATTEMPTS` | Failed logins before a temporary block, default 10 |
| `LOGIN_WINDOW` | Rate-limit window, default `5m` |
| `LOGIN_BLOCK` | Block duration, default `15m` |
| `ENC_KEY` | 16/24/32-byte key for recoverable password encryption |
| `ADMIN_PASSWORD` | Initial admin password and confirmation for destructive admin actions |
| `B2_*` | Backblaze B2 credentials, buckets, and base URL |
| `SMTP_HOST`, `SMTP_PORT` | SMTP server hostname and port, default port `587` |
| `EMAIL_FROM`, `EMAIL_PASSWORD` | SMTP credentials for welcome/reminder emails |

Passwords are recoverable by design: bcrypt is used for login verification and
an AES-GCM encrypted copy is retained for administrator recovery. Protect
`ENC_KEY` and the database accordingly.

## Architecture

- `main.go` loads configuration, connects B2 and SQLite, mounts the router, and
  runs an `http.Server` with timeouts and graceful shutdown.
- `internal/router` owns authentication, role/class authorization, CSRF
  protection, login rate limiting, request IDs, security headers, the health
  endpoint, and the route table.
- `internal/handlers` contains admin, shared user, and generic handlers.
- `internal/telemetry` owns the JSON logger and request/actor context. Every
  request logs method, path, status, duration, bytes, user agent, IP, actor and
  role; domain events include logins, grade changes, uploads, archive/refresh,
  and admin mutations.
- `database/sqlite` contains all SQL. `database/models` contains storage models;
  presentation-only user summaries live in `models.ClassUser` so password
  material never gets serialized into admin HTML.
- `templates` contains templ components. The `swap` package replaces ambiguous
  “first render” booleans with `swap.Target` / `swap.OOB`.
- `storage` contains B2 upload, listing, and temporary-link helpers. There is no
  application delete path: files are retained in B2.
- `helper` contains date, filename, URL, and small generic utilities.

### Security behavior

- All unsafe HTTP methods require the `X-CSRF-Token` header; the layout attaches
  it automatically to HTMX requests and the asset visibility fetches.
- State-changing routes are POST/PUT/DELETE only. Assignment creation is POST;
  logout is POST.
- Destructive admin actions require `ADMIN_PASSWORD` through `hx-prompt`.
- Session cookies use `HttpOnly`, `SameSite=Lax`, and `Secure` when
  `COOKIE_SECURE=true`. Server-side sessions expire after 30 days.
- Failed logins are rate-limited per username/IP using `LOGIN_*`.
- Students cannot update a submission after its due date.
- CSP restricts scripts and styles to the application origin; `connect-src`
  includes the configured B2 host for PDF downloads. Frontend libraries are
  self-hosted and the layout uses SRI for script/stylesheet tags that support it.
- The application never deletes B2 objects. Removing an asset archives its
  metadata name and hides it from the UI; removing an attachment only removes the
  reference. New uploads use unique folders, so replacing a file does not
  overwrite the old object.
- Assignment/submission attachments are stored in the public bucket by design,
  so a URL grants access to the file.
- The browser PDF viewer requires B2 bucket CORS for the production origins
  (GET/HEAD, range, and authorization headers). That rule is configured on B2;
  the old local `cors_rules.json` helper was removed from the repository.

## Deployment (no Docker)

The deployment scripts target Debian/Ubuntu hosts with systemd and SSH key
authentication. Deployment is split into two scripts:

- `deploy.sh` — first-time provisioning: installs packages, creates the service
  user, copies the binary/static files, installs the systemd unit, preserves the
  old Docker-volume database if present, and starts the service.
- `update.sh` — builds a new release, backs up the SQLite DB, switches the
  `current` symlink, restarts systemd, and rolls back if `/healthz` fails.

Usage:

```sh
DEPLOY_HOST=server.example.com DEPLOY_USER=root ./deploy.sh
DEPLOY_HOST=server.example.com DEPLOY_USER=root ./update.sh
```

Optional variables: `DEPLOY_PORT`, `APP_ARCH` (`amd64`/`arm64`),
`STOP_OLD_DOCKER=1`, `PRESERVE_DB=1`, `FRESH_DB=1`, `UPDATE_ENV=1`.

The service runs as the `otero` system user with:

- release: `/opt/otero-platform/current`
- database: `/var/lib/otero-platform/school.sqlite`
- environment: `/etc/otero-platform/.env` (mode 600)
- listen address: `127.0.0.1:3000`
- backups: `/var/lib/otero-platform/backups/`

The unit sets `TRUST_PROXY=true` because the service is expected to sit behind
the reverse proxy; the proxy must provide `X-Forwarded-For`.

Point the existing reverse proxy to `http://127.0.0.1:3000`. If it previously
used the Docker container name, update the upstream. Set
`COOKIE_SECURE=true` once HTTPS is in place.

## New school year / data preservation

`update.sh` takes a consistent SQLite backup before every release. For the
planned fresh school year:

```sh
FRESH_DB=1 DEPLOY_HOST=... DEPLOY_USER=... ./deploy.sh
```

This backs up the current database under `/var/lib/otero-platform/backups/` and
starts a new empty database. If the old Docker volume still exists, it is also
copied to `backups/legacy-<timestamp>/`. The new database contains only the admin
account and the initial subject list; `SEED_DEMO=false` prevents demo users from
being created.

The backup is a complete SQLite database and can be used for analytics and email
lists. For example:

```sh
sqlite3 -header -csv school-<timestamp>.sqlite \
  "SELECT username,email,first_name,last_name,school,grade,role FROM users ORDER BY role,last_name;" \
  > users-email-list.csv
```

B2 is not modified by the database reset, so historical file objects and their
metadata remain available.

## Notes for future work

- The old Docker artifacts (`Dockerfile`, `.dockerignore`, `redeploy.sh`) and the
  committed `bin/server` binary were removed.
- `bin/goplate` is produced by the deployment scripts and is ignored by git.
- The CSP still permits inline scripts and `unsafe-eval` because Alpine.js and a
  few existing inline handlers require them. A future strict-CSP pass should
  move scripts to files, remove inline handlers, and use the Alpine CSP build.
- daisyUI remains pinned at 5.1.13; its newer npm packaging requires a plugin-
  bundle migration. Tailwind itself is on 4.3.5.
- `RefreshAssets` reconciles with one B2 listing, preserves visibility, and hides
  missing rows. It is intentionally non-destructive; archived rows can be
  inspected directly in SQLite if needed.
- Rotate credentials that were ever present in `.env`, `.updatecors`, or a
  locally built image archive. `.updatecors` has been removed from this tree.
- Older git history still contains `bin/server` and the old `otero2025` string.
  Rotate that password if it was reused, and rewrite history only if the
  repository is shared more broadly.
