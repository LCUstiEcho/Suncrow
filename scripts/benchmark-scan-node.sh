#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage:
  scripts/benchmark-scan-node.sh --engine subfinder --target example.com --i-authorize-target
  scripts/benchmark-scan-node.sh --engine dnsx --target example.com \
      --wordlist /opt/suncrow/wordlists/subdomains-top20k.txt --i-authorize-target
  scripts/benchmark-scan-node.sh --engine dnsx --target bench.test \
      --wordlist /tmp/suncrow-bench-dns-100000.txt \
      --resolver 127.0.0.1:15353 --i-authorize-target
  scripts/benchmark-scan-node.sh --engine naabu --target 192.0.2.10 --ports 1000 --i-authorize-target
  scripts/benchmark-scan-node.sh --engine rustscan --target 192.0.2.10 --ports top:1000 --i-authorize-target

Options:
  --engine subfinder|dnsx|naabu|rustscan
  --target <authorized host/domain>
  --wordlist <path inside the scan-node container>  (dnsx only)
  --resolver <host:port>                           (dnsx only)
  --ports <1-65535|top:N|full>                     (naabu/rustscan, default: top:1000;
                                                    rustscan supports top:1000 or full)
  --label <name>                                   optional benchmark label
  --repeat <count>                                 (default: 3)
  --service <compose service>                      (default: suncrow-scan-node)
  --image <engine image>                           (rustscan only, default:
                                                    suncrow-scan-engine:local)
  --i-authorize-target                             required safety acknowledgement

The script never chooses a target. Run it only against systems you are explicitly
authorized to test. It emits one JSON object per run and does not upload results.
EOF
}

engine=""
target=""
wordlist="/opt/suncrow/wordlists/subdomains-top20k.txt"
ports="top:1000"
repeat=3
service="${SUNCROW_SCAN_SERVICE:-suncrow-scan-node}"
image="${SUNCROW_SCAN_BENCH_ENGINE_IMAGE:-suncrow-scan-engine:local}"
resolver=""
label=""
authorized=0

while (($# > 0)); do
  case "$1" in
    --engine) engine="${2:-}"; shift 2 ;;
    --target) target="${2:-}"; shift 2 ;;
    --wordlist) wordlist="${2:-}"; shift 2 ;;
    --resolver) resolver="${2:-}"; shift 2 ;;
    --ports) ports="${2:-}"; shift 2 ;;
    --label) label="${2:-}"; shift 2 ;;
    --repeat) repeat="${2:-}"; shift 2 ;;
    --service) service="${2:-}"; shift 2 ;;
    --image) image="${2:-}"; shift 2 ;;
    --i-authorize-target) authorized=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

case "$engine" in
  subfinder|dnsx|naabu|rustscan) ;;
  *) echo "--engine must be subfinder, dnsx, naabu or rustscan" >&2; exit 2 ;;
esac
if [[ -z "$target" ]]; then
  echo "--target is required" >&2
  exit 2
fi
if ((authorized != 1)); then
  echo "Refusing to run without --i-authorize-target." >&2
  echo "Only benchmark targets for which you have explicit authorization." >&2
  exit 2
fi
if [[ ! "$target" =~ ^[A-Za-z0-9._:/-]+$ ]]; then
  echo "target contains unsupported characters" >&2
  exit 2
fi
if [[ ! "$repeat" =~ ^[1-9][0-9]*$ ]] || ((repeat > 20)); then
  echo "--repeat must be between 1 and 20" >&2
  exit 2
fi
if [[ ! "$service" =~ ^[A-Za-z0-9_.-]+$ ]]; then
  echo "--service must be a Docker Compose service name" >&2
  exit 2
fi
if [[ ! "$image" =~ ^[A-Za-z0-9._/@:-]+$ ]]; then
  echo "--image contains unsupported characters" >&2
  exit 2
fi
if [[ -n "$resolver" ]]; then
  if [[ "$engine" != "dnsx" ]]; then
    echo "--resolver is only supported with --engine dnsx" >&2
    exit 2
  fi
  if [[ ! "$resolver" =~ ^[A-Za-z0-9._-]+(:[0-9]{1,5})?$ ]]; then
    echo "--resolver contains unsupported characters" >&2
    exit 2
  fi
fi
if [[ -n "$label" && ! "$label" =~ ^[A-Za-z0-9_.:-]+$ ]]; then
  echo "--label contains unsupported characters" >&2
  exit 2
fi

naabu_ports_args() {
  case "$ports" in
    full) printf '%s' "-p -" ;;
    top:*) 
      local count="${ports#top:}"
      if [[ ! "$count" =~ ^[1-9][0-9]*$ ]] || ((count > 65535)); then
        echo "invalid --ports value: $ports" >&2
        return 1
      fi
      printf '%s' "-top-ports $count"
      ;;
    *)
      if [[ ! "$ports" =~ ^[0-9,-]+$ ]]; then
        echo "--ports must be full, top:N or a port list" >&2
        return 1
      fi
      printf '%s' "-p $ports"
      ;;
  esac
}

