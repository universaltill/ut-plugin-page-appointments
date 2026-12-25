#!/usr/bin/env bash
# An ESTIMATE of the calendar views on a slow till (ut-docs#8351), not a
# measurement on till hardware: the real-host test of the busy shop in a Linux
# arm64 container held to a fraction of one CPU. The shop is built at full
# speed; only the views are measured slowed. All threads share the fraction
# (the garbage collector too), which a till with four cores does not suffer.
#   scripts/realhost-slow.sh /path/to/universal-till artifact.tar.gz [cpus]
# Needs Docker, and a till checkout nobody else is using.
set -euo pipefail
cd "$(dirname "$0")/.."
TILL=${1:?usage: scripts/realhost-slow.sh /path/to/universal-till artifact.tar.gz [cpus]}
ARTIFACT=$(cd "$(dirname "${2:?artifact}")" && pwd)/$(basename "$2")
CPUS=${3:-0.1}
WORK=$(mktemp -d)
NAME="appt-slow-$$"
DEST="$TILL/internal/plugins"
trap 'docker rm -f "$NAME" >/dev/null 2>&1 || true; rm -rf "$WORK"; rm -f "$DEST"/zz_appointments_{realhost,evidence,handoff,overlap}_test.go' EXIT
for f in realhost evidence handoff overlap; do
  cp "scripts/realhost/appointments_${f}_test.go.txt" "$DEST/zz_appointments_${f}_test.go"
done
# One of the till's own test files uses syscall.Dup2, which linux/arm64 does
# not have: build it with Dup3 instead, by overlay (the checkout is not edited).
F="$DEST/wasm_runtime_ask_log_integration_test.go"
sed -E 's/syscall\.Dup2\((.*)\); err/syscall.Dup3(\1, 0); err/' "$F" > "$WORK/dup3.go"
printf '{"Replace":{"%s":"%s"}}' "$F" "$WORK/dup3.go" > "$WORK/overlay.json"
(cd "$TILL" && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -overlay "$WORK/overlay.json" -c -o "$WORK/plugins.test" ./internal/plugins)
cp "$ARTIFACT" "$WORK/artifact.tar.gz"
docker run -d --name "$NAME" --platform linux/arm64 -v "$WORK:/work" -e APPT_ARTIFACT=/work/artifact.tar.gz -e APPT_SLOW_READY=/work/ready \
  -w /tmp alpine:3.20 /work/plugins.test -test.run '^TestAppointmentsRealHost_Overlap_8351$' -test.v -test.timeout 30m >/dev/null
while [ ! -e "$WORK/ready.built" ]; do
  [ "$(docker inspect -f '{{.State.Running}}' "$NAME")" = true ] || { docker logs "$NAME" 2>&1 | tail -20; exit 1; }
  sleep 1
done
docker update --cpus "$CPUS" "$NAME" >/dev/null
touch "$WORK/ready"
echo "limited to $CPUS CPU"
code=$(docker wait "$NAME")
docker logs "$NAME" 2>&1 | grep -E '^ +zz_|^---|^PASS|^FAIL|^panic' || true
exit "$code"
