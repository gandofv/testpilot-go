#!/usr/bin/env sh
set -eu
BASE_URL="${BASE_URL:-http://127.0.0.1:8080}"
echo "[1/2] GET /api/health"
curl --fail --silent --show-error "${BASE_URL}/api/health"
echo ""
echo "[2/2] GET / (HTML)"
curl --fail --silent --show-error "${BASE_URL}/" | grep -q 'TestPilot'
echo "OK: both smoke checks passed"
