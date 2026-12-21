# Fixes: independent review of the booking release 0.5.0 (2026-12-20)

Date: 2026-12-20. Branch `feat/booking-release-0.5` (origin/main plus
`feat/booking-integration`, `feat/booking-engine-v2`,
`feat/booking-queue-labels`; manifest 0.5.0, `markets: ["GB"]`, SDK pinned to
till main, no local `replace`). The review is
`unitill/temp/fable-review-1220/booking.md` (outside the repo), sections 3
(plugin), 4 (S12-S18), 5, 6 and 8. P1, P2 and P3 were done before this round
(`76a2996`, `29dd073`; `go.mod` has no `replace`, the manifest has
`markets: ["GB"]`).

Rule for every behaviour fix: the failing test first, committed on its own
("test: red: ..."), then the fix in the next commit. Commit order shows it.

## Findings and their commits

| Finding | Red | Green | What |
|---|---|---|---|
| P5 kiosk sign-in | `5e2c3d7` | `f574813` | The self-order kiosk / customer-screen sign-in (core user id `kiosk`, role cashier) gets the queue board only. Before: it opened the calendar, the waiting list and the till popup, and a posted `do_cancelc_` cancelled a booking. `src/app/sections.go` `allowedAs`, `kioskRefusal`; `src/app/app.go` `handle`. |
| P5 on a replica | `097d6e8` | `535f0ba` | A replica draws the main till's snapshot (first names) for every view before any section rule; a satellite till is a kiosk. The kiosk sign-in is refused there. |
| S13 customer erasure | `f8e9f17` | `770cf12` | Owner decision: `customer.erased` blanks the first name on every row of each linked booking's chain (purge event, reason erasure) and on that customer's waiting-list rows (name and ref), then drops the links. Names before links, so a crash leaves the links for the retry. `TestCustomerErased_DropsTheLinksOnly` became `TestCustomerErased_BlanksNamesAndDropsLinks`; a store test runs on memdb and real SQLite (the append-only triggers allow exactly this blanking). |
| S14 min_pos_version | `c3a6399` | `dff2e07` | `0.43.0`, checked by `scripts/validate.sh`. See "S14" below. |
| S12 online settings | `a32f444` | `d423bdc` | The online lead time, horizon, auto-confirm, new-persons switches and a type's "Bookable online" are not shown and never read from a post; stored values stay. The board refresh and offer time now save on their own (before, they were saved only inside the online block). |
| S18 CLAUDE.md | n/a (docs) | `7dd189a` | ADR-0221 Accepted 2026-11-28; release workflows on main; 0.5.0 layout. |
| Nits | n/a (coverage, green at once) | `b670ff8` | 2027 UK clock-change days (engine availability, visit search, grid); a cashier's forged `markpaid_` / `k_markpaid_` through the whole router. |
| Day view past the host deadline (debug till, 2026-12-21) | `378fdbc` | `caad3e0` | After a 5th booking (3 people, 4 services) `GET /plugin/appointments` failed on every open with "context deadline exceeded" (~2 s). Not a loop: `freeStarts` (`src/calendar/calview.go`) searched each person x service through `freeSlots` (`src/calendar/booking.go:382`), which re-read the day's bookings (one host call per booking for its lines) and the protected times each time, and the grid called it once per person column: 135 host calls for that day (122 before the booking, just under the deadline on a loaded Mac). `loadDay` now reads a date once per screen; `freeSlotsIn` / `freeStartsIn` search in it. The same day, from a copy of the debug till's database: 36 host calls, same document. |
| Harness | n/a | `2b718b1` | `scripts/realhost/*.txt` drive the 0.9 calendar; S16 atomicity check added. See "Real host" below. |

## S14: how core reads min_pos_version

- Every host part the plugin draws or calls first appears in universal-till
  commit `eb66d7005` (2026-12-17); `git tag --contains` gives `v0.43.0`
  first: `time_grid` with `block_action`, `select_action`, `light_spans`,
  `scroll_to`; `month_grid`; `resize_action`; the suggestions `set_customer`
  effect and the customer field; `customers:pick` and `customers_names`
  (`CustomerNamesMax`). v0.42.0 has none of them. `users.list.v1` is older
  (v0.31.5). The guest SDK (`sdk/plugin`) has no change between v0.43.0 and
  the pinned main pseudo-version. The review said v0.44.0 in P2; v0.43.0 is
  the first.
- Core compares parts numerically (`internal/plugins/update_checker.go`
  `compareVersions`) in `ManifestVerifier.VerifyCompatibility`, but the
  marketplace installer calls it with a hard-coded system version `"2.5.0"`
  (`internal/plugins/installer_marketplace.go:426`), so any min up to 2.5.0
  installs: core does not enforce it today. The cloud's
  `catalog.CompatibilityEvaluator` (a string compare, a TODO) has no caller.
  The upload rules in ut-cloud `pkg/manifest` only demand a minimum for
  settings v2 / settings report / notify / provider permissions; none
  applies here, and 0.43.0 is above all of them. So the field is
  declarative; it is set right for when core enforces it.

## S15: an update with new permissions (finding only, no code change)

