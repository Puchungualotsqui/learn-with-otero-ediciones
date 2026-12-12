# Otero Ediciones school platform

Go + templ + HTMX + Alpine.js + Tailwind/daisyUI platform for managing classes,
assignments, submissions, resources, and users.

## Stack

- Go standard library `net/http` with a `http.ServeMux` route table and middleware
- SQLite via `modernc.org/sqlite` (WAL mode)
- `templ` components and HTMX partial rendering
- Alpine.js for small client-side state
- Tailwind CSS + daisyUI
- Backblaze B2 for assignment/submission files and private learning resources
- `qpdf` for PDF watermarking

## Requirements

- Go 1.26 or newer
- `qpdf` on the machine that runs the server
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

## Environment variables

| Variable | Purpose |
| --- | --- |
| `LISTEN_ADDR` | HTTP listen address, default `:3000` |
| `DB_PATH` | SQLite path, default `data/school.sqlite` |
| `TZ` | Process timezone; academic dates use `America/La_Paz` explicitly |
| `COOKIE_SECURE` | Set `true` when served over HTTPS |
| `SEED_DEMO` | Set `true` only to create demo users/classes on a new DB |
| `ENC_KEY` | 16/24/32-byte key for recoverable password encryption |
| `ADMIN_PASSWORD` | Initial admin password and confirmation for destructive admin actions |
| `B2_*` | Backblaze B2 credentials, buckets, and base URL |
| `EMAIL_FROM`, `EMAIL_PASSWORD` | SMTP credentials for welcome/reminder emails |

Passwords are recoverable by design: bcrypt is used for login verification and
an AES-GCM encrypted copy is retained for administrator recovery. Protect
`ENC_KEY` and the database accordingly.

## Architecture

- `main.go` loads configuration, connects B2 and SQLite, mounts the router, and
  runs an `http.Server` with timeouts and graceful shutdown.
- `internal/router` owns authentication, role/class authorization, CSRF
  protection, the health endpoint, and the route table.
- `internal/handlers` contains admin, shared user, and generic handlers.
- `database/sqlite` contains all SQL. `database/models` contains storage models;
  presentation-only user summaries live in `models.ClassUser` so password
  material never gets serialized into admin HTML.
- `templates` contains templ components. The `swap` package replaces ambiguous
  “first render” booleans with `swap.Target` / `swap.OOB`.
- `storage` contains B2 upload, delete, listing, and temporary-link helpers.
- `helper` contains date, filename, URL, and small generic utilities.

### Security behavior

- All unsafe HTTP methods require the `X-CSRF-Token` header; the layout attaches
  it automatically to HTMX requests and the asset visibility fetches.
- State-changing routes are POST/PUT/DELETE only. Assignment creation is POST;
  logout is POST.
- Destructive admin actions require `ADMIN_PASSWORD` through `hx-prompt`.
- Session cookies use `HttpOnly`, `SameSite=Lax`, and `Secure` when
  `COOKIE_SECURE=true`. Server-side sessions expire after 30 days.
- Students cannot update a submission after its due date.
- B2 deletes are prefix-scoped to the assignment/submission/asset being edited.
- New submission uploads use a per-student folder. Existing B2 objects are left
  untouched; no B2 migration or console change is required.
- Assignment/submission attachments are stored in the public bucket by design,
  so a URL grants access to the file.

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
- Rotate all credentials that were ever present in `.env`, `.updatecors`, or a
  locally built image archive.
