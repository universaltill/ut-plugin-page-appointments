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

