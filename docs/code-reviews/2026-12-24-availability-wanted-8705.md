# The cloud can ask for the availability again (ut-docs#8705)

Branch `feat/8705-availability-wanted`, stacked on `debug/online-booking` (PR 13). Independent review: **pending**.

## What changed

- New hook `<plugin id>.availability.wanted` (`src/app/online.go`, `onAvailabilityWanted`): the plugin forgets the hash of
  the last feed and puts the feed at once. The cloud sends it when it deleted its copy while its own switch or the plan was
  off and both are on again. Before, an unchanged feed waited up to six hours, and the booking page stayed closed.
- `manifest.json`, `scripts/validate.sh`, README: the new event. The version stays 0.6.0, which is not released yet.

## Risks

- A till with online booking off answers ok and sends nothing. A replica refuses the event.
- A plugin without this hook: the till answers the event as failed; the cloud asks again a day later. No other effect.
- The event carries no data (`{"v":1}`) and the feed is the same as before: no personal data added.
- Order: this must not be released before PR 13. The cloud side (ut-cloud `feat/8696-booking-complete`) may go first or last.

## Tests

- Red first: `TestTheCloudCanAskForTheFeedAgain`: `asked: "" <nil>, 1 puts, want 2`; `TestOnlineNamesMatchTheManifest` and
  `TestManifestCarriesTheHandoffSeam` failed on the missing hook.
- `scripts/verify.sh`: OK. `scripts/realhost.sh <till at debug/online-booking> TestAppointmentsRealHost_Online_8637`: PASS,
  with a new step for this event (packaged wasm in the real till host).
- Checked, not changed: a booking the cloud confirmed is never declined by this plugin (`TestConfirmedByCloudIsNeverRefused`).
  So the cancellation of ut-docs#8713 covers other or older plugins; it is tested in ut-cloud with a fake till answer.
- Not run: a till linked to a cloud over the network.
