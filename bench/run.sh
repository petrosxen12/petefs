#!/bin/sh
# Usage: bench/run.sh REPS WORKDIR label=petefs-binary ...
# Runs the suite REPS times against each binary and against WORKDIR itself,
# restarting PeteFS with an empty data directory every time.
set -eu
trap 'fusermount -u "$mnt" 2>/dev/null || true' EXIT
reps=$1 work=$2; shift 2
port=${PORT:-22231} mnt=${MNT:-$work/mnt} bench=${BENCH:-build/bench} block=${BLOCK:-}
export PETEFS_LOG_LEVEL=${PETEFS_LOG_LEVEL:-warn} PETEFS_TRACING=${PETEFS_TRACING:-false} PETEFS_METRICS_PORT=$port
mkdir -p "$mnt"
for rep in $(seq "$reps"); do
  rm -rf "$work/native"; mkdir "$work/native"
  "$bench" -dir "$work/native" -label native -block "$block"
  for arg in "$@"; do
    rm -rf "$work/data"
    PETEFS_DATA_DIR=$work/data "${arg#*=}" "$mnt" >"$work/${arg%%=*}.log" 2>&1 &
    pid=$!
    until mountpoint -q "$mnt" && ls "$mnt/hello.txt" >/dev/null 2>&1; do
      kill -0 $pid || { cat "$work/${arg%%=*}.log" >&2; exit 1; }
      sleep 0.1
    done
    timeout 300 "$bench" -dir "$mnt" -label "${arg%%=*}" -block "$block" -metrics "http://localhost:$port/metrics"
    fusermount -u "$mnt"; wait $pid || true
  done
done
rm -rf "$work/native" "$work/data"
