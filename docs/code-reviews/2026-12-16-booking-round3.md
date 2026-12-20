# Review: booking hand test, round 3

Date: 2026-12-16. Local debug mode, branch `feat/booking-integration` (not
pushed). The Dev agent (Opus) wrote the code TDD-first. An independent
read-only Sonnet subagent reviewed the uncommitted diff and ran
`go test ./...` (clean). `scripts/verify.sh` is green after the fixes below.
Manifest 0.6.1. Hand-test notes: `unitill/temp/booking-handtest/NOTES.md`
(outside the repo).

## What changed

1. **Walk-in into a kept time needs a reason.** This is the owner rule,
   recommended default yes.
   - `queueSeat` runs `engine.CheckSlotRules` on the walk-in.
   - A still-locked protected block in reach shows `seatReason`. It says which
     type the time is kept for, and shows the hint "<pack person> details and
     health details must not be entered here." plus a required reason field.
   - The form action is `seatwhy_<token>`.
   - The reason is recorded like a booking's: a `conflict_override` event with
     the actor and the block id. An empty reason is refused.
2. **Queue estimate places the whole visit.** `engine.EstimateVisit` is new
   and pure. It returns the earliest start at which the person and every room,
   chair or equipment the service needs fit together.
   - Candidates are now, plus each window start, hold end and time-off end,
     shifted by each segment offset. The search is exact and can land off the
     slot grid.
   - Overrun is handled as in `EstimateNearestFree`, with the same 8-day
     horizon.
   - In `estimates()`, the walk-ins ahead are placed as synthetic
     appointments, so the ones behind see their person and room taken.
   - 0.4 services keep `EstimateNearestFree`, with the same greedy order as
     before.
3. **Other-day times show the day.** `whenText` gives "Thu 09:00", or the
   full date from six days on. It is used by the board ("from Thu 09:00"), the
   queue estimate and "not yet".
4. **Admin pages use the label pack.** `kindKey` / `kindOptions`:
   - A practitioner is shown in the pack's word (Barber, Stylist,
     Practitioner).
   - The 0.4 kind `staff` is "Person (older setup)" and is offered only to a
     resource that already has it. A new resource defaults to practitioner.
   - The English admin text is reworded neutrally.
   - The binding override hint (appointment-v1 section 1,
     `store.OverrideReasonHint`) is unchanged.
   - Two guard tests in `src/labels`: no Staff/Client/vertical words in
     `appointments.*` outside the packs, and kind keys built only through
     `kindKey`.
5. **Replica uses a label pack.** The calendar snapshot carries `pack`, the
   main till's pack id, always set. An older snapshot or an unknown id falls
   back to the default pack. The replica draws the pack's person, service and
   walk-in words and states (`stateIn`, shared with the day view). The unused
   keys `appt.cal.col_client`, `col_service` and `walkin_client` were removed.
6. **Migration 0006 `service_needs_person`.**
   - Two triggers: BEFORE INSERT, and BEFORE UPDATE OF requires.
   - They refuse a non-empty `requires` array with no `practitioner`/`staff`
     kind, using `json_each` / `json_extract`. modernc SQLite has JSON built
     in, and the core migration guard does not refuse these.
   - No row is rewritten, so an old place-only row survives (the Services page
     flags it) and can be fixed by saving it with a person.
   - `TestMigrations_LoadAndShape` now expects 6 migrations. `migration6_test.go`
     runs on real SQLite.
7. **Online booking readiness.** `engine.PublicAvailability` is new and pure.
   - Per civil day it gives the free starts per service on the online channel
     (lead time, horizon and locked blocks apply).
   - Each slot carries an opaque lead resource id.
   - Busy time per resource is merged and clipped. It has no names,
     appointment ids, reasons or amounts.
   - The JSON is deterministic. `Skipped` lists services that cannot be
     planned, including place-only ones.
   - Days are limited to 1..180.
   - Shared vectors are in `src/engine/testdata/public_availability_v1.json`,
     replayed from the file's own JSON; `-update` regenerates them. Nothing
     sends the snapshot yet: it needs the cloud records seam (ADR draft s10).

## Findings and triage

| # | Severity | Finding | Outcome |
|---|---|---|---|
| M1 | medium | Seat used `VisitAt`'s first free place, not the room the estimate reserved: seating a later walk-in first could take the room an earlier one's estimate counted on. | **Fixed.** `seatPlan` tries the estimate's own places first and falls back to the first free place only if one is taken now. Test `TestQueue_SeatUsesTheEstimatedRoom` (red before the fix). |
| M2 | medium | Estimates ignore protected time, so a walk-in can be estimated into a kept time and the cashier then meets the reason form. | **Accepted, by design.** Owner rule: staff may use a kept time with a recorded reason, so the time is not unavailable for a walk-in. The reason form appears at the seat. Noted in NOTES.md. |
| L3 | low | The 0006 triggers match `"kind"` case-sensitively (Go accepts `"Kind"`); malformed JSON aborts with SQLite's own error. | **Accepted.** The store always writes lowercase `kind` (json tag). A raw seed with another case or bad JSON is refused, which is the purpose. The admin path validates first, so it never reaches the trigger. |
| L4 | low | `needOptions` built kind keys by hand. | **Fixed.** It goes through `kindKey`; the guard now allows exactly one hand-built key (inside `kindKey`). |
| L5 | low | The pack's practitioner key must exist for every pack. | Already covered by `labels.TestEveryPackHasEveryKey`. |
| L6 | low | `pack` is `omitempty` but always set; not budgeted in `fit`. | No action (a few bytes; `Build` always sets it). |

## TDD evidence

- Engine `EstimateVisit` and `PublicAvailability` tests were written first and
  failed with "undefined".
- One public test was corrected: a 24 h default unlock means a 14:00 block is
  open at 08:00, so the test now uses a 60-minute unlock.
- The calendar round-3 tests were re-run against the HEAD versions of
  `queue.go`, `handler.go` and `board.go`. Four failed for the right reasons:
  - no reason form
  - "gone" not handled
  - estimates `[10:10 Ana]` instead of `11:00 Ana · Room 1`
  - board missing "from Thu 09:00"
- The admin label-pack test failed first ("Staff and chairs", no "Barber").
- The guard tests failed on the old locale text.
- The replica test failed first (no `Pack` field).
- The migration-0006 test failed first on the migration count.
- One round-2 test changed behaviour on purpose:
  `TestQueue_SeatRefusedWhenNoRoomFree` now expects "The earliest is 11:00 with
  Ana · Room 1." because the estimate itself waits for the room.

## Not done / proposals

- The hand-test plugin import ran migration 0006 on the real host. See
  NOTES.md for the check.
- `scripts/realhost.sh` was not run: it writes test files into a till
  checkout, and the only one here (`wt-till-stripeapp`) must not be written.
- No core change.
