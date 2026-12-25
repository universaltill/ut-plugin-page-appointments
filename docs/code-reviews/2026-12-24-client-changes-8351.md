# The client cancels or moves an own online booking (ut-docs#8351, first part)

Branch `feat/8351-booking-self-service`, stacked on `feat/8705-availability-wanted` (PR 14, itself on PR 13).
Independent review: **pending**.

## What changed

- Two hooks, `<plugin id>.booking.cancelled` and `<plugin id>.booking.move` (`src/online/change.go`). A cancel is a fact
  (the cloud has already cancelled); a move is a question. A move is checked by the same rules as a new online booking, as
  if the visit were not there, and written as an ordinary move (`Repository.RescheduleAs`, new row id = the change id).
  "No" changes nothing in the diary.
- The answer is stored in `online_bookings` under the change id, with no appointment: a change delivered twice is applied
  once. No migration.
- A cancel that arrives before its booking stores a "declined, expired" answer for the booking, which is then never made.
- Settings page: until when a person who booked may cancel or move online. It is sent (`policy.self_cutoff_min`) only
  once a manager has chosen something other than the default of 24 hours.
- `manifest.json`, `scripts/validate.sh`, README, CLAUDE.md, the real-host test. The version stays 0.6.0, not released yet.

## Risks for the reviewer

1. **Release order.** The cloud must know `self_cutoff_min` before a till can send it, or it refuses the whole
   availability (`invalid_request`). ut-cloud `feat/8351-booking-self-service` first. If 0.6.0 is released before this
   merges, raise the version here.
2. A client's move is refused when staff changed the visit in any way the till can see: another time, more than one
   service, another length. Another person at the same time is not noticed: the move then goes to the person the cloud chose.
3. A client's cancel follows a visit staff moved to another time. That is intended: the client no longer comes. The
   shop's late-cancel mark is set by the same rule as at the desk.
4. The event has actor `online-client`, which is no user of the till. Nothing on the screens looks it up today.
5. No first name, contact or link reaches the till with these events.

## Tests

Red first: `src/online/change_test.go:40:18: r.h.Cancelled undefined`, `in.SelfCutoffMin undefined`,
`s.SelfCutoffMin undefined`, `undefined: app.BookingCancelledEvent`; then `TestAdmin_PagesUseTheLabelPack` caught the word
"clients" in the new label. `scripts/verify.sh`: OK (with -race). `scripts/realhost.sh <till at debug/online-booking>
TestAppointmentsRealHost_Online_8637`: PASS, with a new step for both events (packaged wasm in the real till host).
Not run: a till linked to a cloud over the network.

## After the legal decision (2026-12-24)

