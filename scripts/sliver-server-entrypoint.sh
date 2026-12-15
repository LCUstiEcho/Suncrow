#!/usr/bin/env bash
set -euo pipefail

umask 077

root="${SLIVER_ROOT_DIR:-/var/lib/sliver}"
port="${SLIVER_GRPC_PORT:-31337}"
operator_name="${SLIVER_OPERATOR_NAME:-suncrow-default}"
operator_host="${SLIVER_OPERATOR_HOST:-sliver-server}"
operator_file="${SLIVER_OPERATOR_FILE:-${root}/suncrow-operator.json}"
bootstrap_dir="${SUNCROW_C2_BOOTSTRAP_DIR:-/run/suncrow-bootstrap}"
bootstrap_file="${SUNCROW_C2_BOOTSTRAP_FILE:-${bootstrap_dir}/default-provider.json}"
bin="${SLIVER_SERVER_BIN:-/usr/local/bin/sliver-server}"

case "$port" in
  ''|*[!0-9]*)
    echo "[sliver-server] SLIVER_GRPC_PORT must be numeric, got '$port'" >&2
    exit 1
    ;;
esac

mkdir -p "$root" "$bootstrap_dir" "$(dirname "$operator_file")" "$(dirname "$bootstrap_file")"
chmod 700 "$root" "$bootstrap_dir" 2>/dev/null || true

export SLIVER_ROOT_DIR="$root"

daemon_pid=""
stopping=0
stop_daemon() {
  stopping=1
  if [ -n "$daemon_pid" ] && kill -0 "$daemon_pid" 2>/dev/null; then
    kill -TERM "$daemon_pid" 2>/dev/null || true
  fi
}
trap stop_daemon INT TERM

valid_operator_file() {
  local file="$1"
  [ -s "$file" ] || return 1
  grep -q '"certificate"' "$file" || return 1
  grep -q '"private_key"' "$file" || return 1
  grep -q '"ca_certificate"' "$file" || return 1
  grep -q '"token"' "$file" || return 1
}

generate_operator_file() {
  local tmp="${operator_file}.tmp.$$"
  rm -f "$tmp"
  if ! "$bin" operator \
      --name "$operator_name" \
      --lhost "$operator_host" \
      --lport "$port" \
      --permissions all \
      --output stdout >"$tmp" 2>/dev/null; then
    rm -f "$tmp"
    return 1
  fi
  if ! valid_operator_file "$tmp"; then
    rm -f "$tmp"
    return 1
  fi
  chmod 600 "$tmp"
  mv -f "$tmp" "$operator_file"
}

echo "[sliver-server] starting gRPC on 0.0.0.0:${port}"
"$bin" daemon -l 0.0.0.0 -p "$port" &
daemon_pid=$!

ready=0
for ((attempt = 1; attempt <= 180; attempt++)); do
  if [ "$stopping" -eq 1 ]; then
    wait "$daemon_pid" 2>/dev/null || true
    exit 0
  fi
  if ! kill -0 "$daemon_pid" 2>/dev/null; then
    echo "[sliver-server] daemon exited before gRPC became ready" >&2
    wait "$daemon_pid" || true
    exit 1
  fi
  if (exec 3<>"/dev/tcp/127.0.0.1/${port}") 2>/dev/null; then
    ready=1
    break
  fi
  sleep 1
done

if [ "$ready" -ne 1 ]; then
  echo "[sliver-server] gRPC did not become ready within 180s" >&2
  stop_daemon
  wait "$daemon_pid" 2>/dev/null || true
  exit 1
fi

if ! valid_operator_file "$operator_file"; then
  echo "[sliver-server] generating operator profile ${operator_name}"
  generated=0
  for ((attempt = 1; attempt <= 15; attempt++)); do
    if generate_operator_file; then
      generated=1
      break
    fi
    sleep 1
  done
  if [ "$generated" -ne 1 ]; then
    echo "[sliver-server] failed to generate the default operator profile" >&2
    stop_daemon
    wait "$daemon_pid" 2>/dev/null || true
    exit 1
  fi
fi

tmp_bootstrap="${bootstrap_file}.tmp.$$"
rm -f "$tmp_bootstrap"
cp "$operator_file" "$tmp_bootstrap"
chmod 600 "$tmp_bootstrap"
mv -f "$tmp_bootstrap" "$bootstrap_file"
echo "[sliver-server] default operator profile ready"

status=0
wait "$daemon_pid" || status=$?
if [ "$stopping" -eq 1 ] && [ "$status" -gt 128 ]; then
  wait "$daemon_pid" 2>/dev/null || status=$?
fi
exit "$status"
