#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

if ! command -v go >/dev/null 2>&1; then
  echo "ERROR: Go is not installed or not on PATH." >&2
  exit 1
fi
if ! command -v npm >/dev/null 2>&1; then
  echo "ERROR: npm is not installed or not on PATH." >&2
  exit 1
fi

echo "==> Building Go packages"
go build ./...

echo "==> Running go vet"
go vet ./...

echo "==> Running Go tests"
go test -count=1 ./...

echo "==> Installing browser-test dependencies"
if [ -f package-lock.json ]; then
  npm ci
else
  npm install
fi
npx playwright install chromium

echo "==> Running Playwright browser tests"
npm run test:e2e

echo
echo "All tests passed."