rustscan_ports_args() {
  case "$ports" in
    full) printf '%s' "-r 1-65535" ;;
    top:1000) printf '%s' "--top" ;;
    top:*)
      echo "rustscan only supports --ports top:1000 or full" >&2
      return 1
      ;;
    *)
      if [[ ! "$ports" =~ ^[0-9,-]+$ ]]; then
        echo "--ports must be full, top:1000 or a port list" >&2
        return 1
      fi
      if [[ "$ports" == *-* && "$ports" == *,* ]]; then
        echo "rustscan accepts either one range or a comma-separated list, not both" >&2
        return 1
      fi
      if [[ "$ports" == *-* ]]; then
        printf '%s' "-r $ports"
      else
        printf '%s' "-p $ports"
      fi
      ;;
  esac
}

case "$engine" in
  subfinder)
    command_template="subfinder -d '$target' -silent -disable-update-check -o '__OUTPUT__'"
    ;;
  dnsx)
    if [[ ! "$wordlist" =~ ^/[A-Za-z0-9._/-]+$ ]]; then
      echo "--wordlist must be an absolute container path without spaces" >&2
      exit 2
    fi
    resolver_args=""
    if [[ -n "$resolver" ]]; then
      resolver_args=" -r '$resolver'"
    fi
    command_template="dnsx -d '$target' -w '$wordlist'$resolver_args -silent -disable-update-check -o '__OUTPUT__'"
    ;;
  naabu)
    port_args="$(naabu_ports_args)"
    command_template="naabu -host '$target' $port_args -silent -disable-update-check -json -o '__OUTPUT__'"
    ;;
  rustscan)
    port_args="$(rustscan_ports_args)"
    # The scan-node container itself does not hold NET_RAW. Run rustscan in a
    # nested engine container with only that capability, mirroring production.
    # The subshell keeps the benchmark harness's outer >/dev/null from
    # overriding rustscan's stdout-to-file redirection.
    command_template="( docker run --rm --cap-add NET_RAW --user 0:0 --network host --entrypoint /usr/local/bin/rustscan '$image' -a '$target' $port_args -g --no-banner --no-config > '__OUTPUT__' )"
    ;;
esac

port_count() {
  case "$ports" in
    full) printf '65535' ;;
    top:*) printf '%s' "${ports#top:}" ;;
    *)
      local total=0 part start end
      IFS=',' read -r -a parts <<<"$ports"
      for part in "${parts[@]}"; do
        if [[ "$part" == *-* ]]; then
          start="${part%-*}"
          end="${part#*-}"
          total=$((total + end - start + 1))
        else
          total=$((total + 1))
        fi
      done
      printf '%d' "$total"
      ;;
  esac
}

case "$engine" in
  dnsx) input_entries=0 ;;
  naabu|rustscan) input_entries="$(port_count)" ;;
  *) input_entries=0 ;;
esac

for ((run = 1; run <= repeat; run++)); do
  output="/tmp/suncrow-benchmark-$$-${run}.out"
  command="${command_template//__OUTPUT__/$output}"
  metrics="$(
    docker compose --profile scan exec -T "$service" sh -lc "
      rm -f '$output'
      start=\$(date +%s%N)
      $command </dev/null >/dev/null 2>&1
      code=\$?
      end=\$(date +%s%N)
      lines=\$(wc -l < '$output' 2>/dev/null || echo 0)
      if [ '$engine' = dnsx ]; then
        entries=\$(wc -l < '$wordlist' 2>/dev/null || echo 0)
      else
        entries='$input_entries'
      fi
      rm -f '$output'
      printf '%s %s %s %s %s' \"\$start\" \"\$end\" \"\$code\" \"\$lines\" \"\$entries\"
    "
  )"
  read -r start_ns end_ns exit_code result_count entries <<<"$metrics"
  elapsed_ms=$(((end_ns - start_ns) / 1000000))
  entries_per_second="$(awk -v n="$entries" -v ms="$elapsed_ms" 'BEGIN { if (ms > 0) printf "%.2f", (n * 1000) / ms; else printf "0.00" }')"
  printf '{"label":"%s","engine":"%s","target":"%s","run":%d,"repeat":%d,"elapsed_ms":%d,"exit_code":%d,"results":%d,"input_entries":%d,"entries_per_second":%s}\n' \
    "$label" "$engine" "$target" "$run" "$repeat" "$elapsed_ms" "$exit_code" "$result_count" "$entries" "$entries_per_second"
done
