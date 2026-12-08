#!/usr/bin/env bash
# Reset Suncrow runtime state and optionally run a fresh install.
#
# This removes PostgreSQL data, containers, networks, .env, keys and the
# bind-mounted runtime directories. Source files, skills/, backups/ and the
# Docker image cache are kept.
#
# Usage:
#   ./reinstall.sh                 interactive reset, backup first, install after
#   ./reinstall.sh --yes           non-interactive reset and install with defaults
#   ./reinstall.sh --no-install    reset only; run ./install.sh yourself
#   ./reinstall.sh --no-backup     skip the automatic backup
#   ./reinstall.sh --purge-external
#                                  also remove custom workspace/scan roots outside
#                                  this checkout (read from .env)
#   ./reinstall.sh --dry-run       print what would be removed and exit
set -euo pipefail
cd "$(cd "$(dirname "$0")" && pwd)"

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*"; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }

usage(){ sed -n '2,16p' "$0" | sed -E 's/^# ?//'; }

ASSUME_YES=0
BACKUP=1
INSTALL=1
DRY_RUN=0
PURGE_EXTERNAL=0

while [ $# -gt 0 ]; do
  case "$1" in
    -y|--yes) ASSUME_YES=1 ;;
    --backup) BACKUP=1 ;;
    --no-backup) BACKUP=0 ;;
    --no-install) INSTALL=0 ;;
    --purge-external) PURGE_EXTERNAL=1 ;;
    --dry-run) DRY_RUN=1 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (use --help)" ;;
  esac
  shift
done

