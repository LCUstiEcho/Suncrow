#!/usr/bin/env bash
# Download and atomically install a country MMDB.
#
# Default: DB-IP Lite Country (keyless, CC BY 4.0). Optional: MaxMind
# GeoLite2-Country with a license key. Existing data is kept when any step
# fails. The running server detects the new file within its check interval;
# use the Settings > GeoIP "Reload" button to apply it immediately.
#
# Usage (the data directory is root-owned in the Compose deployment):
#   sudo scripts/geoip-update.sh [--source dbip|maxmind] [--license-key KEY]
#                                [--data-dir DIR] [--force]
set -euo pipefail

SOURCE="dbip"
LICENSE_KEY="${SUNCROW_MAXMIND_LICENSE_KEY:-}"
DATA_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/data"
FORCE=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --source) SOURCE="${2:-}"; shift 2 ;;
    --license-key) LICENSE_KEY="${2:-}"; shift 2 ;;
    --data-dir) DATA_DIR="${2:-}"; shift 2 ;;
    --force) FORCE=1; shift ;;
    -h|--help) sed -n '2,15p' "$0"; exit 0 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

case "$SOURCE" in
  dbip|dbip-lite) SOURCE="dbip" ;;
  maxmind|geolite2) SOURCE="maxmind" ;;
  *) echo "unsupported source: $SOURCE" >&2; exit 2 ;;
esac
if [[ "$SOURCE" == "maxmind" && -z "$LICENSE_KEY" ]]; then
  echo "MaxMind requires --license-key or SUNCROW_MAXMIND_LICENSE_KEY" >&2
  exit 2
fi

for bin in curl sha256sum tar gzip date mktemp mv grep tail sed find awk head wc tr chmod; do
  command -v "$bin" >/dev/null || { echo "missing required command: $bin" >&2; exit 1; }
done

GEO_DIR="$DATA_DIR/geoip"
mkdir -p "$GEO_DIR"
chmod 755 "$GEO_DIR" || true
if [[ ! -w "$GEO_DIR" ]]; then
  echo "no write permission to $GEO_DIR; run with sudo or use Settings > GeoIP update" >&2
  exit 1
fi

WORK="$(mktemp -d "$GEO_DIR/.update.XXXXXX")"
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

fetch_dbip() {
  local month url out="$WORK/dbip.mmdb"
  for offset in 0 1; do
    month="$(date -u -d "-${offset} month" +%Y-%m 2>/dev/null || date -u -v-"${offset}"m +%Y-%m)"
    url="https://download.db-ip.com/free/dbip-country-lite-${month}.mmdb.gz"
    if curl -fsSL --retry 3 --connect-timeout 20 --max-time 600 -o "$WORK/dbip.mmdb.gz" "$url"; then
      gzip -dc "$WORK/dbip.mmdb.gz" > "$out" || return 1
      URL="$url"
      return 0
    fi
  done
  return 1
}

fetch_maxmind() {
  local out="$WORK/maxmind.mmdb"
  local download="https://download.maxmind.com/app/geoip_download?edition_id=GeoLite2-Country&license_key=${LICENSE_KEY}&suffix=tar.gz"
  # Never write the license key into the world-readable manifest.
  URL="https://download.maxmind.com/app/geoip_download?edition_id=GeoLite2-Country&suffix=tar.gz"
  curl -fsSL --retry 3 --connect-timeout 20 --max-time 600 -o "$WORK/maxmind.tar.gz" "$download"
  tar -xzf "$WORK/maxmind.tar.gz" -C "$WORK"
  local found
  found="$(find "$WORK" -type f -name '*.mmdb' | head -n1)"
  [[ -n "$found" ]] || { echo "MaxMind archive contained no .mmdb" >&2; return 1; }
  cp "$found" "$out"
}

if [[ "$SOURCE" == "dbip" ]]; then
  fetch_dbip || { echo "DB-IP download failed" >&2; exit 1; }
  EDITION="DB-IP Lite Country"
  LICENSE="CC BY 4.0"
  DEST="$GEO_DIR/dbip-country-lite.mmdb"
else
  fetch_maxmind
  EDITION="GeoLite2 Country"
  LICENSE="GeoLite2 EULA"
  DEST="$GEO_DIR/GeoLite2-Country.mmdb"
fi

SRC="$WORK/${SOURCE}.mmdb"
SIZE="$(wc -c < "$SRC" | tr -d ' ')"
if [[ "$SIZE" -lt 1024 ]]; then
  echo "downloaded database is too small ($SIZE bytes)" >&2
  exit 1
fi
# MMDB files start with a metadata offset, not a fixed magic; the metadata
# marker lives near EOF. OpenSSL/od-based magic checks reject valid DB-IP files.
if ! tail -c 4096 "$SRC" | grep -aq 'MaxMind.com'; then
  echo "downloaded file is not an MMDB (missing MaxMind.com marker)" >&2
  exit 1
fi
SUM="$(sha256sum "$SRC" | awk '{print $1}')"
OLD_SUM=""
[[ -f "$DEST" ]] && OLD_SUM="$(sha256sum "$DEST" | awk '{print $1}')"
NOW="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
FETCHED_AT="$NOW"

if [[ "$SUM" == "$OLD_SUM" && "$FORCE" -ne 1 ]]; then
  echo "GeoIP database is already current ($SUM)"
  if [[ -f "$GEO_DIR/geoip.json" ]]; then
    OLD_FETCHED="$(sed -n 's/.*"fetched_at"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$GEO_DIR/geoip.json" | head -n1)"
    [[ -n "$OLD_FETCHED" ]] && FETCHED_AT="$OLD_FETCHED"
  fi
else
  chmod 644 "$SRC"
  mv -f "$SRC" "$DEST"
  echo "installed $DEST ($SIZE bytes, sha256 $SUM)"
fi

cat > "$WORK/geoip.json" <<JSON
{
  "source": "$SOURCE",
  "edition": "$EDITION",
  "url": "${URL:-manual}",
  "sha256": "$SUM",
  "fetched_at": "$FETCHED_AT",
  "checked_at": "$NOW",
  "license": "$LICENSE"
}
JSON
chmod 644 "$WORK/geoip.json"
mv -f "$WORK/geoip.json" "$GEO_DIR/geoip.json"
echo "wrote $GEO_DIR/geoip.json"
