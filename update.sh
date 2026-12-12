#!/usr/bin/env bash
set -euo pipefail

# Update an existing deployment. Builds locally, optionally backs up the DB,
# publishes a new release directory, switches the "current" symlink and rolls
# back if the health check fails.
#
# Usage:
#   ./update.sh
#
#   DEPLOY_HOST (and optionally DEPLOY_USER/DEPLOY_PORT) are read from .env when
#   they are not already set in the environment, so they do not need to be typed
#   on every run.
#
# Options:
#   DEPLOY_PORT=22
#   APP_ARCH=amd64
#   UPDATE_ENV=1        also replace /etc/otero-platform/.env with the local .env
#   BACKUP_DB=1         back up the database before updating (opt-in)
#
# The old release directories are kept for manual rollback.

# Read a value from the local .env file, preferring an existing environment
# value. This lets DEPLOY_HOST/DEPLOY_USER/DEPLOY_PORT live in .env so they do
# not have to be typed on every update.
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
if [ "${UPDATE_ENV:-0}" = "1" ] && [ ! -f .env ]; then
  fail "UPDATE_ENV=1 requires a local .env"
fi

if [ -x static/css/tailwindcss ]; then
  ./static/css/tailwindcss -i static/css/input.css -o static/css/output.css >/dev/null
fi

echo "==> Running Go checks"
go vet ./...
go test ./...
mkdir -p bin
CGO_ENABLED=0 GOOS=linux GOARCH="${APP_ARCH}" \
  go build -trimpath -ldflags="-s -w" -o bin/goplate .

if [ "${BACKUP_DB:-0}" = "1" ]; then
  echo "==> Backing up the database"
  ssh -p "${DEPLOY_PORT}" "${TARGET}" "bash -s" <<EOF
set -euo pipefail
${SUDO}mkdir -p ${DATA_DIR}/backups
if [ -f ${DATA_DIR}/school.sqlite ]; then
  ${SUDO}sqlite3 ${DATA_DIR}/school.sqlite ".backup '${DATA_DIR}/backups/school-${STAMP}.sqlite'"
  ${SUDO}chmod 600 ${DATA_DIR}/backups/school-${STAMP}.sqlite
fi
EOF
fi

PREVIOUS="$(ssh -p "${DEPLOY_PORT}" "${TARGET}" "readlink -f ${APP_DIR}/current 2>/dev/null || true")"

echo "==> Ensuring system packages"
ssh -p "${DEPLOY_PORT}" "${TARGET}" "bash -s" <<EOF
set -euo pipefail
if command -v apt-get >/dev/null 2>&1; then
  ${SUDO}DEBIAN_FRONTEND=noninteractive apt-get update -qq
  ${SUDO}DEBIAN_FRONTEND=noninteractive apt-get install -y qpdf poppler-utils >/dev/null
fi
EOF

echo "==> Uploading release ${STAMP}"
ssh -p "${DEPLOY_PORT}" "${TARGET}" "rm -rf ${REMOTE_TMP} && mkdir -p ${REMOTE_TMP}"
rsync -az -e "ssh -p ${DEPLOY_PORT}" bin/goplate "${TARGET}:${REMOTE_TMP}/goplate"
rsync -az -e "ssh -p ${DEPLOY_PORT}" --delete --exclude 'css/tailwindcss' static/ "${TARGET}:${REMOTE_TMP}/static/"
ssh -p "${DEPLOY_PORT}" "${TARGET}" \
  "${SUDO}rm -rf ${RELEASE_DIR} && ${SUDO}mv ${REMOTE_TMP} ${RELEASE_DIR} && ${SUDO}chown -R ${APP_USER}:${APP_USER} ${RELEASE_DIR}"

if [ "${UPDATE_ENV:-0}" = "1" ]; then
  echo "==> Updating environment file"
  scp -P "${DEPLOY_PORT}" .env "${TARGET}:${REMOTE_TMP}.env"
  ssh -p "${DEPLOY_PORT}" "${TARGET}" \
    "${SUDO}install -m 600 -o root -g root ${REMOTE_TMP}.env ${ENV_DIR}/.env && rm -f ${REMOTE_TMP}.env"
fi

echo "==> Switching release"
ssh -p "${DEPLOY_PORT}" "${TARGET}" "${SUDO}ln -sfn ${RELEASE_DIR} ${APP_DIR}/current"
if ! ssh -p "${DEPLOY_PORT}" "${TARGET}" "${SUDO}systemctl restart ${SERVICE_NAME}"; then
  if [ -n "${PREVIOUS}" ]; then
    ssh -p "${DEPLOY_PORT}" "${TARGET}" \
      "${SUDO}ln -sfn ${PREVIOUS} ${APP_DIR}/current && ${SUDO}systemctl restart ${SERVICE_NAME}" || true
  fi
  fail "systemctl restart failed; inspect journalctl -u ${SERVICE_NAME}"
fi

echo "==> Waiting for health check"
if ! ssh -p "${DEPLOY_PORT}" "${TARGET}" "curl -fsS --max-time 15 http://127.0.0.1:3000/healthz >/dev/null"; then
  echo "Health check failed; rolling back." >&2
  if [ -n "${PREVIOUS}" ]; then
    ssh -p "${DEPLOY_PORT}" "${TARGET}" \
      "${SUDO}ln -sfn ${PREVIOUS} ${APP_DIR}/current && ${SUDO}systemctl restart ${SERVICE_NAME}" || true
  fi
  ssh -p "${DEPLOY_PORT}" "${TARGET}" "${SUDO}journalctl -u ${SERVICE_NAME} -n 80 --no-pager" || true
  fail "update failed"
fi

echo "Update complete: ${STAMP}"
