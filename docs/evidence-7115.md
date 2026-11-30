# Evidence: ut-docs#7115 checkout handoff (epic #7111), 2026-11-30

Plugin 0.4.0, branch `feat/7111-run2`. Dark except the `till` menu tile (ut-docs#7487): setting `checkout_handoff`
(default off); the plugin is unpublished.

## What ran, and where

Real-host test `TestAppointmentsRealHost_7115`
(`scripts/realhost/appointments_handoff_test.go.txt`, copied into the till by
`scripts/realhost.sh`, never committed there):

```
scripts/realhost.sh /path/to/universal-till TestAppointmentsRealHost_7115
```

Host: a clean clone of universal-till `origin/main` at adb16f310 (the local
`universal-till` checkout is 584 commits behind and dirty, so it was not used).
Result: PASS (232 s; every guest event compiles the 7 MB module uncached, so
the test is slow). Reviewer's run after the `sale_type` fix, same host commit:
PASS (534 s).

It checks, on the real manifest validator and the real wazero host:

1. The 0.4.0 manifest passes the till's validator (hook `sale.completed`, page
   entry `till`, button `open-today` with `opens_view: appointments.till`).
2. Switch off (default): `appointments.till` shows no suggestions.
3. Switch on through the real settings action: booked visit shows only the hint;
   check-in from the overlay (`View = appointments.till`) answers the till
   document with the suggestion, ref `appt:<id>:0`, sku `cut`, label `Haircut`,
   heading `Take to till: 10:00, Zoe`; the suggestion component itself holds no
   client name, amount or `@`. `appointments.today` (nav page) emits none.
4. `sale.completed` built from core's own `SaleCompletedEvent` /
   `SaleLineItem` structs: another plugin's `ref_plugin`, a `return` sale and a
   ref-less sale change nothing; the real sale, delivered three times, gives
   `completed`, `sale_ref = sale-7115`, one outbox row, one completed event, and
   the real host accepted the `event_publish` (outbox `published = 1`; the
   test logs this flag and does not assert it, read it in the run's output).
5. Switch off again: a checked-in visit is not completed by a sale carrying its
   ref (the receipt picker remains the way).
6. The tables hold no `@`, `phone`, `mobile`.

## Not covered (be exact)

- Core's overlay document validator and the signed pick route
  (`/api/pos/plugin-view/pick`) were NOT run: `package plugins` cannot import
  `internal/pluginview` or `internal/pages`. The document shape follows core's
  `suggestions.go` and is checked by the plugin's own `CheckDocument`; a
  pages-level harness (Tester) must drive overlay GET + pick + pay.
- The harness delivers `sale.completed` straight to the guest; it does not
  exercise core's EventBus subscription, data-class redaction or consent prompt.
- The UI creates one-service bookings, so the two-service case (two
  suggestions, both refs needed) is covered by unit tests
  (`src/calendar/till_test.go`, `src/checkout/checkout_test.go`), not the host.
- No real touch device, no screenshots (ux.md items 5-7 are Tester items).

## Nav tile finding (arch D1, ux section 4)

Static, from core `origin/main`: a manifest `page` entry becomes a menu tile
(`internal/pages/menu_page.go`), and the manifest has no field that hides a page
entry from the menu (`menu_group` only groups; `validateButtonOpensView` /
`overlayPageEntry` need the page entry to exist). So a tile "Appointments at the
till" (route `/plugin/appointments/till`) is expected on the menu. Opened as a
page it is refused by core ONLY when it holds suggestions, i.e. only with the
switch on. With the switch off it renders the old overlay (harmless).
**Therefore: do not enable `checkout_handoff` for any shop and do not publish
until core offers an overlay hint in the ask (`seam: "sell.overlay"`) or an
overlay-only page entry.** The tile list itself was not driven (needs a
pages-level harness). The core card is ut-docs#7487 (overlay-only view entry).
The tile is there with the switch off too, so the switch alone does not make
this version invisible: an installed 0.4.0 shows one more menu tile.
