# Review: queue board and label packs (ut-docs#8344, ut-docs#8354)

Date: 2026-12-16. Local debug-mode build, branch `feat/booking-queue-labels`.
Independent review by a Sonnet subagent (code by the Opus Dev agent). Read-only
reviewer, no network. Build notes (built / ASSUMED / left, core proposals):
`unitill/temp/booking-build-queue-1216.md` (outside the repo).

## What changed

- Queue calls in the staff queue panel: Call next, Call N, Call N again
  (recall), Skip N, and a "Now calling" notice. Ticket numbers come from a
  daily counter (settings row `queue_ticket`, keyed by the shop-local date).
- Migration `0004_queue_calls.sql`: queue id, ticket, resource id, time, count,
  skipped. It has no name column. Rows are purged with the queue each business
  day.
- Read-only board view `appointments.board` (manifest entry `board`) for a
  customer-facing screen. It is built from the pure `src/board` snapshot,
  capped at 8 KiB. Names show per setting: number, initial (default) or first
  name. It never shows a surname, phone or service.
- `src/labels`: generic (default), salon, barber and clinic packs over neutral
  nouns and states. The queue panel and the board use them. A guard test keeps
  vertical words out of `src/engine` and `src/store`.
- Settings page: `label_pack` and `board_names`. An older form keeps the
  stored values, and the store refuses unknown values.
- Manifest 0.5.0, README, CLAUDE.md layout.

## Findings and triage

1. **Major (to verify): day-page component budget.** Added
   `TestDayPage_WorstCaseComponentBudget`: a full queue, a called entry and
   every per-booking button come to 124 of the 200 components. No change was
   needed.
2. **Minor, fixed: stale "now calling" after a skip.** A skip of the newest
   call used to fall back to an older call. Now only the newest row counts, so
   a skip shows "Please wait". A seated walk-in drops off the board once it is
   past `checked_in`. Covered by `TestBoard_SkipClearsNowCallingAndServedCallDrops`,
   which failed before the fix.
3. **Minor, fixed: call buttons covered only the first five entries.** The
   buttons now go to the most recently called entries plus the next uncalled
   one, still at most 5. Covered by `TestQueue_CalledEntriesKeepTheirButtons`,
   which failed before the fix.
4. **Minor, rejected: "first" mode could show a phone or email.** The name is
   validated on entry by `store.ValidateFirstName`, which refuses any digit or
   number rune and `@`. A phone or email can never be stored as a first name.
5. **Minor, fixed: ticket counter.** It was keyed by the unix day start, so a
   shop-zone change during the day restarted it. It is now keyed by the
   shop-local date (`TestNextTicket_SurvivesZoneChange`, which failed before
   the fix). A failed enqueue leaves a gap, never a repeat; this is documented
   on `NextTicket`.
6. **Nit, accepted: a forged `skip_<tk>` works on an entry never called.** It
   is bounded by real queue ids and harmless: the entry is only marked as
   passed over.
7. **Nit, noted: the 10 s call card is seen only on a redraw.** The view format
   has no timed refresh. A core display-board seam with `refresh_s` and a chime
   is proposed in the build notes; core is unchanged.

## Extra verification

- Mutation checks by the Dev agent:
  - Making `DisplayName` leak the full first name fails 4 packages' tests
    (board, calendar, adapter, app).
  - Listing called entries under "Next" fails `TestBoard_ShowsCallAndNextWithInitialsOnly`.
- Every new statement runs against the memdb double and real SQLite
  (`REQUIRE_SQLITE=1`).
- `scripts/verify.sh`: OK (gofmt, vet host + wasip1, `go test -race`, wasm
  build, validate, secret scan, package 0.5.0).
- Not run: `scripts/realhost.sh`. The local till checkout predates the
  plugin-DB host, and a fetch needs the network.

## Verdict

Approve for a local commit. The real-host run is still owed before any push.

## Deferred

- Auto-refresh, chime and TTS need the core display-board seam (proposal only).
- Cloud screen link (route B).
- The board on a replica.
- Label packs on the older calendar screens.
- `resources.kind` widening.
- `handed_to_till`.
- Extension fields with `sensitivity`.
- Panel slots.
- Shop type for the default pack (core field proposal).
