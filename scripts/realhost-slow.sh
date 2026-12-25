#!/usr/bin/env bash
# An ESTIMATE of the calendar views on a slow till (ut-docs#8351), not a
# measurement on till hardware: the real-host test of the busy shop in a Linux
# arm64 container held to a share of one CPU. The shop is built and measured
# at full speed, then measured slowed.
#   scripts/realhost-slow.sh /path/to/universal-till artifact.tar.gz [cpus] [compiler|interpreter]
# A Linux till runs plugins with wazero's compiler, an Android till with its
# interpreter. How slow the container is, is told by the till's own benchmark
# (tools/wasmbench, plain Go command) run at the same share first. Real devices
# took, p50 (ut-docs architecture/wasm-bench-2026-10-08.json): compiler, Pi 4
# 28.5 ms, Pi 5 9.7 ms; interpreter, Android tablet 71.9 ms. At 0.25 CPU an M2
# Max took 39 to 58 ms and 123 to 158 ms: slower than all of them. Other work on the
# machine slows the container further.
# Needs Docker, and a till checkout nobody else is using.
set -euo pipefail
cd "$(dirname "$0")/.."
TILL=$(cd "${1:?usage: scripts/realhost-slow.sh /path/to/universal-till artifact.tar.gz [cpus] [compiler|interpreter]}" && pwd)
ARTIFACT=$(cd "$(dirname "${2:?artifact}")" && pwd)/$(basename "$2")
CPUS=${3:-0.25}
ENGINE=${4:-compiler}
WORK=$(mktemp -d)
NAME="appt-slow-$$"
DEST="$TILL/internal/plugins"
trap 'docker rm -f "$NAME" >/dev/null 2>&1 || true; rm -rf "$WORK"; rm -f "$DEST"/zz_appointments_{realhost,evidence,handoff,overlap}_test.go' EXIT
for f in realhost evidence handoff overlap; do
  cp "scripts/realhost/appointments_${f}_test.go.txt" "$DEST/zz_appointments_${f}_test.go"
done
# One of the till's tests uses syscall.Dup2, which linux/arm64 does not have:
# build it with Dup3 instead, by overlay (the checkout is not edited).
F="$DEST/wasm_runtime_ask_log_integration_test.go"
sed -E 's/syscall\.Dup2\((.*)\); err/syscall.Dup3(\1, 0); err/' "$F" > "$WORK/dup3.go"
printf '{"Replace":{"%s":"%s"}}' "$F" "$WORK/dup3.go" > "$WORK/overlay.json"
case $ENGINE in
  compiler) ;;
  interpreter) # the runtime the measured views run in is made by the test itself
    G="$DEST/zz_appointments_overlap_test.go"
    sed 's/wazero\.NewRuntimeConfig()/wazero.NewRuntimeConfigInterpreter()/' "$G" > "$WORK/overlap.go" && cp "$WORK/overlap.go" "$G"
    grep -q 'NewRuntimeConfigInterpreter()' "$G" || { echo "cannot choose the interpreter" >&2; exit 1; } ;;
  *) echo "engine: compiler or interpreter, not $ENGINE" >&2; exit 1 ;;
esac
export CGO_ENABLED=0
(cd "$TILL" && GOOS=linux GOARCH=arm64 go test -overlay "$WORK/overlay.json" -c -o "$WORK/plugins.test" ./internal/plugins)
(cd "$TILL/tools/wasmbench" && GOOS=linux GOARCH=arm64 go build -o "$WORK/wasmbench" . && GOOS=wasip1 GOARCH=wasm go build -o "$WORK/command.wasm" ./guests/command)
cp "$ARTIFACT" "$WORK/artifact.tar.gz"
# a short period: a slow CPU, not one stopped for 90 ms at a time
PERIOD=20000
QUOTA=$(python3 -c "print(int($PERIOD*$CPUS))")
run() { docker run --name "$NAME" --platform linux/arm64 -e GOMAXPROCS=4 -v "$WORK:/work" -w /tmp "$@"; }
echo "benchmark at $CPUS CPU, $ENGINE (instantiate p50 / p95 / max, ms):"
run --rm --cpu-period "$PERIOD" --cpu-quota "$QUOTA" alpine:3.20 /work/wasmbench -engines "$ENGINE" command=/work/command.wasm | tail -1
run -d -e APPT_ARTIFACT=/work/artifact.tar.gz -e APPT_SLOW_READY=/work/ready \
  alpine:3.20 /work/plugins.test -test.run '^TestAppointmentsRealHost_Overlap_8351$' -test.v -test.timeout 30m >/dev/null
while [ ! -e "$WORK/ready.built" ]; do
  [ "$(docker inspect -f '{{.State.Running}}' "$NAME")" = true ] || { docker logs "$NAME" 2>&1 | tail -20; exit 1; }
  sleep 1
done
docker update --cpu-period "$PERIOD" --cpu-quota "$QUOTA" "$NAME" >/dev/null
touch "$WORK/ready"
code=$(docker wait "$NAME")
docker logs "$NAME" 2>&1 | grep -E '^ +zz_|^---|^PASS|^FAIL|^panic' || true
exit "$code"
