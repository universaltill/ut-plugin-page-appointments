#!/usr/bin/env bash
# The calendar's times in the Android till's engine, scaled to the recorded
# tablet: an ESTIMATE, not a measurement on one (ut-docs#8351).
#   scripts/realhost-speed.sh /path/to/universal-till artifact.tar.gz
# The factor is the till's own benchmark (tools/wasmbench, plain Go command,
# p50): 71.9 ms on the Android tablet's interpreter and 28.5 ms on a Pi 4's
# compiler (ut-docs architecture/wasm-bench-2026-10-08.json), divided by this
# machine's, taken before and after the views (the smaller one counts, so that
# a busy moment does not flatter the estimate). A booking screen is not that
# benchmark: the estimate may be off by a good part. Run it on a quiet machine.
set -euo pipefail
cd "$(dirname "$0")/.."
TILL=$(cd "${1:?usage: scripts/realhost-speed.sh /path/to/universal-till artifact.tar.gz}" && pwd)
ARTIFACT=$(cd "$(dirname "${2:?artifact}")" && pwd)/$(basename "$2")
WORK=$(mktemp -d)
DEST="$TILL/internal/plugins"
trap 'rm -rf "$WORK"; rm -f "$DEST"/zz_appointments_{realhost,evidence,handoff,speed}_test.go' EXIT
for f in realhost evidence handoff speed; do
  cp "scripts/realhost/appointments_${f}_test.go.txt" "$DEST/zz_appointments_${f}_test.go"
done
(cd "$TILL/tools/wasmbench" && go build -o "$WORK/wasmbench" . && GOOS=wasip1 GOARCH=wasm go build -o "$WORK/command.wasm" ./guests/command)
(cd "$TILL" && go test -c -o "$WORK/plugins.test" ./internal/plugins)
bench() { "$WORK/wasmbench" -n 60 command="$WORK/command.wasm" | grep '^command' >> "$WORK/bench"; }
bench
run() { (cd "$DEST" && APPT_SPEED=1 APPT_ARTIFACT="$ARTIFACT" "$WORK/plugins.test" -test.run "^TestAppointmentsRealHost_$1_8351\$" -test.v -test.timeout 60m) > "$WORK/$1.log" 2>&1 || { grep -v 'shop.context.v2' "$WORK/$1.log" | tail -20; return 1; }; }
run Speed
bench
python3 - "$WORK/bench" "$WORK/Speed.log" <<'PY'
import sys
here = {}
for l in open(sys.argv[1]):
    f = l.split()
    here[f[1]] = min(here.get(f[1], 1e9), float(f[5]))
device = {"interpreter": ("Android tablet", 71.942), "compiler": ("Pi 4", 28.496)}
for e, ms in here.items():
    print(f"benchmark, {e}: {ms} ms here, {device[e][1]} ms on the {device[e][0]}: times {device[e][1]/ms:.1f}")
for l in open(sys.argv[2]):
    if "SPEED|" not in l: continue
    e, shop, view, mid, slow, size = l.strip().split("SPEED|")[1].split("|")
    k = device[e][1] / here[e]
    print(f"{e:11} | {shop:58} | {view:5} | here {int(mid):5} / {int(slow):5} ms | {device[e][0]} about {int(mid)*k/1000:5.2f} / {int(slow)*k/1000:5.2f} s | {size} bytes")
PY
run SavedThenCut
grep -o 'SAVED|.*' "$WORK/SavedThenCut.log" | sed 's/^SAVED|/interpreter, busy shop, here: /'