- Only language packs auto-apply (`internal/pages/plugin_update_scheduler.go`
  `pluginUpdateCheckTick`, ut-docs#1953). Appointments 0.5.0 waits as a
  pending update until someone presses Update in Plugins; a joined till
  follows its main till.
- On that update, `GrantDeclaredPermissions` grants every permission the
  plugin declares for the first time (`installGrantsPermission`,
  `internal/plugins/installer_marketplace.go:702`): `view:users` and
  `customers:pick` are granted with no further prompt. Only the AI-tool,
  tap-device and broker-net permissions stay ungranted. A permission the
  operator revoked earlier stays revoked.
- There is no permission diff or consent step at update; the store detail
  page lists the permissions as badges.
- The new `customer.erased` hook is registered by the new manifest; the
  event carries data class customers and is gated only for `ai.agent`
  plugins (`internal/plugins/event_dataclass.go`), so it reaches this
  plugin with `events:receive`.
- Plugin side needs nothing: without `view:users` the link page says the
  till did not share its sign-ins; without `customers:pick` the calendar
  keeps first names only. Whether core should ask again for new permissions
  on update is a core question (not raised as a card here).

## S16: is a plugin migration atomic? (finding; test added, no change)

- Yes, and more: `internal/db/plugindb/migrate.go` `migrate` applies EVERY
  pending migration of one install or upgrade in ONE transaction (SQLite DDL
  is transactional), each statement checked, the ledger row inside the same
  transaction. A failure or a crash anywhere (mid-0005 included) leaves the
  database as it was; the next start applies the set again. The host also
  keeps a pre-upgrade copy (`RestorePreUpgrade`).
- Evidence: `TestApptEvidence_Migrations_7113` now rolls a 0.1.0 database
  (migrations 1-2) forward through every migration plus a failing extra one:
  the ledger stays at 2, `sqlite_master` is byte-identical, the row written
  at 0.1.0 is kept; the normal roll-forward then works. Migration 0005 was
  not edited.

## S17: shop zone (finding, no change)

`shop.context.v2` (universal-till `internal/data/core_views.go`
`ShopContextV2Row`) carries `store_name`, `till_name`, `currency_code`,
`currency_decimals`, `locale`, `country`, `business_date`; no time zone
(core computes the business date in `time.Local`). The zone stays the
setting `shop_zone`, default Europe/London, which is right while the plugin
is GB-only. Seeding needs a zone field in a future `shop.context` version.

## Real host

`scripts/realhost.sh ../wt-till-booking-1220-main <Name>`, one at a time,
against universal-till origin/main `7ce900a3d` (v0.44.0-6):

All nine pass on `2b718b1`, each run separately: TestAppointmentsRealHost_7208,
TestAppointmentsRealHost_7115, TestApptEvidence_Migrations_7113,
TestApptEvidence_AppendOnly_7113, TestApptEvidence_Privacy_7113_7114,
TestApptEvidence_Offline_7113_7114,
TestApptEvidence_CreateMoveCancelOverlap_7114,
TestApptEvidence_KeysAndLongText_7114, TestApptEvidence_DistinctIDs_7114.
The Mac was under heavy load from other sessions (load average 250-440), so
the slow ones ran with `GOFLAGS=-timeout=90m` (7115 took 644 s; go test's
default 10 min timeout killed it once under that load, a timeout and not an
assertion). Before this round 7115, CreateMoveCancelOverlap and
KeysAndLongText failed.

Harness changes (intent kept, no assertion weakened):

- 7115: the popup is now rows that open a visit, then Start service puts it
  in the chair and Add to basket offers core suggestions (the old one-tap
  `ci_` button is gone from the 0.9 popup). The test opens the row, presses
  Start service, checks the suggestions (ref, sku, qty, name, no client name
  or price inside), then the Take-to-till heading on the list; the visit is
  `in_service` instead of `checked_in` before the sale.
- CreateMoveCancelOverlap: the day view is a `time_grid`; the test reads its
  blocks (key `b<token>`, title, time), taps a block through `block_action`
  with the row key, checks the panel offers Move and Cancel, and drives
  `k_move_` / `k_findmove_` / `k_domove_` / `k_ask_cancelc_` /
  `k_do_cancelc_` as the panel posts them. "The old slot is gone" is now
  checked on the blocks (the grid's hour marks always show 10:00). The
  cancel notice is "Customer cancels done for Zoe" (label pack wording).
  The walk-in is seated from the Walk-ins and waiting list section
  (`zw_seat_`), and the seated visit is checked in the table.
- KeysAndLongText: failed for the same reason (no `open_` on the grid: a nil
  match, then an index panic); then its key scan matched the grid's row keys
  (`"key":"t2026..."`), which are not texts. It now takes only text objects
  `{"key":"..."}` and walks more of the 0.9 UI (block panel, week, month,
  every section, the till popup).
- Migrations: the S16 check above.

## Gate

`REQUIRE_SQLITE=1 bash scripts/verify.sh` on `2b718b1`: OK (gofmt, vet host +
wasip1, race tests, coverage engine 95.8% and money 100%, build, validate,
secret scan, package). Not pushed; no PR, merge or tag.

After the day-view fix (`caad3e0`): `scripts/verify.sh` OK again (engine
95.8%, money 100%), and the calendar realhost tests pass again, each alone
(`GOFLAGS=-timeout=90m`): TestAppointmentsRealHost_7115,
TestApptEvidence_CreateMoveCancelOverlap_7114,
TestApptEvidence_KeysAndLongText_7114.

## Final review round (2026-12-21)

The final independent review is
`unitill/temp/fable-review-1220/booking-final-plugin-my.md` (outside the
repo, plugin part). Same rule: red test committed first, then the fix.

| Finding | Red | Green | What |
|---|---|---|---|
| B1 host calls per screen | `ae40b86` | `0594c7d` | `Repository.Current` read each booking's lines with a host call of its own, and the week re-read each day through `loadDay`. Now one statement reads the lines of the whole range (`SQLListLinesWindow`, like the holds), the grid builds each day's free-slot data from the range it already read (`dayFrom`), and the protected times are read once. Counting DB, 3 people, 4 services, manager: day 31 -> 25, week 79 -> 25, month 36 -> 24 host calls with 2 bookings a day; with 30 a day it was 87 / 471 / 232 and is now the same 25 / 25 / 24. `TestCalendarViews_HostCallsDoNotGrowWithBookings` (src/app) pins it. |
| B1 remembered view | `ae40b86` | `0594c7d` | The chosen view and person were saved before the page drew; now `rememberCal` saves them only after `calDocument` returned a page (`TestCalendar_AFailedDrawIsNotRemembered`). |
| S1 kiosk `board_` actions | `37504c3` | `cacaa74` | Only `board_refresh` (with or without `k_`) is the board section, and it is answered by the board view. Any other `board_` name is a calendar action, refused to the kiosk. Before, `board_x` drew the day with first names, and so did the board's own refresh button (the kiosk's board carries no section code). |
| S3 linked staff on a replica | `c6b203e` | `22d31f9` | The snapshot carries the sign-in links (core user id and person id only, at most 100; `null` past that or from an older main till). The replica scopes a non-manager to the linked person before drawing; with no links known a non-manager sees no booking until the main till publishes again (on its next action or tick, at most the hourly refresh). Unit cases for `ScopeTo` and the cap: `4066344` (coverage, green at once). |
| S5 sale after a move or resize | `80701ed` | `4c9d2df` | `adapter.Checkout.Appointment` follows the supersedes chain (`Repository.HeadOf`, bounded) to the live row; the commit stays guarded on that row's state. A redelivery is still a no-op. |
| S4 mixed 0.4.1 shop | n/a (pinning test) | `7890ff7` | No behaviour change. Pinned: New booking offers people only, a chair-only service is refused for everyone, the day has no chair column, the chair's old booking is kept. Found while pinning: that kept booking was not drawn on the calendar at all (`people` listed only `isWho` resources); fixed in the next row. |
| S4 follow-up: chair bookings not drawn | `787420a` | `eb6207f` | A resource that leads a live booking in the shown range but has no column (a mixed 0.4.1 shop's chair) gets one after the people (`orphanLeads`), in Day, Week and Month; the booking opens from its block. No booking in range: no chair column. The column offers no free slots (`freeStartsIn` skips non-who columns). No extra host call (the B1 test still passes). |

Not changed here: S2 (`min_pos_version` not enforced by core; see S14
above) and the my. items (S6 to S8) are outside this repo.

Gate for this round, on `4066344`: `REQUIRE_SQLITE=1 bash scripts/verify.sh`
OK (engine 95.8%, money 100%). Real host against till origin/main, each test
alone with `GOFLAGS=-timeout=90m`: TestAppointmentsRealHost_7115 (186 s),
TestApptEvidence_CreateMoveCancelOverlap_7114 (256 s),
TestApptEvidence_KeysAndLongText_7114 (99 s),
TestApptEvidence_Migrations_7113 (1 s): all pass. Not pushed; no PR, merge
or tag.

S4 follow-up gate, on `eb6207f`: `REQUIRE_SQLITE=1 bash scripts/verify.sh` OK
(engine 95.8%, money 100%); real host, each alone: TestAppointmentsRealHost_7115
(62 s) and TestApptEvidence_CreateMoveCancelOverlap_7114 (74 s) pass. Not
pushed.

## Merge of origin/main 0.4.2 (2026-12-21)

`a27dfc3` merges origin/main (0.4.2, PR #11: `26f6529` red, `591bd3d` fix,
"New booking says exactly what setup is missing"). The version stays 0.5.0
(markets GB, min_pos_version 0.43.0). The setup notice runs on the 0.5 "who"
rule (`setupGap` with `leadStaff` / `isWho`) and falls back to `dayCal`. The
four setup texts take the shop's label-pack word (`errNotice`, `env.noun`),
because the calendar's English may not say staff or client (labels guard).
The 0.4.2 tests pass unchanged. Gate on `a27dfc3`: verify.sh OK (engine
95.8%, money 100%); real host 7115 (58 s) and CreateMoveCancelOverlap (57 s)
pass, each alone. Not pushed.
