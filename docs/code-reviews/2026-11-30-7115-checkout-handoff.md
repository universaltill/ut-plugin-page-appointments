# Review record: checkout handoff (ut-docs#7115, epic #7111)

Date: 2026-11-30. Branch `feat/7111-run2`, plugin 0.4.0. Reviewer: Fable
(one combined review, not the model that built it). Notes of the other
phases: `temp/epic-appointments-build/{ba,arch,ux,dev,tester}.md`.

## What shipped

- Manifest 0.4.0: hook `sale.completed`, page entry `till`
  (`appointments.till`), the sell-screen button now opens that view. No
  permission change.
- `sale.completed` route (`app.onSaleCompleted` ->
  `checkout.Processor.HandleSaleCompleted`): completes a visit when every
  service line is in a paid sale, matched by `ref` and `ref_plugin`.
- "Take to till" section in the till overlay (core `suggestions`,
  `add_to_basket` with ref `appt:<id>:<i>`).
- Setting `checkout_handoff`, default off, with a manager toggle.
- Real-host test `TestAppointmentsRealHost_7115`, `docs/evidence-7115.md`.

## Verdict

Mergeable as unpublished code. NOT ready to enable or publish: finding 1.

## Findings

| # | Severity | Finding | Outcome |
|---|---|---|---|
| 1 | Major | The switch does not make the version invisible. The page entry `till` is a menu tile ("Appointments at the till") with the switch on or off. Off: it shows the same content as "Appointments today". On: core refuses the page whenever it holds a "Take to till" button. Read from core `origin/main` (`manifest_abi3.go` `overlayPageEntry`, `pages/plugin_page.go`, `menu_page.go`); the tile list was not driven on a till. The manifest cannot hide a page entry, so the plugin cannot fix it alone. | Accepted for merge only because the plugin is unpublished and has no release workflow. README, CLAUDE.md and evidence-7115.md said "dark" without this; corrected. Gate: no enable, no publish before ut-docs#7487. |
| 2 | Medium, fixed | `HandleSaleCompleted` ignored only `sale_type == "return"`; a missing or future type completed the visit (fail open). Core sends `sale` or `return` today (`sales.sale_type` is NOT NULL, `pos_api.go` passes it through). | Fixed: only `sale_type` `sale` completes (`checkout.SaleTypeSale`). New test `TestHandleSale_OnlyASaleCompletes` failed first ("sale_type \"\": completed"), passes now. Two test helpers set the type. |
| 3 | Low, accepted | The hook makes the till start this plugin on every completed sale, switch on or off. Off: two settings reads, then return. Core delivers `sale.completed` non-blocking (`ipc.go` `eventModes`), so the tender path does not wait. Cost on a real till not measured. | Documented in README. |
| 4 | Low, accepted | `appt.cal.till_more` uses "visit(s)"; no plural form. Help text is a paragraph above the settings form, not under the toggle. | Left; wording can change in Weblate source later. |
| 5 | Low, accepted | `min_pos_version` stays 1.0.0. On a till older than ut-docs#7206 the overlay with the switch on would be refused. | Release-time item (arch D4), already in README. |
| 6 | Info | The client's first name is in the section heading (a paragraph), never in a suggestion, a basket line, a ref or the published event. Same data the overlay table already shows. Legal condition for #7115 (no deposit logic, no client name on the receipt or basket line) holds: the label is the service name, the ref is an id, core names and prices the line from the catalogue. | No change. |

Checked and found correct:

- Wire tags against core `internal/plugins/ipc.go` at `origin/main` 685daaa6b:
  `sale_id`, `sale_type`, `cashier_id`, `line_items[].sku`, `quantity`
  (float), `ref`, `ref_plugin` (both `omitempty`). Core's card-field redaction
  round-trips through `SaleCompletedEvent`, which keeps `ref` and
  `ref_plugin`. The data-class gate (`event_dataclass.go`) applies only to
  `ai.agent` plugins; this plugin needs `events:receive`, which it holds.
- Suggestion limits against core `internal/pluginview/suggestions.go`: 20
  items, sku 128 bytes, qty 1..999, ref `^[A-Za-z0-9._:-]{1,64}$`; overlay
  seam needs `view:sales`, which the plugin holds.
- Only own `ref_plugin`: empty, foreign, suffixed and upper-case ids are
  ignored; a foreign line cannot fill a gap.
- Idempotency: redelivery gives `duplicate`, a different sale gives
  `other_sale`; `Commit` is guarded on the state read, so two wasm instances
  cannot both complete. Crash order (state, events, outbox) is unchanged from
  the reviewed #7208 code; the tick rebuilds and republishes the outbox.
- Switch: `DefaultSettings` false, absent key = off, replica returns before
  any write, flag-off overlay is byte-identical to the old one.
- Money: no arithmetic added; no price in a suggestion. i18n: 10 new keys,
  English only, in `locales/en.json`; no left/right wording.
- `scripts/validate.sh` matches core's `validateButtonOpensView` rule for
  this manifest. No secrets, no real shop or client names in test data.

## Extra verification (done by the reviewer)

- Mutants in a scratch copy (production tree untouched), each killed by a
  test, not by a compile error: `ref_plugin` filter removed; flag check
  removed in the route; replica check removed in the route; flag check
  removed in the overlay; wire tag `ref_plugin` renamed.
- `scripts/verify.sh` after the fix: exit 0, `verify: OK` (gofmt, vet host +
  wasip1, race tests, build, validate v0.4.0, secret scan, package).
- Real-host run after the fix: see "Real host" below.

## Real host

`scripts/realhost.sh <clean clone of universal-till at adb16f310>
TestAppointmentsRealHost_7115`, run by the reviewer after the fix on the
artifact `verify.sh` packaged: PASS (534 s). The log line
`outbox published flag: [{"published":1}]` was printed. That flag is logged by
the test, not asserted, so claim 4 of evidence-7115.md ("the real host
accepted the event_publish") rests on the log line of a run, not on a failing
check; noted in the evidence file. The scratch clone was left clean (the
script removes its three test files).

## Not verified

- Core's overlay document validator and the signed pick route
  (`/api/pos/plugin-view/pick`) with this plugin's document; overlay GET,
  pick, pay, then `sale.completed` through the real EventBus (subscription,
  redaction, delivery). The real-host test hands the event straight to the
  guest.
- The menu tile list on a running till (finding 1 is from reading core).
- Touch device, screenshots, RTL, 360 px, long locales in the rendered
  overlay. No visual surface was looked at by anyone in this cycle.
- Core newer than adb16f310 for the real-host run (wire structs were read at
  685daaa6b, not run).
- The cost of the hook per sale on a real till (finding 3).
- The Dev's two earlier real-host PASS runs (232 s, 346 s): not reproducible
  after the fact; the reviewer's own run is the evidence here.

## Pre-flight

Pre-flight: till user-visible behaviour: help topic and screenshots
`deferred -> ut-docs#7487` (nothing is visible to a shop until publish; must
ship with the enable). New `en.json` keys: `updated` (`locales/en.json`; this
repo has no `en.meta.json`). Plugin manifest: no new type, host function or
manifest field, `n/a`. ut-docs reference notes (plugin-views.md,
appointment-v1.md): `deferred`, other repo, to be done with the enable.
Review record: this file.

## Deferred

- ut-docs#7487: overlay-only page entry (or an overlay hint in the ask) in
  core. Blocks enabling `checkout_handoff` and publishing 0.4.0.
- Pages-level harness run (overlay GET + pick + pay) and the device/RTL pass.
- `min_pos_version` at release. Phone requests from a replica (#7121).