COMPOSE_CMD=()
detect_compose(){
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

env_value(){
  local key="$1"
  [ -f .env ] || return 0
  sed -n "s/^${key}=//p" .env 2>/dev/null | tail -n1 \
    | tr -d '\r' | sed 's/^"//; s/"$//'
}

absolute_path(){
  local p="$1"
  case "$p" in
    '') return 1 ;;
    /*) printf '%s\n' "$p" ;;
    *) printf '%s/%s\n' "$PWD" "${p#./}" ;;
  esac
}

normalize_path(){
  local p="$1"
  if command -v realpath >/dev/null 2>&1 && realpath -m -- "$p" >/dev/null 2>&1; then
    realpath -m -- "$p"
    return
  fi
  case "/$p/" in
    *'/../'*|*'/..'*) die "refusing to remove a path containing '..': $p" ;;
  esac
  printf '%s\n' "$p"
}

validate_path(){
  local p="$1"
  case "$p" in
    ''|'/'|'.'|'..'|'/bin'|'/boot'|'/dev'|'/etc'|'/home'|'/lib'|'/lib64'|\
    '/opt'|'/proc'|'/root'|'/run'|'/sbin'|'/srv'|'/sys'|'/tmp'|'/usr'|'/var'|\
    '/var/lib'|'/var/log'|'/var/tmp'|"$PWD"|"$HOME")
      die "refusing to remove unsafe path: ${p:-<empty>}" ;;
  esac
  case "$p" in
    *$'\n'*) die "refusing to remove a path containing a newline" ;;
  esac
  case "$PWD/" in
    "$p"/*) die "refusing to remove an ancestor of this checkout: $p" ;;
  esac
  case "$HOME/" in
    "$p"/*) die "refusing to remove an ancestor of the home directory: $p" ;;
  esac
}

PROJECT="${COMPOSE_PROJECT_NAME:-$(basename "$PWD")}"
if [ -f .env ]; then
  saved_project="$(env_value COMPOSE_PROJECT_NAME)"
  [ -n "$saved_project" ] && PROJECT="$saved_project"
fi
PROJECT="$(printf '%s' "$PROJECT" | tr '[:upper:]' '[:lower:]' | tr -c 'a-z0-9_-' '-')"
[ -n "$PROJECT" ] || PROJECT="suncrow"

LOCAL_PATHS=(
  "$PWD/data"
  "$PWD/keys"
  "$PWD/.env"
  "$PWD/scan-work"
  "$PWD/scan-secrets"
  "$PWD/tmp-build"
  "$PWD/scheduler_state.json"
)

EXTERNAL_PATHS=()
for key in SUNCROW_SCAN_WORK_ROOT SUNCROW_HOST_WORKSPACE_ROOT SUNCROW_HOST_AUDIT_ROOT; do
  value="$(env_value "$key")"
  [ -n "$value" ] || continue
  path="$(absolute_path "$value")" || continue
  path="$(normalize_path "$path")"
  case "$path" in
    "$PWD"/*) continue ;;
  esac
  duplicate=0
  for existing in "${EXTERNAL_PATHS[@]:-}"; do
    [ "$existing" = "$path" ] && duplicate=1
  done
  [ "$duplicate" -eq 1 ] || EXTERNAL_PATHS+=("$path")
done
for path in "${EXTERNAL_PATHS[@]:-}"; do
  [ -n "$path" ] && validate_path "$path"
done

echo "Suncrow reinstall"
echo "  checkout: $PWD"
echo "  compose project: $PROJECT"
echo
echo "Will remove:"
for path in "${LOCAL_PATHS[@]}"; do
  [ -e "$path" ] && echo "  - $path"
done
echo "  - Docker containers, networks and the PostgreSQL pgdata volume for '$PROJECT'"
if [ "${#EXTERNAL_PATHS[@]}" -gt 0 ]; then
  if [ "$PURGE_EXTERNAL" -eq 1 ]; then
    echo "Also removing external runtime roots:"
  else
    echo "External runtime roots (kept unless --purge-external is set):"
  fi
  for path in "${EXTERNAL_PATHS[@]}"; do
    echo "  - $path"
  done
fi
echo "Kept: source files, skills/, backups/, Docker image cache"
echo

if [ "$DRY_RUN" -eq 1 ]; then
  info "dry run: nothing was removed"
  exit 0
fi

if [ "$ASSUME_YES" -ne 1 ]; then
  printf 'Type RESET to permanently remove this runtime state: '
  read -r answer || answer=""
  [ "$answer" = "RESET" ] || die "aborted"
fi

if command -v docker >/dev/null 2>&1; then
  docker info >/dev/null 2>&1 \
    || die "Docker is installed but not accessible; start Docker or fix the docker-group permissions first"
else
  warn "docker not found; Docker resources will not be removed"
fi

backup_state(){
  [ "$BACKUP" -eq 1 ] || { info "automatic backup disabled"; return 0; }
  local ts out dir items=() db_running=0 services
  ts="$(date -u +%Y%m%dT%H%M%SZ)"
  dir="backups/reinstall-$ts"
  mkdir -p "$dir"

  if command -v docker >/dev/null 2>&1 && detect_compose && [ -f .env ]; then
    services="$("${COMPOSE_CMD[@]}" ps --status running --services 2>/dev/null || true)"
    if grep -qx 'postgres' <<<"$services"; then
      db_running=1
    fi
  fi

  if [ "$db_running" -eq 1 ]; then
    info "backing up PostgreSQL and data/ ..."
    if ! bash scripts/backup.sh --with-data --keep 1 --output-dir "$dir"; then
      if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
        warn "backup failed as $(id -un); retrying with sudo"
        sudo bash scripts/backup.sh --with-data --keep 1 --output-dir "$dir"
      else
        die "backup failed; rerun with --no-backup only if you do not need the old data"
      fi
    fi
  else
    warn "PostgreSQL is not running; skipping the database backup and archiving data/ directly"
    if [ -d data ]; then
      if ! tar -czf "$dir/suncrow-data-$ts.tar.gz" data; then
        if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
          warn "data archive failed as $(id -un); retrying with sudo"
          sudo tar -czf "$dir/suncrow-data-$ts.tar.gz" data
        else
          die "could not archive data/; rerun with --no-backup only if you do not need it"
        fi
      fi
      ok "wrote $dir/suncrow-data-$ts.tar.gz"
    fi
  fi

  [ -f .env ] && items+=(.env)
  [ -d keys ] && items+=(keys)
  if [ "${#items[@]}" -gt 0 ]; then
    out="$dir/suncrow-secrets-$ts.tar.gz"
    if ! tar -czf "$out" "${items[@]}"; then
      if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
        warn "secret archive failed as $(id -un); retrying with sudo"
        sudo tar -czf "$out" "${items[@]}"
      else
        die "could not write $out"
      fi
    fi
    ok "wrote $out"
  fi
  rmdir "$dir" 2>/dev/null || true
}

remove_path(){
  local path="$1" parent base
  [ -e "$path" ] || [ -L "$path" ] || return 0
  validate_path "$path"
  info "removing $path"
  if rm -rf -- "$path" 2>/dev/null; then
    return 0
  fi
  if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    parent="$(dirname "$path")"
    base="$(basename "$path")"
    info "retrying $path through a temporary container..."
    if docker run --rm -v "$parent:/work" alpine:latest \
      sh -c 'rm -rf -- "/work/$1"' _ "$base" >/dev/null 2>&1 \
      && [ ! -e "$path" ] && [ ! -L "$path" ]; then
      return 0
    fi
    warn "container-side removal failed for $path"
  fi
  if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
    warn "permission denied; retrying with sudo"
    sudo rm -rf -- "$path"
  else
    die "could not remove $path"
  fi
}

cleanup_docker(){
  command -v docker >/dev/null 2>&1 || return 0

  if detect_compose && [ -f .env ] && "${COMPOSE_CMD[@]}" config --quiet >/dev/null 2>&1; then
    info "removing the Compose stack and pgdata volume..."
    "${COMPOSE_CMD[@]}" --profile scan --profile registry down --remove-orphans --volumes \
      || warn "compose down reported an error; continuing with label-based cleanup"
  else
    warn "Compose config is unavailable; removing project resources by Docker labels"
  fi

  remove_containers(){
    local filter="$1" ids id
    ids="$(docker ps -aq --filter "$filter" 2>/dev/null || true)"
    while IFS= read -r id; do
      [ -n "$id" ] || continue
      docker rm -fv "$id" >/dev/null || warn "could not remove container $id"
    done <<<"$ids"
  }

  remove_networks(){
    local filter="$1" ids id
    ids="$(docker network ls -q --filter "$filter" 2>/dev/null || true)"
    while IFS= read -r id; do
      [ -n "$id" ] || continue
      docker network rm "$id" >/dev/null || warn "could not remove network $id"
    done <<<"$ids"
  }

  remove_volumes(){
    local filter="$1" ids id
    ids="$(docker volume ls -q --filter "$filter" 2>/dev/null || true)"
    while IFS= read -r id; do
      [ -n "$id" ] || continue
      docker volume rm "$id" >/dev/null || warn "could not remove volume $id"
    done <<<"$ids"
  }

  remove_containers 'label=suncrow.managed_by=suncrow-runner'
  remove_containers 'label=suncrow.scan=true'
  remove_containers "label=com.docker.compose.project=$PROJECT"
  remove_networks 'label=suncrow.managed_by=suncrow-runner'
  remove_networks "label=com.docker.compose.project=$PROJECT"
  remove_volumes "label=com.docker.compose.project=$PROJECT"
}

backup_state
cleanup_docker

for path in "${LOCAL_PATHS[@]}"; do
  remove_path "$path"
done
if [ "$PURGE_EXTERNAL" -eq 1 ]; then
  for path in "${EXTERNAL_PATHS[@]:-}"; do
    remove_path "$path"
  done
fi

ok "runtime state removed"

if [ "$INSTALL" -eq 1 ]; then
  echo
  info "starting a fresh install..."
  if [ "$ASSUME_YES" -eq 1 ]; then
    bash ./install.sh </dev/null
  else
    bash ./install.sh
  fi
else
  echo
  info "reset complete; run ./install.sh to create a fresh environment"
fi
