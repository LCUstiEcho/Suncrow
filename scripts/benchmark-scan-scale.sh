#!/usr/bin/env bash
# Reproducible scan-scale benchmark. It only uses a local synthetic DNS server
# and 127.0.0.1, so it never selects or scans an external target.
set -euo pipefail
cd "$(dirname "$0")/.."

usage() {
  cat <<'EOF'
Usage:
  scripts/benchmark-scan-scale.sh [options]

Options:
  --suite dns|ports|all           (default: all)
  --dns-sizes 1000,20000,100000   (default: 1000,20000,100000)
  --port-engines naabu,rustscan   (default: naabu,rustscan)
  --port-modes top:1000,full      (default: top:1000,full)
  --repeat <count>                (default: 3)
  --dns-port <port>               (default: 15353)
  --service <compose service>     (default: suncrow-scan-node)
  --image <engine image>          (rustscan only)
  --raw-output <path>             keep the raw JSONL samples at this path
  -h, --help

The benchmark is local-only:
  - DNS uses dnsmasq on 127.0.0.1 and the synthetic root "bench.test";
  - port scans use 127.0.0.1.

It prints one JSON document containing environment metadata, raw samples and
median summary. It does not upload results or change scan jobs.
EOF
}

suite="all"
dns_sizes="1000,20000,100000"
port_engines="naabu,rustscan"
port_modes="top:1000,full"
repeat=3
dns_port=15353
service="${SUNCROW_SCAN_SERVICE:-suncrow-scan-node}"
image="${SUNCROW_SCAN_BENCH_ENGINE_IMAGE:-suncrow-scan-engine:local}"
raw_output=""

while (($# > 0)); do
  case "$1" in
    --suite) suite="${2:-}"; shift 2 ;;
    --dns-sizes) dns_sizes="${2:-}"; shift 2 ;;
    --port-engines) port_engines="${2:-}"; shift 2 ;;
    --port-modes) port_modes="${2:-}"; shift 2 ;;
    --repeat) repeat="${2:-}"; shift 2 ;;
    --dns-port) dns_port="${2:-}"; shift 2 ;;
    --service) service="${2:-}"; shift 2 ;;
    --image) image="${2:-}"; shift 2 ;;
    --raw-output) raw_output="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

case "$suite" in
  dns|ports|all) ;;
  *) echo "--suite must be dns, ports or all" >&2; exit 2 ;;
esac
if [[ ! "$repeat" =~ ^[1-9][0-9]*$ ]] || ((repeat > 10)); then
  echo "--repeat must be between 1 and 10" >&2
  exit 2
fi
if [[ ! "$dns_port" =~ ^[1-9][0-9]*$ ]] || ((dns_port > 65535)); then
  echo "--dns-port must be between 1 and 65535" >&2
  exit 2
fi
if [[ ! "$service" =~ ^[A-Za-z0-9_.-]+$ ]]; then
  echo "--service must be a Docker Compose service name" >&2
  exit 2
fi

if [[ "$suite" == "dns" || "$suite" == "all" ]]; then
  command -v dnsmasq >/dev/null 2>&1 || {
    echo "dnsmasq is required for the local DNS benchmark" >&2
    exit 127
  }
fi

raw="$(mktemp /tmp/suncrow-scan-scale.XXXXXX.jsonl)"
if [[ -n "$raw_output" ]]; then
  raw="$raw_output"
  : >"$raw"
fi
dns_log="$(mktemp /tmp/suncrow-dnsbench.XXXXXX.log)"
node_script="$(mktemp /tmp/suncrow-bench-node.XXXXXX.sh)"
cp scripts/benchmark-scan-node.sh "$node_script"
chmod +x "$node_script"
dns_pid=""
cleanup() {
  if [[ -n "$dns_pid" ]]; then
    kill "$dns_pid" 2>/dev/null || true
    wait "$dns_pid" 2>/dev/null || true
  fi
  if [[ -z "$raw_output" ]]; then
    rm -f "$raw"
  fi
  rm -f "$dns_log" "$node_script"
}
trap cleanup EXIT INT TERM

