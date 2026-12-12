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

# Reuse one SSH connection for every remote command so the password is asked at
# most once per run. Works with both password and key authentication.
SSH_CONTROL_DIR="${TMPDIR:-/tmp}/${APP_NAME}-ssh"
(umask 077 && mkdir -p "${SSH_CONTROL_DIR}")
SSH_CONTROL_OPTS=(-o ControlMaster=auto -o ControlPath="${SSH_CONTROL_DIR}/%r@%h:%p" -o ControlPersist=1800)
ssh() {
  command ssh "${SSH_CONTROL_OPTS[@]}" "$@"
}
RSYNC_RSH="ssh -p ${DEPLOY_PORT} ${SSH_CONTROL_OPTS[*]}"
cleanup_ssh_master() { ssh -O exit "${TARGET}" >/dev/null 2>&1 || true; }
trap cleanup_ssh_master EXIT

if [ "${DEPLOY_USER}" = "root" ]; then SUDO=""; else SUDO="sudo "; fi

fail() { echo "ERROR: $*" >&2; exit 1; }

for cmd in go rsync ssh scp; do
  command -v "$cmd" >/dev/null 2>&1 || fail "missing local command: $cmd"
done
if [ "${UPDATE_ENV:-0}" = "1" ] && [ ! -f .env ]; then
  fail "UPDATE_ENV=1 requires a local .env"
fi

echo "==> Connecting to ${TARGET} (the password is asked once)"
if ! ssh -p "${DEPLOY_PORT}" "${TARGET}" "true"; then
  fail "could not connect to ${TARGET}; check DEPLOY_HOST/DEPLOY_USER/DEPLOY_PORT and the password or SSH key"
fi
echo "    SSH connection established."

echo "==> Verifying systemd service ${SERVICE_NAME}"
if ! ssh -p "${DEPLOY_PORT}" "${TARGET}" "test -f /etc/systemd/system/${SERVICE_NAME}.service"; then
  fail "service ${SERVICE_NAME} is not installed on ${DEPLOY_HOST}; run ./deploy.sh first to install it"
fi
if ! ssh -p "${DEPLOY_PORT}" "${TARGET}" "systemctl is-enabled --quiet ${SERVICE_NAME}"; then
  echo "    Service is not enabled; enabling it so it starts on boot."
  ssh -p "${DEPLOY_PORT}" "${TARGET}" "${SUDO}systemctl enable ${SERVICE_NAME}"
fi
echo "    Service is installed and enabled (starts automatically after a reboot)."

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
rsync -az -e "${RSYNC_RSH}" bin/goplate "${TARGET}:${REMOTE_TMP}/goplate"
rsync -az -e "${RSYNC_RSH}" --delete --exclude 'css/tailwindcss' static/ "${TARGET}:${REMOTE_TMP}/static/"
ssh -p "${DEPLOY_PORT}" "${TARGET}" \
  "${SUDO}mkdir -p ${APP_DIR}/releases && ${SUDO}rm -rf ${RELEASE_DIR} && ${SUDO}mv ${REMOTE_TMP} ${RELEASE_DIR} && ${SUDO}chown -R ${APP_USER}:${APP_USER} ${RELEASE_DIR}"
echo "    Release uploaded to ${RELEASE_DIR}."

if [ "${UPDATE_ENV:-0}" = "1" ]; then
  echo "==> Updating environment file"
  scp -P "${DEPLOY_PORT}" "${SSH_CONTROL_OPTS[@]}" .env "${TARGET}:${REMOTE_TMP}.env"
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
echo "    Service restarted."

echo "==> Waiting for health check (up to 60s)"
healthy=""
for attempt in {1..30}; do
  if ssh -p "${DEPLOY_PORT}" "${TARGET}" "curl -fsS --max-time 2 http://127.0.0.1:3000/healthz >/dev/null 2>&1"; then
    healthy="yes"
    break
  fi
  sleep 2
done
if [ -z "$healthy" ]; then
  echo "Health check failed; showing service status and logs." >&2
  ssh -p "${DEPLOY_PORT}" "${TARGET}" "systemctl status ${SERVICE_NAME} --no-pager -l | head -n 40 || true; echo '--- journal ---'; journalctl -u ${SERVICE_NAME} -n 120 --no-pager || true" || true
  if [ -n "${PREVIOUS}" ]; then
    echo "Rolling back to ${PREVIOUS}." >&2
    ssh -p "${DEPLOY_PORT}" "${TARGET}" \
      "${SUDO}ln -sfn ${PREVIOUS} ${APP_DIR}/current && ${SUDO}systemctl restart ${SERVICE_NAME}" || true
  fi
  fail "update failed: service did not become healthy"
fi
echo "    Service is healthy."

echo "Update complete: ${STAMP}"
