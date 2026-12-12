#!/usr/bin/env bash
set -euo pipefail

# First-time deployment.
#
# Usage:
#   ./deploy.sh
#
#   DEPLOY_HOST (and optionally DEPLOY_USER/DEPLOY_PORT) are read from .env when
#   they are not already set in the environment, so they do not need to be typed
#   on every run.
#
# Useful options:
#   DEPLOY_PORT=22
#   APP_ARCH=amd64                  (or arm64)
#   PRESERVE_DB=1                   copy the old Docker volume DB if present
#   FRESH_DB=1                      back up the current DB and start with an empty one
#   STOP_OLD_DOCKER=1               remove the old "otero-platform" container
#
# The script installs qpdf, poppler-utils, sqlite3, curl and rsync, creates the
# service user, installs a systemd unit, copies the binary and static assets, and
# starts the service on 127.0.0.1:3000. Configure your reverse proxy to point
# there.

# Read a value from the local .env file, preferring an existing environment
# value. This lets DEPLOY_HOST/DEPLOY_USER/DEPLOY_PORT live in .env so they do
# not have to be typed on every deploy.
read_env() {
  local key="$1" fallback="${2:-}" line value
  if [ -n "${!key:-}" ]; then
    printf '%s' "${!key}"
    return
  fi
  if [ -f .env ]; then
    line="$(grep -E "^[[:space:]]*${key}[[:space:]]*=" .env | tail -n 1 || true)"
    if [ -n "$line" ]; then
      value="${line#*=}"
      value="${value%$'\r'}"
      value="$(printf '%s' "$value" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')"
      case "$value" in
        \"*\") value="${value#\"}"; value="${value%\"}" ;;
        \'*\') value="${value#\'}"; value="${value%\'}" ;;
      esac
      printf '%s' "$value"
      return
    fi
  fi
  printf '%s' "$fallback"
}

APP_NAME="${APP_NAME:-otero-platform}"
SERVICE_NAME="${SERVICE_NAME:-otero-platform}"
APP_USER="${APP_USER:-otero}"
APP_DIR="${APP_DIR:-/opt/otero-platform}"
DATA_DIR="${DATA_DIR:-/var/lib/otero-platform}"
ENV_DIR="${ENV_DIR:-/etc/otero-platform}"
APP_ARCH="${APP_ARCH:-amd64}"
DEPLOY_HOST="$(read_env DEPLOY_HOST)"
DEPLOY_HOST="${DEPLOY_HOST:?Set DEPLOY_HOST in .env (or the environment), for example DEPLOY_HOST=server.example.com}"
DEPLOY_USER="$(read_env DEPLOY_USER root)"
DEPLOY_PORT="$(read_env DEPLOY_PORT 22)"
STAMP="$(date +%Y%m%d%H%M%S)"
TARGET="${DEPLOY_USER}@${DEPLOY_HOST}"
REMOTE_TMP="/tmp/${APP_NAME}-${STAMP}"
RELEASE_DIR="${APP_DIR}/releases/${STAMP}"

if [ "${DEPLOY_USER}" = "root" ]; then SUDO=""; else SUDO="sudo "; fi

fail() { echo "ERROR: $*" >&2; exit 1; }

for cmd in go rsync ssh scp; do
  command -v "$cmd" >/dev/null 2>&1 || fail "missing local command: $cmd"
done
[ -f .env ] || fail "missing .env (copy .env-example and fill it in)"

if [ -x static/css/tailwindcss ]; then
  ./static/css/tailwindcss -i static/css/input.css -o static/css/output.css >/dev/null
fi

echo "==> Running Go checks"
go vet ./...
go test ./...
mkdir -p bin
CGO_ENABLED=0 GOOS=linux GOARCH="${APP_ARCH}" \
  go build -trimpath -ldflags="-s -w" -o bin/goplate .

echo "==> Preparing remote host ${TARGET}"
ssh -p "${DEPLOY_PORT}" "${TARGET}" "bash -s" <<EOF
set -euo pipefail
if ! command -v apt-get >/dev/null 2>&1; then
  echo "This script targets Debian/Ubuntu with systemd." >&2
  exit 1
fi
${SUDO}apt-get update
${SUDO}DEBIAN_FRONTEND=noninteractive apt-get install -y qpdf poppler-utils sqlite3 curl rsync ca-certificates tzdata
if ! id -u ${APP_USER} >/dev/null 2>&1; then
  ${SUDO}useradd --system --user-group --home-dir ${APP_DIR} --shell /usr/sbin/nologin ${APP_USER}
fi
${SUDO}mkdir -p ${APP_DIR}/releases ${DATA_DIR}/backups ${ENV_DIR}
${SUDO}chown -R ${APP_USER}:${APP_USER} ${DATA_DIR}
${SUDO}chmod -R go-rwx ${DATA_DIR}
if command -v docker >/dev/null 2>&1 && ${SUDO}docker inspect ${APP_NAME} >/dev/null 2>&1; then
  if [ "${STOP_OLD_DOCKER:-0}" = "1" ]; then
    echo "==> Removing the old Docker container"
    ${SUDO}docker rm -f ${APP_NAME} >/dev/null 2>&1 || true
  else
    echo "==> Stopping the old Docker container"
    ${SUDO}docker stop ${APP_NAME} >/dev/null 2>&1 || true
  fi
fi
EOF

echo "==> Uploading release ${STAMP}"
ssh -p "${DEPLOY_PORT}" "${TARGET}" "rm -rf ${REMOTE_TMP} && mkdir -p ${REMOTE_TMP}"
rsync -az -e "ssh -p ${DEPLOY_PORT}" bin/goplate "${TARGET}:${REMOTE_TMP}/goplate"
rsync -az -e "ssh -p ${DEPLOY_PORT}" --delete --exclude 'css/tailwindcss' static/ "${TARGET}:${REMOTE_TMP}/static/"
ssh -p "${DEPLOY_PORT}" "${TARGET}" \
  "${SUDO}rm -rf ${RELEASE_DIR} && ${SUDO}mv ${REMOTE_TMP} ${RELEASE_DIR} && ${SUDO}chown -R ${APP_USER}:${APP_USER} ${RELEASE_DIR}"

# Stop an existing service before touching the database.
ssh -p "${DEPLOY_PORT}" "${TARGET}" \
  "if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet ${SERVICE_NAME}; then ${SUDO}systemctl stop ${SERVICE_NAME}; fi"

if [ "${FRESH_DB:-0}" = "1" ]; then
  echo "==> Backing up the current DB and starting fresh"
  ssh -p "${DEPLOY_PORT}" "${TARGET}" "bash -s" <<EOF
set -euo pipefail
if [ -f ${DATA_DIR}/school.sqlite ]; then
  ${SUDO}sqlite3 ${DATA_DIR}/school.sqlite ".backup '${DATA_DIR}/backups/school-${STAMP}.sqlite'"
  ${SUDO}rm -f ${DATA_DIR}/school.sqlite ${DATA_DIR}/school.sqlite-wal ${DATA_DIR}/school.sqlite-shm
fi
if [ -f /root/otero_platform_data/school.sqlite ]; then
  ${SUDO}mkdir -p ${DATA_DIR}/backups/legacy-${STAMP}
  ${SUDO}cp -a /root/otero_platform_data/school.sqlite* ${DATA_DIR}/backups/legacy-${STAMP}/
fi
${SUDO}chown -R ${APP_USER}:${APP_USER} ${DATA_DIR}
${SUDO}chmod -R go-rwx ${DATA_DIR}
EOF
elif [ "${PRESERVE_DB:-1}" = "1" ]; then
  # Migrate the data from the previous Docker volume, if it exists.
  ssh -p "${DEPLOY_PORT}" "${TARGET}" "bash -s" <<EOF
set -euo pipefail
if [ ! -f ${DATA_DIR}/school.sqlite ] && [ -f /root/otero_platform_data/school.sqlite ]; then
  ${SUDO}cp -a /root/otero_platform_data/school.sqlite* ${DATA_DIR}/
fi
${SUDO}chown -R ${APP_USER}:${APP_USER} ${DATA_DIR}
${SUDO}chmod -R go-rwx ${DATA_DIR}
EOF
fi

echo "==> Installing environment file"
scp -P "${DEPLOY_PORT}" .env "${TARGET}:${REMOTE_TMP}.env"
ssh -p "${DEPLOY_PORT}" "${TARGET}" \
  "${SUDO}install -m 600 -o root -g root ${REMOTE_TMP}.env ${ENV_DIR}/.env && rm -f ${REMOTE_TMP}.env"

echo "==> Installing systemd service"
ssh -p "${DEPLOY_PORT}" "${TARGET}" "cat > ${REMOTE_TMP}.service" <<EOF
[Unit]
Description=Otero Ediciones platform
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=${APP_USER}
Group=${APP_USER}
WorkingDirectory=${APP_DIR}/current
EnvironmentFile=${ENV_DIR}/.env
Environment=DB_PATH=${DATA_DIR}/school.sqlite
Environment=LISTEN_ADDR=127.0.0.1:3000
Environment=TZ=America/La_Paz
Environment=TRUST_PROXY=true
ExecStart=${APP_DIR}/current/goplate
Restart=on-failure
RestartSec=3
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=${DATA_DIR}

[Install]
WantedBy=multi-user.target
EOF
ssh -p "${DEPLOY_PORT}" "${TARGET}" \
  "${SUDO}install -m 644 ${REMOTE_TMP}.service /etc/systemd/system/${SERVICE_NAME}.service && rm -f ${REMOTE_TMP}.service"

ssh -p "${DEPLOY_PORT}" "${TARGET}" \
  "${SUDO}ln -sfn ${RELEASE_DIR} ${APP_DIR}/current && ${SUDO}systemctl daemon-reload && ${SUDO}systemctl enable ${SERVICE_NAME} && ${SUDO}systemctl restart ${SERVICE_NAME}"

echo "==> Waiting for health check"
if ! ssh -p "${DEPLOY_PORT}" "${TARGET}" "curl -fsS --max-time 15 http://127.0.0.1:3000/healthz >/dev/null"; then
  ssh -p "${DEPLOY_PORT}" "${TARGET}" "${SUDO}journalctl -u ${SERVICE_NAME} -n 80 --no-pager" || true
  fail "service did not become healthy"
fi

echo "Deployment complete."
echo "Reverse proxy target: http://127.0.0.1:3000"
echo "Set COOKIE_SECURE=true in .env when the public site uses HTTPS."
echo "If your proxy used the old Docker container name, point it to 127.0.0.1:3000 now."
