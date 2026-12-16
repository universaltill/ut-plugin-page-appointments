# ut-plugin-page-appointments — rules

`page`-type plugin for Universal Till: own appointment calendar (ADR-0221,
Proposed). ADRs are binding: ADR-0001 (runtime wasm), ADR-0002 (type
taxonomy), ADR-0009 (repo naming), ADR-0086 (the main till is the sole
writer). Manifest contract: ut-docs `reference/plugin-manifest.md`.

## Layout
- `src/engine` — pure scheduling core (availability, conflicts, state machine,
  walk-in queue incl. `EstimateVisit` for a whole v2 visit, deposit
  arithmetic, `PublicAvailability`: the no-personal-data free/busy snapshot
  for online booking, vectors in `testdata/public_availability_v1.json`). `src/money` — vendored copy of core's
  `internal/money` (source file and commit are named in its package comment).
- `src/snapshot` — pure builder of the read-only `calendar` snapshot the main
  till publishes to replicas (ut-docs design 7207): closed key set, 60 KiB cap.
  Wired in `src/app/snapshot.go` (publish on change and on the 15-minute tick) and `src/calendar/replica.go` (read-only replica page).
- `src/board` — pure builder of the queue board snapshot (ut-docs#8344): ticket
  numbers and, per setting, initials or first names only; 8 KiB cap. Drawn by
  `src/calendar/board.go` (view `appointments.board`, read-only; optional timed
  `refresh` from setting `board_refresh_s`, needs a till that knows it).
- Engine v2 on the till: `src/calendar/booking.go` searches with
  `engine.VisitAvailability`; `src/calendar/waitlist.go` is the waiting list
  (view `appointments.waitlist`); `src/adapter/v2.go` implements
  `calendar.SlotRuler` and `calendar.Waitlister` on migration 0005.
- `src/labels` — vertical label packs (ut-docs#8354): neutral nouns and states
  mapped to locale keys per pack. Vertical words live only in `locales/`;
  `labels_test.go` guards `src/engine` and `src/store`, and keeps
  Staff/Client words out of the calendar's `appt.cal.*` text (screens draw
  the pack's words through `env.word`). Who serves is `calendar.env.isWho`
  (people only; chairs only in a person-less 0.4 shop).
- `src/contract` — pure appointment-v2 contract: wire shapes, v1/v2
  negotiation and downgrade, neutral kinds, extension-field declarations
  (sensitivity `health`/`special` refused; also a CHECK in migration 0005).
- `src/store` — repository over a small `DB` interface, migrations
  (`src/store/migrations`, copied to `db/migrations` in the artifact), purge,
  queue, completion outbox, settings (incl. the dark `checkout_handoff`
  switch). `src/store/memdb` is the test double.
- `src/calendar`, `src/admin`, `src/checkout`, `src/logbook` — views and rules
  (pure over interfaces). `src/adapter` implements `calendar.Store` and
  `checkout.Store` on the repository (crash-safe write order: the host has no
  transaction).
- `src/hostdb` (db_exec/db_query), `src/hostview` (view_query) — the only
  code that calls host functions, through the Go guest SDK. `src/app` routes
  events (`ui.view.ask`, `ui.action.ask`, `sale.completed`, the schedule
  tick); it has no build
  tag, so the whole plugin runs natively in tests on the SDK's fake host.
- Checkout handoff (ut-docs#7115): the overlay view `appointments.till`
  (`src/calendar/overlay.go`, the only place that draws core `suggestions`;
  `appointments.today` never does) and the `sale.completed` route
  (`app.onSaleCompleted` -> `checkout.Processor.HandleSaleCompleted`, only lines
  whose `ref_plugin` is this plugin). Both read the setting `checkout_handoff`
  (default off). The `sale.completed` JSON tags are pinned to core's
  `SaleCompletedEvent` by `checkout_test.go` and the real-host test. Only
  `sale_type` `sale` completes a visit (fail closed). The page entry `till`
  is a menu tile even with the switch off: never enable the switch or publish
  before ut-docs#7487 (overlay-only page entry in core).
- `src/main.go` — WASI command (`//go:build wasip1`); only plugs the real host
  functions into `app`. Imports `time/tzdata` (a wasip1 guest has no zoneinfo).

## Rules
- Purity (enforced by `src/engine/purity_test.go`): no `time.Now` (inject a
  `Clock` or pass `now`), and no net/os/io/rand/sync/database imports in
  `src/engine` and `src/money`. No map-iteration order in output.
- Money: every amount is `money.Money`; raw `int64` only inside `money`.
  Deposit allocation uses 128-bit math (`math/bits`), never `int64` products.
- The engine persists and publishes nothing; the main till writes (ADR-0086).
- Stdlib only, plus the first-party Go guest SDK
  (`github.com/universaltill/universal-till/sdk/plugin`, itself stdlib-only),
  and only in `src/hostdb`, `src/hostview`, `src/app` and `src/main.go`. The
  engine and money never import it.
- Every statement is a constant in `src/store/sql.go` with numbered
  placeholders; one statement per host call (no BEGIN/COMMIT). Order writes so
  a crash leaves nothing visible or something `Reconcile` repairs.
- Migrations are append-only once merged (the host pins each checksum); add a
  new `NNNN_name.sql`, never edit a shipped one.
- Error sentinels have stable wire codes (`errors_test.go`).

## Gate
`scripts/verify.sh` is the full local gate (gofmt, vet host + wasip1, race
tests with >= 90% coverage on engine and money, build, validate, secret scan,
package). Run it before every push. CI re-runs it on GitHub-hosted runners
only; it is not the test runner.

`scripts/realhost.sh <till checkout>` is the real-host run (needs the till
repo; not part of verify.sh).

## Release
No release workflow and no tag until the owner accepts ADR-0221; the first
release slice adds `release.yml`, `auto-tag-release.yml` and the version-bump
guard. Never publish by hand. Commits: author is the developer; AI agents go
in a `Co-Authored-By:` trailer only.
