# Review: booking engine v2 (ut-docs#8341, #8342)

Date: 2026-12-16. Local debug-mode build, branch `feat/booking-engine-v2`, not pushed.
Code: Opus 5.5 Dev agent. Independent read-only review: a Sonnet reviewer agent
(different model), given the diff and the hard rules, not the Dev's conclusions.
Build notes: `unitill/temp/booking-build-engine-1216.md` (assumptions marked ASSUMED).

## What changed

- `src/engine` (pure, no I/O): service segments (active / processing / buffer;
  timing precedence own segments > appointment type > catalogue item duration
  #8298 > 0.4 duration), multi-resource visits (practitioner, room, chair,
  equipment) with per-resource holds, hold-based `CheckConflict` with kind
  reasons (`room_busy`, ...), breaks and rotating weeks (`Rota`, `WindowsFor`),
  `VisitAvailability`, appointment types, protected blocks, online rules
  (`CheckSlotRules`, `CheckOnlineRequest`, `OnlineInitialState`), waitlist
  offers, and `Merge` (idempotent, order-free batch apply). Six new sentinels
  with wire codes. All new fields are optional: a 0.4 row behaves as before.
- `src/calendar`: a visit is listed under every resource it holds, the time
  cell shows processing gaps, overlap detection reads holds, the hours line
  uses `WindowsFor`, and an optional `SlotRuler` store shows protected blocks
  and marks locked times. Seven English keys in `locales/en.json`.
- No migration, no manifest change, no store change (storage waits for
  `appointment-v2`, ut-docs#8354; next migration number is 0005).

## Tests

TDD: the engine tests were written first and failed to compile; the view
tests failed on the real day view before the change. Table tests with named
values for every acceptance criterion (processing gap 09:30, `room_busy`,
break, week B, both UK DST days, protected slot online vs staff at 24 h,
waitlist offer / expiry / `slot_taken`). Property tests: 300 random batches
(own bookings never overlap; re-apply changes nothing; shuffled batch gives
the same rows); 200 random cases where `VisitAvailability` equals the 0.4
`Availability`. Fuzz `FuzzMerge_NeverDoubleBooks` 20 s clean. Mutation check:
removing the own-row refusal or holding practitioners in processing fails the
tests. Shared vectors `src/engine/testdata/vectors_v2.json` replayed from
their JSON inputs. Engine coverage 97.1%. `scripts/verify.sh`: OK.

## Findings and triage

| # | Sev | Finding | Outcome |
|---|---|---|---|
| R1 | major | `Kind: ""` in `Requires` matches any kind, so one practitioner could be assigned twice | Fixed: refused as `invalid`; `assign` also skips used ids. Test `TestReview_EmptyKindInRequiresIsInvalid`. |
| R2 | major | A 0.4 service's id list could attach to a room need | Fixed: it joins the person need; a mix with no person need is `invalid`. Test added. |
| R3 | major | `Holds` not checked against the row (another day, lead missing, self-overlap) | Fixed in `validCandidate` (CheckConflict and Merge refuse as `invalid`). Test added. |
| R4 | minor | Duplicate test ignores lines/name | Documented on `Merge`: edits are superseding rows; booking data decides. |
| R5 | minor | Order-freedom only within one batch (missing target is final) | Documented; the cloud ADR (card 01) owns cross-batch replay. |
| R6 | minor | `CreatedAt` is the writer's clock | Documented; main till is the sole writer today (ADR-0086). |
| R7 | minor | A room with no working hours never fits | Accepted as ASSUMED (every resource needs hours); admin validation is left. |
| R8 | minor | Negative lead time opened the past; horizon stretched over DST | Fixed: lead floored at 0, horizon in 24 h days. Test added. Staff writes in the past stay allowed (0.4 behaviour). |
| R9 | minor | `AcceptOffer` on an accepted offer says `slot_taken`; no start check | Accepted: offers do not carry the start; the booking itself still runs `CheckConflict`. |
| R10 | nit | Rota week before 1970 off by one | Fixed with floor division. Test added. |
| R11 | nit | `Line.DurationMin` still required with segments | Accepted: kept for 0.4 readers; documented in the notes. |
| R12 | nit | Overrun extension in processing | Accepted as is (person free while processing). |

No blocker left open. Rules checked: engine purity (purity test), no vertical
words in engine code, money unchanged, English keys only, no contact field.

## Not done here (see build notes)

Storage (0005), booking form on `VisitAvailability`, admin pages, week view
and drag-to-move, waitlist UI, cloud offers, real-host run.
