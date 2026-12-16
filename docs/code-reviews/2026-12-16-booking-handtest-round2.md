# Review: booking hand test, round 2 fixes

Date: 2026-12-16. Local debug mode, branch `feat/booking-integration` (not
pushed). Code by the Dev agent (Opus), TDD. Independent read-only review by a
Sonnet subagent on the uncommitted diff; it ran `go test ./...` and
`go vet ./...` (clean). Hand-test notes, open items and core proposals:
`unitill/temp/booking-handtest/NOTES.md` (outside the repo). Chair rule
proposal: `unitill/temp/booking-design/appointment-v2-contract.md` section 1.1
(local draft, not the ut-docs contract).

## What changed

1. **Service needs a person.** `engine.LedByPerson`. A service whose
   `requires` names only a room, chair or equipment is refused on save
   (`store.ErrServiceNoPerson`, code `service_no_person`, its own admin
   message). The Services page warns about any active service that can never
   be booked: one stored in the old place-only shape, or one that needs a kind
   with no active resource (a person included). The booking form says why
   ("cannot be booked: it needs a room, chair or equipment but no person"),
   instead of "No free time".
2. **Chair rule** (`calendar.env.isWho`, `engine.IsPerson`). Only people
   (practitioner, 0.4 staff) serve. That covers New booking, the move form,
   the queue picker, the waiting-list picker and walk-in estimates. A forged
   post naming a chair is refused. A chair is a place, like a room. 0.4
   compatibility: a shop with no person at all, active or not, keeps its
   chairs as who. A booking already led by a chair still moves on that chair.
3. **Label packs on the older screens.** These now use the shop's pack:
   - day view columns and states
   - the booking page ("Practitioner: Ana", "Treatment: Cut", "Patient cancels")
   - New booking and waiting-list field labels
   - till overlay columns and states
   - the walk-in name
   
   `appt.cal.*` English text no longer says Staff or Client. The replica
   column key is "Name" (a replica has no settings, so no pack). There are two
   new guard tests in `src/labels`: no Staff/Client/vertical words in
   `appt.cal.*`/`appt.replica.*`, and no retired fixed-noun keys in the
   calendar source.
4. **Board wait.** A wait over 60 minutes reads "from HH:MM", not
   "about 420 min".
5. **Seating a walk-in holds the room.** For an engine-v2 service, `queueSeat`
   places the visit at the estimated start with `engine.VisitAt`: the
   estimated person plus the first free room, chair or equipment. The holds,
   line segments and end are stored. When no such resource is free, nothing is
   written and the operator gets "Ana is free, but this service also needs a
   room... taken right now".
6. **Breaks and rotating weeks** on the Hours page (`src/admin/timing.go`):
   - add or clear a day's breaks
   - start a rota of 1 to 8 weeks from "the week of" a date (each week a copy
     of the weekly hours)
   - add or clear a day of one week
   - stop the rota
   
   Labels are neutral ("Resource", "Week"). Keys are only in `locales/en.json`.

## Findings and triage

| # | Severity | Finding | Outcome |
|---|---|---|---|
| M1 | medium | A 0.4 shop that booked on a chair and then adds a person can no longer move those bookings: the chair left the move form and `pick`. | **Fixed.** The move form offers the booking's own lead (`bookingForm.moveLead`) and `pick` accepts it for that move only. Test `TestMove_ChairLedBookingStillMovesOnItsChair`. Queue and waiting-list pickers refuse the chair by design (documented rule). |
| M2 | medium | `VisitAt` (walk-in seat) ignores protected blocks. | **Documented, not changed.** The 0.4 seat never checked protected blocks either. Time off and breaks *are* applied (`fits`). The comment on `VisitAt` says so. Owner decision listed in NOTES. |
| M3 | medium | "Start rotating weeks" silently replaced an edited rota. | **Fixed.** Refused with `rota_exists` ("stop them first") after input validation. Test `TestHoursPage_StartRotaDoesNotOverwrite`. Empty weekly hours give empty weeks; each week is then filled in on the same page (intended). |
| L4 | low | In a chair-only shop, a v2 service that requires only a chair is refused. | **Documented** in the `isWho` comment: the chair-only exception is for 0.4 services. |
| L5 | low | No warning when a needed person kind has no active person. | **Fixed.** The kind match covers people too. Test `TestServicesPage_WarnsWhenNoActivePerson`. Provider-mastered resources are not on the admin record; left as is. |
| L6 | low | The warning could show a raw kind key. | **No change.** Every storable kind (`store.ValidKind`) has an `appointments.admin.resources.kind.*` key. |
| L7 | low | `seatPlan` assumes `Holds[0]` is the lead. | **No change.** The search set holds exactly one person (`searchResources`), and a mismatch fails safe (not seated). |
| L8 | low | "from HH:MM" has no day for a wait past midnight. | **Left.** The walk-in horizon is today in practice. Noted in NOTES. |

## TDD evidence

Each new test was run red before its fix:
- the engine tests (undefined `LedByPerson`/`VisitAt`)
- admin: generic error key, no warning
- calendar: chair listed, "No free time", no "Patient", no "from 09:00",
  seat without "Room 2"
- M1, M3 and L5 after the review

`TestV2_ServiceNeedsAPerson` (store) was written with the sentinel in the same
step, so it first failed to compile. Older tests that pinned the old English
copy were updated to the new neutral or pack text.

## Gate

`scripts/verify.sh`: OK. It runs gofmt, vet (host + wasip1), race tests
(engine coverage 97.2%), build, validate, secret scan and package.
