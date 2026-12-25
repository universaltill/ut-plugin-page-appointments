#!/usr/bin/env bash
# Runs the packaged plugin against the REAL till host (ut-docs#7208, #7113,
# #7114): the till's manifest validator, install-time migrations, the wazero
# runtime with the real db_exec/db_query/view_query host functions, backup and
# restore, and keep_years retention. Needs a universal-till checkout at or
# after the plugin-DB merge (ABI 2, ut-docs#3157) and Go.
#   scripts/realhost.sh /path/to/universal-till [TestName-regexp]
# Default runs the wiring test (#7208). The acceptance-evidence tests for
# #7113/#7114 (docs/evidence-7113-7114.md) run ONE at a time, e.g.
#   scripts/realhost.sh /path/to/universal-till TestApptEvidence_Privacy_7113_7114
# The checkout handoff (ut-docs#7115) is TestAppointmentsRealHost_7115.
# Online booking (ut-docs#8637, needs a till with cloud_snapshot_put) is
# TestAppointmentsRealHost_Online_8637. The calendar views with a double
# booking, their host calls and time (ut-docs#8351) are
# TestAppointmentsRealHost_Overlap_8351.
# The test file is copied into the checkout, run, and removed again; nothing
# is committed there. Not part of verify.sh (it needs the till repo).
set -euo pipefail
cd "$(dirname "$0")/.."
TILL=${1:?usage: scripts/realhost.sh /path/to/universal-till}
[ -f "$TILL/internal/plugins/plugin_db_install.go" ] || { echo "not a universal-till checkout with the plugin DB: $TILL" >&2; exit 1; }
scripts/build.sh
scripts/package.sh
ID=$(python3 -c "import json;print(json.load(open('manifest.json'))['id'])")
VERSION=$(python3 -c "import json;print(json.load(open('manifest.json'))['version'])")
ARTIFACT="$PWD/dist/${ID}_${VERSION}_universal.tar.gz"
RUN=${2:-TestAppointmentsRealHost_7208}
DEST="$TILL/internal/plugins/zz_appointments_realhost_test.go"
DEST2="$TILL/internal/plugins/zz_appointments_evidence_test.go"
DEST3="$TILL/internal/plugins/zz_appointments_handoff_test.go"
DEST4="$TILL/internal/plugins/zz_appointments_online_test.go"
DEST5="$TILL/internal/plugins/zz_appointments_overlap_test.go"
trap 'rm -f "$DEST" "$DEST2" "$DEST3" "$DEST4" "$DEST5"' EXIT
cp scripts/realhost/appointments_realhost_test.go.txt "$DEST"
cp scripts/realhost/appointments_evidence_test.go.txt "$DEST2"
cp scripts/realhost/appointments_handoff_test.go.txt "$DEST3"
cp scripts/realhost/appointments_online_test.go.txt "$DEST4"
cp scripts/realhost/appointments_overlap_test.go.txt "$DEST5"
(cd "$TILL" && APPT_ARTIFACT="$ARTIFACT" go test ./internal/plugins -run "^(${RUN})\$" -count=1 -v)
