#!/usr/bin/env bash
set -euo pipefail

binary=$(realpath "${1:?Usage: scripts/smoke.sh /path/to/binary}")
work=$(mktemp -d)
pid=
cleanup() {
    if [[ -n "$pid" ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" || true
    fi
    rm -rf "$work"
}
trap cleanup EXIT

cd "$work"
export HOME="$work"
export PORT=18080
export STORAGE_TYPE=sqlite SQLITE_PATH="$work/gomodel.db"
export GOMODEL_MASTER_KEY=$(openssl rand -hex 32)
export GOMODEL_ENCRYPTION_KEY=$(openssl rand -base64 32)
export GOMODEL_OFFLINE=true
export ADMIN_UI_ENABLED=true

"$binary" >"$work/gomodel.log" 2>&1 &
pid=$!
base="http://127.0.0.1:$PORT"
if ! curl --fail --silent --show-error --retry 30 --retry-connrefused --retry-delay 1 --max-time 2 "$base/health"; then
    cat "$work/gomodel.log" >&2
    exit 1
fi

# Confirm the compiled dashboard still exists and the registered extension is
# authenticated; a real inference is exercised separately against llama.cpp.
curl --fail --silent --show-error --location "$base/admin/" -o /dev/null
unauth=$(curl --silent --show-error -o /dev/null -w '%{http_code}' \
    -H 'Content-Type: application/json' --data '{}' "$base/arch-router/decisions")
if [[ "$unauth" != 401 && "$unauth" != 403 ]]; then
    echo "Unexpected unauthenticated status: $unauth" >&2
    exit 1
fi
auth=$(curl --silent --show-error -o /dev/null -w '%{http_code}' \
    -H "Authorization: Bearer $GOMODEL_MASTER_KEY" \
    -H 'Content-Type: application/json' --data '{}' "$base/arch-router/decisions")
if [[ "$auth" != 400 ]]; then
    echo "Expected authenticated validation failure, got $auth" >&2
    cat "$work/gomodel.log" >&2
    exit 1
fi
printf '\nGateway, dashboard, extension route and authentication verified.\n'
