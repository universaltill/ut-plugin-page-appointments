# Review: engine v2 storage, booking form, waiting list (ut-docs#8341, #8342, #8354)

Date: 2026-12-16. Local debug-mode build, branch `feat/booking-integration`.
Independent read-only review by a Sonnet subagent (code by the Opus Dev agent);
it ran the race tests and both vets. No network. Build notes (built / ASSUMED /
left, core proposals): `unitill/temp/booking-build-storage-1216.md`; contract
draft: `unitill/temp/booking-design/appointment-v2-contract.md` (both outside
the repo).

## What changed

- `src/contract`: appointment-v2 wire shapes (person, holds, segments, type,
  extension values), v1/v2 negotiation and downgrade, neutral kinds,
  extension-field declarations; `health`/`special` refused.
- Migration `0005_engine_v2.sql`, in place: resources rebuilt with the wider
  kind CHECK (+ breaks, rota); segments on services and lines; `appt_type`
  (immutability trigger recreated); `appointment_holds` (immutable, never
  deleted); `appointment_types`; `protected_blocks`; `waitlist` and
  `waitlist_offers` (one open and one accepted offer per freed time);
  `extension_fields` (sensitivity CHECK `none|personal`).
- Store: hold-aware guarded insert (all four 0.4/v2 combinations), crash-safe
  order lines, holds, row, events; types, blocks, waitlist, offers, freed
  times, extension fields, v2 settings.
- Adapter: `calendar.SlotRuler` and `calendar.Waitlister` on the store.
- Booking form on `engine.VisitAvailability` (room and processing gap in the
  option, re-checked on post; type select; protected time needs its type or a
  reason). 0.4 services book exactly as before.
- Waiting-list page `appointments.waitlist`; admin page
  `appointments.types`; resource kinds, service waiting/last-part/"also
  needs", online/board/offer settings; board timed `refresh` only when
  `board_refresh_s` is 3..60 (default off).
- Manifest 0.6.0 (two page entries added); nothing third-party.

## Findings

1. **Major, fixed: a lost offer race failed the cancel / waitlist page.**
   The store's unique-index refusal is now mapped to `engine.ErrSlotTaken`
   by the adapter and treated as benign; a committed cancel never reports a
   waitlist failure. Tests `TestWaitlist_LostOfferRaceIsBenign`,
   `TestV2_SecondOpenOfferIsSlotTaken` (both failed before). The offers list
   limit is kept (offers go with their entry's window) and a re-offer refusal
   is now benign.
2. **Major, fixed: one person could be booked twice from two open offers.**
   Engine: an entry holding a live open offer is skipped for other freed
   times; accept refuses a closed entry and expires the person's other open
   offers. Tests `TestWaitlist_OneOpenOfferPerPerson` (engine),
   `TestWaitlist_ClosedEntryNotBookedTwice` (both failed before).
3. **Major, fixed: waitlist booking skipped protected times and provider
   resources.** `bookOffer` now refuses inactive or provider-mastered
   resources and runs `CheckSlotRules`; a protected time is not booked from
   the list (the form with a reason is the way). Test
   `TestWaitlist_ProtectedAndProviderTimesNotAutoBooked` (failed before).
4. **Minor, fixed: crash between accept and booking left the time stuck.**
   An accepted offer whose offer time is over while its time is still free is
   released on the next look; a failed `CloseWait` after a booking still
   answers "Booked". Test `TestWaitlist_AcceptAftermath` (failed before).
5. **Minor, fixed: holds outside [start, end + buffer) were accepted.**
   `validHolds` refuses them. Test `TestV2_HoldOutsideTheVisitRefused`;
   mutation (check disabled) makes it fail.
6. **Minor, fixed: retry after a partial hold write failed for good.** A
   prefix of the wanted holds is accepted and filled. Test
   `TestV2_RetryAfterPartialHolds` (failed before).
7. **Minor, fixed: protected-block read cut silently at 500.** It now fails
   closed with `store.ErrTooMany`; memdb mirrors the LIMIT. Test
   `TestV2_BlocksReadFailsClosedAtItsLimit`. The waitlist (500) and freed
   (200) limits are accepted: a cut there only delays an offer.
8. **Minor, fixed: admin block select could exceed 100 options.** Listing is
   30 days, at most 100 rows, with a notice. Test
   `TestV2Admin_BlocksListBounded`.
9. **Minor, fixed: a 0.4 row's implied hold had kind `other` in v2.**
   `FromEngine` takes a resource-kind map. Test in `contract_test.go`.
10. **Minor, fixed: two writers could share a waitlist number.** The number
    is assigned inside the INSERT (`COALESCE(MAX(seq),0)+1`). Test
    `TestV2_WaitSeqUniqueAcrossWriters` (two repositories, real SQLite; the
    SQLite test helper now sets `.timeout 5000` like a host connection).
11. **Minor, fixed: many host calls per cancel / waitlist view.** `Freed`
    loads holds in one query (no lines); the waitlist does nothing when no
    entry is active and no offer is open or accepted, and checks "still free"
    only for times somebody fits.
12. **Minor, rejected: 0005's DROP/RENAME not crash-safe.** The host runs a
    whole migration file in one transaction (`internal/db/plugindb/migrate.go`
    on core origin/main: `BeginTx` ... `Commit`).
13. **Nit, fixed: comment on the expiry loop** now says what the code does.
14. **Nit, accepted: `protected_reason` is free text.** Same pattern as the
    existing override reason; its label says "no client or health details".

## Extra verification

- Mutation checks by the Dev agent: disabling the v2/v2 clause of
  `SQLInsertAppointmentFree` fails the SQLite subtests; disabling memdb's
  hold overlap fails the memdb subtests; disabling the hold-window check
  fails `TestV2_HoldOutsideTheVisitRefused`. All restored, suite green.
- Every new statement runs on memdb and real SQLite (`REQUIRE_SQLITE=1`).
- `scripts/verify.sh`: OK (gofmt, vet host + wasip1, `go test -race`,
  coverage engine 97.2%, money 100%, wasm build, validate, secret scan,
  package 0.6.0).
- Not run: `scripts/realhost.sh` (local till checkout predates the
  plugin-DB host; a fetch needs the network).

Pre-flight: till user-visible behaviour: plugin README updated, core
`web/help/` n/a (plugin not published; no core change); `en.json` keys:
English only, plugin locale bundle (no core `en.meta.json`); manifest field
n/a (no new field; two entries, version 0.6.0); ADR/contract: draft only,
outside the repo (appointment-v2 needs ADR-0221 accepted first).

## Verdict

Approve for a local commit. The real-host run is still owed before any push.

## Deferred

- Core: merge and document the plugin-view `refresh` seam; host capability
  announcement in `ui.view.ask`; display-board page entry type.
- Contract: version per provider connection; refuse v1-only writers on shops
  with rooms/equipment; replica snapshot v2.
- Admin forms for breaks/rota and extension fields; online booking service.