The clinic pack marks feed P with `policy.special_category: true`; the cloud then gives no client link and imports no
client list (legal record of ut-docs#8351 and #8286). Sent only for that pack. ~~A cloud without the field refuses the whole
feed of such a shop, which closes its online booking.~~ Wrong (review 2026-12-24, B-M2): a refused upload freezes the
times the cloud offers for up to 72 hours. Fixed below.
Red first: `in.SpecialCategory undefined`, `queued(t, h).Policy.SpecialCategory undefined`.

## Fixes after the review of 2026-12-24 (Fable)

- **B-M2.** `self_cutoff_min` and `special_category` go into feed P only after the cloud said it decodes them: the
  cloud lists them in `online.page` (`accepts`, ut-cloud `feat/8351-booking-self-service`), stored as the note
  `cloud_accepts`. An older cloud sends no list, so nothing new reaches it. The upload's answer cannot carry the list:
  core passes the plugin only a refusal code (`cloud_records_status`). A refused upload is shown on the Settings page
  (`appointments.admin.settings.online_refused`). The cut-off is offered there only where the cloud takes it. Red first:
  `sent before the cloud took them`, `the cut-off is offered before the cloud takes it`.
- Release order is therefore no longer a hard condition for the feed: a till with this plugin works with an older
  cloud. The client's link itself still needs the cloud part, which also checks the plugin version (0.6.0) before it
  gives a link.

## Round 2 of the review (Fable, 2026-12-24)

**Hard condition.** The booking train of 2026-12-24 ships `booking-privacy-v3` without the link sentences and goes out
before slice B. That is acceptable only because the client-email, shop-notice and link switches
(`online_booking_client_messages_enabled`, `online_booking_shop_alerts_enabled`, `online_booking_self_service_enabled`)
all stay off for every shop until slice B is live. Switch-on check (ut-cloud operations.md): the deployed
`locales/en-GB.json` holds "If this page gives you a link".

- **Version 0.7.0.** PR 13's branch already reports 0.6.0 without a `booking.cancelled` hook, so the cloud's gate could
  not tell the two apart. This branch is 0.7.0 and the cloud gives a link from 0.7.0 on. Red first: `undefined:
  app.MoveUndoneEvent` (the manifest test pinning 0.7.0 and the new hook).
- **`booking.move_undone`.** When the cloud refuses a late yes (the new time went to another client meanwhile), it asks
  the till to put the visit back; the till supersedes the moved visit with one at the old time, stored even beside
  another visit, with an override event (`Move undone online: the cloud kept the old time`), as for a booking the cloud
  confirmed. A visit staff changed or began since is left (`changed_by_shop`, `visit_started`); one already at the old
  time is answered yes. Answered once per undo id. Red first: `r.h.MoveUndone undefined`, then `override_not_allowed`
  (the shop's double-booking policy is off by default, so the first try through `RescheduleAs` failed).
- The version is raised in `manifest.json`, `app.Version` and the pinned tests; release notes for 0.7.0 must name the
  new hook.

## Round 3 of the review (2026-12-25)

- **B3-M2.** The calendar panel of a visit that shares its time with another shows "Two visits at this time:
  <override reason>", on both visits (`store.OverlapReason`, filled by the one-booking read). After a put-back, the
  visit the cloud confirmed at the new time gets an override event naming no visit, which clears its override
  (`store.ClearOverlaps`; events are never rewritten, and the table's kind CHECK needs no new kind). Red first:
  `r.repo.OverlapReason undefined`, `a.Overlap undefined`.
- **B3-M1 (till side).** A declined `booking.move_undone` answer carries `holds` {starts_at, ends_at, resource_id}, where
  this till has the visit, so the cloud corrects the client's page and tells the shop.
- **B3-L2.** Test: a checked-in visit is not put back (`visit_started`, with `holds`).
- **B3-L3.** No put-back once the old time has begun: `expired`, with `holds`; the visit stays. Red first: the answer
  was `accepted`.


## Review round 4 (2026-12-25)

Taken over from the first author. Red first.

- **B4-L2.** The reason two visits share a time is shown by its key `appt.cal.overlap.online_taken`, not the English
  sentence kept in the event record (`store.OverlapOnlineTaken`; a reason a manager typed is shown as typed). The day
  view shows it on the visit (block subtitle); `adapter.Store.Bookings` reads it only for a visit that meets another.
  Red: `no translated text of its own`; `overlap reasons map["a":"" "b":"" "c":""]`.
- **B4-L1.** `TestAnUndoOfACancelledVisitNamesNoTime` (holds only when the visit holds time) and
  `TestAnOverrideStaysWhileAVisitItNamesIsStillThere` (ClearOverlaps keeps an override beside a visit it names); each
  fails with its mutant applied (checked).
- Tests: `src/adapter`, `src/calendar`, `src/online`, `src/store`, `locales` ok; vet clean; golangci-lint findings are
  all in lines this round did not touch. Not run: a real till.

## Review round 5 (2026-12-25)

Taken over from the round 4 author, whose test list left out `src/app`: its guard test was red. Red first.

- **H1.** The day, week and month views read why two visits share a time for every two visits at the same time, also of
  different staff, with several host calls each. Now `store.OverlapReasons` looks only at live visits that share staff or
  a room at one time (`engine.Overlap`) and reads all their override events in one host call (`SQLListOverridesFor`);
  no double booking, no call. The booking panel uses the same code. The limit of 40 in the guard test is unchanged.

  Host calls of one calendar view (3 staff):

  | View | Before, 2 a day | Before, 30 a day | Now, 2 a day | Now, 30 a day | Now, 30 a day plus 1 or 20 double bookings a day |
  |---|---|---|---|---|---|
  | Day | 42 | 296 | 26 | 26 | 27 |
  | Week | 138 | 1916 | 26 | 26 | 27 |
  | Month | 137 | 1915 | 25 | 25 | 26 |

  What is shown stays: `TestOverlapReasonsAreOneHostCall` (memdb and real SQLite) checks the reason on both visits, for
  shared staff and for a shared room, the latest override only, none for a visit that only meets the other's cleanup
  time, none after the put-back, and that the panel says the same as the day view. On the round 4 code its reasons
  passed and only its call counts failed. One difference, by reading: a visit over midnight whose double booking lies
  wholly outside the shown range used to get the reason only if some unrelated visit in the range was at the same time;
  now the shown range alone decides. The panel still shows it.
  Red: `day view: 42 host calls with 2 bookings a day, 296 with 30: want the same number, at most 40` (week 138 and 1916,
  month 137 and 1915); `two staff at one time: 21 host calls, want 5 as for one visit`; `three pairs: 51 host calls,
  want 6`; `day view: 296 host calls with no double booking, 304 with 1 a day, 437 with 20`.
- **H2 (plugin side).** Decided: `holds.ends_at` is the end of the visit WITHOUT the cleanup time, as sent before. No
  change of behaviour: a comment on `online.Holds` and `TestHoldsEndsAtLeavesOutTheCleanupTime` (25 minutes plus 5 of
  cleanup at 15:00 ends at 15:25). It passed at once; with the buffer added to the answer it fails with `15:30`
  (checked). The cloud must compare without its buffer; that is changed in ut-cloud.
- **Low, reported, contract unchanged.** A declined `booking.move_undone` for a visit that holds no time has no `holds`:
  completed `visit_started`; cancelled (by shop or client) and no-show `changed_by_shop`; not on the till
  `unknown_booking`. A visit that began and is not finished is `visit_started` with `holds`, so `visit_started` without
  `holds` means completed. Pinned by `TestAnUndoOfAVisitThatHoldsNoTime`.

Tests: `scripts/verify.sh` OK with REQUIRE_SQLITE=1 (every package, `src/app` included, with -race; vet for host and
wasip1; wasm build, validate, secret scan, package). It is the only script step of the `verify` CI job. golangci-lint:
0 new findings; 25 older ones. `scripts/realhost.sh` on the till at `debug/online-booking` (`68684e816`): `TestAppointmentsRealHost_7208`,
`TestAppointmentsRealHost_Online_8637` and `TestApptEvidence_CreateMoveCancelOverlap_7114` PASS.
Not run: the other
real-host tests, a real till, the host deadline on till hardware. Independent review of round 5: pending.

**The views on the real till host** (`scripts/realhost/appointments_overlap_test.go.txt`,
`TestAppointmentsRealHost_Overlap_8351`, same till commit): a double booking made by the plugin itself (a booking the
cloud confirmed at a taken time), then a busy shop (3 people, 30 visits and one more double booking on every day). The
host's statement guard and limits accept the new query; it runs once per view. The counts include every host function
and 3 to 5 reads the SDK asks again because the answer was longer than its buffer. Five openings each, under the host's
own 2 s deadline, on a Mac that other work was using:

| View, busy shop | `f96563c` (no reason shown) | `600999c` (round 4) | Now |
|---|---|---|---|
| Day | 25 calls, median 92 ms, slowest 94 ms | 303 calls, 268 ms, 302 ms | 26 calls, 99 ms, 106 ms |
| Week | 26 calls, 320 ms, 324 ms | 1978 calls, 1.53 s, 1.75 s | 27 calls, 327 ms, 361 ms |
| Month | 26 calls, 679 ms, 691 ms | fails: `context deadline exceeded (after 1770 host calls)` | 27 calls, 760 ms, 1.05 s |

Open, older than this PR's round 4: the month view of such a shop already needs about a third of the 2 s on a Mac, so
slower till hardware may pass the deadline. Not measured there.
