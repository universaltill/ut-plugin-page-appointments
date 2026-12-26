# ut-plugin-page-appointments — rules

`page`-type plugin for Universal Till: own appointment calendar (ADR-0221,
Accepted 2026-11-28 for the own-calendar parts; the provider-calendar parts
wait for ADR-0201). ADRs are binding: ADR-0001 (runtime wasm), ADR-0002 (type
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
- Calendar (0.8.0): `src/calendar/grid.go` is the pure grid model (an axis
  of minutes from a whole hour, a column per person in Day or per day in Week,
  bookings as spans with light buffer/processing parts, shades for closed
  time, breaks, time off and time still kept; DST-safe). `src/calendar/calview.go`
  emits core's `toolbar`, `time_grid` and `month_grid` (ADR-0121 s7 addendum):
  core draws; free slots come only from the engine (`freeStarts`, the chosen
  service's length), and New booking / save search again. State is in the URL
  (`view`, `date`, `staff`, `svc`) and in `cal*_<m>_<yyyymmdd>_<who>` actions;
  a flow started on the calendar carries `k_` on its actions so it returns
  there. The last choice per sign-in is `calendar.CalPrefs` (settings key
  `calpref:<user>`). There is no day list (removed, owner 2026-12-16): the
  walk-in queue is on the Walk-ins and waiting list page (`waitlist.go`,
  `walkinsDocument`); `view=list` and `day_`/`today` just draw the calendar.
  The month never reads its visits in full: `Store.Month` (`src/store/month.go`)
  has the database count them per day and person and hand out the few lines
  each day shows (ut-docs#8351). A new month feature must stay inside that.
  Android tills interpret the plugin, about 6 times slower than a Mac does, and
  a view gets 2 s: do work once per screen, not per visit, person or service.
  The grid's free slots come from `engine.StartSearch`, which must decide as
  `VisitAvailability` does (property test); `TestCalendarViews_Cost` holds what
  a view may cost.
  One booking's length: `length.go` (panel stepper, grid drag via
  `resize_action`, `engine.Resized` + `engine.LongestVisit`). Who does what:
  `engine.DoneBy`, admin page `appointments.whodoes` (`src/admin/services.go`).
- One tile (owner 2026-12-16): the manifest has ONE menu page, Appointments
  (`calendar`, view `appointments.day`, icon `calendar`), the overlay-only
  `till` page and the sale-screen button `open-today`. Every other screen is a
  section of that page (`src/app/sections.go`): GET `tab`/`sub` params pick
  it, posted actions carry `z<code>_`, and a slim navigation toolbar heads
  each one by role (linked staff: calendar only; managers: Services, Team,
  Settings too). A customer screen opens the board at `?tab=board`.
  The self-order kiosk / customer-screen sign-in (core user id `kiosk`)
  gets the queue board only, by URL or by a posted action, and nothing on a
  replica (`allowedAs`, `kioskRefusal`; review 2026-12-20 P5).
  Sign-in links (migration 0007, `calendar.StaffLinker`, `src/calendar/links.go`):
  a manager links a person to a till sign-in from `users.list.v1` (view:users;
  never the `kiosk` sign-in); a linked non-manager sees only that person's
  bookings everywhere in the calendar (`env.mineOnly`, `mineOK`), on a
  replica too: the snapshot carries the links and `Payload.ScopeTo` applies
  them (no links known: a non-manager sees no booking).
- `src/labels` — vertical label packs (ut-docs#8354): neutral nouns and states
  mapped to locale keys per pack. Vertical words live only in `locales/`;
  `labels_test.go` guards `src/engine` and `src/store`, and keeps
  Staff/Client words out of the calendar's `appt.cal.*` text (screens draw
  the pack's words through `env.word`). Who serves is `calendar.env.isWho`
  (people only; chairs only in a person-less 0.4 shop). A resource that
  leads a live booking in the shown range but has no column gets a
  draw-only column after the people (`orphanLeads`), so no stored booking
  disappears from the calendar.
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
- The till starts the plugin anew for every ask, so start-up work and
  reflection are paid on each tap: patterns are `src/lazyre` (compiled when
  first used, guard test), rows and texts are read, and the calendar's answer
  is written, by `src/flat` (a subset; anything else falls back to
  encoding/json, and tests and fuzzing hold the two equal).
- `src/hostdb` (db_exec/db_query), `src/hostview` (view_query) — the only
  code that calls host functions, through the Go guest SDK. `src/app` routes
  events (`ui.view.ask`, `ui.action.ask`, `sale.completed`, the schedule
  tick, the two online booking events); it has no build
  tag, so the whole plugin runs natively in tests on the SDK's fake host.
- Checkout handoff (ut-docs#7115): the overlay view `appointments.till`
  (`src/calendar/overlay.go`, the only place that draws core `suggestions`;
  `appointments.today` never does) and the `sale.completed` route
  (`app.onSaleCompleted` -> `checkout.Processor.HandleSaleCompleted`, only lines
  whose `ref_plugin` is this plugin). Both read the setting `checkout_handoff`
  (default on since 2026-12-16). Take to the sale (`src/calendar/tillpay.go`):
  the popup rows say what each visit is booked for; a tap opens it with
  Start service (booked -> checked in -> in service, actor and time on the
  events) and Add to basket (one suggestion per service, ref `appt:<id>:<i>`;
  core adds each at the catalogue price, once per ref while in the basket).
  The calendar panel posts `calendar.GoToSaleAction` + token (`paygo_<tk>`;
  the old `receipt_` button maps to it): in the chair, remembered per sign-in
  (`TillFocus`, settings key `tillfocus:<user>`), redirect to the till route,
  which core turns into the sell screen with this popup open on that visit.
  The receipt-picker page is gone. The booking panel (`actions.go` `detail`/
  `actionRow`): icon rows (when, who, what, price), one primary for the state
  (`begin_` Start service straight to the chair, then `paygo_` Go to sale),
  Move and Change length (`lenopen_`/`lenshut_`; the stepper is folded away
  until then), the rest in More. Mark as paid already (`markpaid_`, manager,
  core confirm): `engine.TransitionInput.MarkedPaid` completes with no sale
  ref, event reason `engine.ReasonMarkedPaid` with who and when. The `sale.completed` JSON tags are pinned to core's
  `SaleCompletedEvent` by `checkout_test.go` and the real-host test. Only
  `sale_type` `sale` completes a visit (fail closed). The page entry `till`
  is `config.overlay_only` (ut-docs#7487): no menu tile, reached only by the
  sale-screen button `open-today`.
- 0.5.0 additions: engine v2 schema (migration 0005: resource kinds,
  segments, types, protected times, waiting list, extension fields; 0006
  service needs a person), sign-in links (0007), booking customers (0008,
  `customers:pick`: core's opaque customer id only, first names read live
  through `customers_names`). `customer.erased` blanks the first name on
  every row of each linked booking's chain and on that customer's
  waiting-list rows, then drops the links (`store.ForgetCustomer`).
  The shop zone stays a setting (default Europe/London): `shop.context.v2`
  carries no time zone.
- Online booking (0.6.0, ut-docs#8637; ADR-0267, ADR-0270; the wire shapes
  are the shared contract of 2026-12-23, mirrored by ut-cloud
  `internal/bookinghost.Projection`, which decodes strictly: never add a
  field to the feed before the cloud knows it). `src/feed` is the pure
  builder of feed P (snapshot `availability`, 256 KiB: staff data, plus
  `released`, the cloud's own booking ids of online visits cancelled or
  marked no-show on the till, ut-docs#8692, declared `client_ref`, and in
  `released_moved` the last start of those staff had moved; no name,
  no id of the till's own, no reason). `src/app/online.go` wires it:
  `publishFeed` after every action and on the tick, put only when the
  content hash changed or after six hours (hash and time are notes in the
  settings table, `store.Note`), nothing while the manifest setting
  `online_booking_enabled` is off (read with `settings_get`; core's gate
  reads the same key). `src/online` applies `<id>.booking.created`: the
  appointment id is the cloud's booking id, written by `Repository.Create`
  like a desk booking with `source = own` (a source other than `own` is
  treated as provider-mastered in about 15 places: do not write `online`
  there before all of them are changed); the origin, the cloud sequence
  and the first reply are in `online_bookings` (migration 0009), read
  before anything else, so a replay answers the same. A `requested`
  booking is refused by `engine.VisitAt` plus the locked protected times; a
  `confirmed` one is never refused (override event, actor
  `online.ForcedActor`). `<id>.booking.cancelled`, `<id>.booking.move` and
  `<id>.booking.move_undone` (0.7.0, puts back a move the cloud refused)
  (`src/online/change.go`, ut-docs#8351) are the client's own changes: a
  change's answer is a row of `online_bookings` too, keyed by the change id,
  with no appointment. `<id>.online.page` stores the page link (https
  only). Lead time and horizon are on the Settings page; auto-confirm, "new
  persons online" and a type's "Bookable online" are still stored but not
  shown or read. `min_pos_version` is 0.46.0, the first till release that can
  upload the feed, delete it at switch-off and deliver the event; `validate.sh` checks
  it and the exact `cloud_records` block. Tills from v0.45.1 refuse to install
  a version that asks for a newer till; v0.44.6 and v0.45.0 do not look at it.
  Publish only after till v0.46.0 is out. A wider `cloud_records` declaration (a new item, a new
  `personal` value) needs its own review record first (ADR-0270 section 3).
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
repo; not part of verify.sh). `scripts/realhost-slow.sh` estimates the calendar
views on a slow till (Docker, a share of one CPU); the host gives a view 2 s.
`scripts/realhost-speed.sh <till checkout> <artifact>` estimates them on an
Android tablet (interpreter) and a Pi 4, for any version of the plugin.

## Release
Merging a new `manifest.json` version to main releases it:
`auto-tag-release.yml` tags `vX.Y.Z` and dispatches `release.yml`, which
packages, publishes to the marketplace and auto-approves (repo variable
`AUTO_APPROVE`); `approve.yml` re-approves an uploaded release by hand (owner
lane only, after comparing its permissions with the last approved one). So a
merge to main ships to every shop: run `scripts/verify.sh` and
`scripts/realhost.sh` first. Never publish or tag by hand. Commits: author is
the developer; AI agents go in a `Co-Authored-By:` trailer only.
