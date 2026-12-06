#!/usr/bin/env bash
# Prints per-rule intercept activity for the last N days (default 7).
# approved_pct is the share of decided approvals the operator allowed; for an
# ask rule that is also the best available false-positive proxy.
set -euo pipefail
cd "$(dirname "$0")/.."

days="${1:-7}"
case "$days" in
  ''|*[!0-9]*)
    echo "usage: $0 [days 1-365]" >&2
    exit 2
    ;;
esac
if (( days < 1 || days > 365 )); then
  echo "usage: $0 [days 1-365]" >&2
  exit 2
fi

COMPOSE_CMD=()
detect_compose() {
  local ver
  if docker compose version >/dev/null 2>&1; then
    COMPOSE_CMD=(docker compose)
    return 0
  elif command -v docker-compose >/dev/null 2>&1; then
    ver="$(docker-compose --version 2>/dev/null || true)"
    if [[ "$ver" =~ version[[:space:]]+v?([2-9]|[1-9][0-9]+)\. ]]; then
      COMPOSE_CMD=(docker-compose)
      return 0
    fi
  fi
  return 1
}
detect_compose || { echo "Compose v2 ('docker compose' or standalone 'docker-compose' v2) not found" >&2; exit 1; }

"${COMPOSE_CMD[@]}" exec -T -e SUNCROW_STATS_DAYS="$days" postgres sh -c \
  'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v days="$SUNCROW_STATS_DAYS"' \
  < hardening/intercept-stats.sql