run_dns() {
  dnsmasq --no-daemon \
    --port="$dns_port" \
    --listen-address=127.0.0.1 \
    --bind-interfaces \
    --no-resolv --no-hosts \
    --address=/#/127.0.0.1 >"$dns_log" 2>&1 &
  dns_pid=$!
  sleep 1
  if ! kill -0 "$dns_pid" 2>/dev/null; then
    cat "$dns_log" >&2
    echo "failed to start dnsmasq on 127.0.0.1:$dns_port" >&2
    exit 1
  fi

  local size path
  IFS=',' read -r -a sizes <<<"$dns_sizes"
  for size in "${sizes[@]}"; do
    if [[ ! "$size" =~ ^[1-9][0-9]*$ ]] || ((size > 200000)); then
      echo "invalid DNS size: $size (1..200000)" >&2
      exit 2
    fi
    path="/tmp/suncrow-bench-dns-${size}.txt"
    docker compose --profile scan exec -T "$service" sh -c \
      "awk -v n='$size' 'BEGIN { for (i = 0; i < n; i++) printf \"bench-%06d\\n\", i }' > '$path'"
    "$node_script" \
      --engine dnsx --target bench.test --wordlist "$path" \
      --resolver "127.0.0.1:$dns_port" --repeat "$repeat" \
      --label "dnsx-${size}" --service "$service" \
      --i-authorize-target >>"$raw"
  done
}

run_ports() {
  local engine mode label
  IFS=',' read -r -a engines <<<"$port_engines"
  IFS=',' read -r -a modes <<<"$port_modes"
  for engine in "${engines[@]}"; do
    if [[ "$engine" != "naabu" && "$engine" != "rustscan" ]]; then
      echo "invalid port engine: $engine" >&2
      exit 2
    fi
    for mode in "${modes[@]}"; do
      label="${engine}-${mode//:/}"
      "$node_script" \
        --engine "$engine" --target 127.0.0.1 --ports "$mode" \
        --repeat "$repeat" --label "$label" --service "$service" --image "$image" \
        --i-authorize-target >>"$raw"
    done
  done
}

if [[ "$suite" == "dns" || "$suite" == "all" ]]; then
  run_dns
fi
if [[ "$suite" == "ports" || "$suite" == "all" ]]; then
  run_ports
fi

python3 - "$raw" "$suite" <<'PY'
import json
import os
import platform
import statistics
import subprocess
import sys

raw_path, suite = sys.argv[1], sys.argv[2]
samples = [json.loads(line) for line in open(raw_path, encoding="utf-8") if line.strip()]
groups = {}
for sample in samples:
    groups.setdefault(sample["label"], []).append(sample)

def median(values):
    return statistics.median(values) if values else None

results = []
for label, rows in sorted(groups.items()):
    results.append({
        "label": label,
        "engine": rows[0]["engine"],
        "samples": len(rows),
        "input_entries": rows[0]["input_entries"],
        "elapsed_ms_median": median([row["elapsed_ms"] for row in rows]),
        "elapsed_ms_min": min(row["elapsed_ms"] for row in rows),
        "elapsed_ms_max": max(row["elapsed_ms"] for row in rows),
        "entries_per_second_median": median([row["entries_per_second"] for row in rows]),
        "results_median": median([row["results"] for row in rows]),
        "exit_codes": sorted({row["exit_code"] for row in rows}),
    })

def mem_mib():
    try:
        with open("/proc/meminfo", encoding="ascii") as fh:
            for line in fh:
                if line.startswith("MemTotal:"):
                    return round(int(line.split()[1]) / 1024)
    except OSError:
        pass
    return None

try:
    commit = subprocess.check_output(["git", "rev-parse", "--short", "HEAD"], text=True).strip()
except (OSError, subprocess.CalledProcessError):
    commit = ""

print(json.dumps({
    "suite": suite,
    "environment": {
        "commit": commit,
        "hostname": platform.node(),
        "platform": platform.platform(),
        "cpu_count": os.cpu_count(),
        "memory_mib": mem_mib(),
    },
    "results": results,
    "samples": samples,
}, ensure_ascii=False, sort_keys=True))
PY
