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
