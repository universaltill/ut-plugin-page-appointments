# Review: online booking, release 0.6.0 (2026-12-23)

Date: 2026-12-23. Branch `debug/online-booking` (origin/main 0.5.0 plus the
commits below; manifest 0.6.0, `markets: ["GB"]`). Cards: ut-docs#8637
(online booking on the main till), ut-docs#8692 (a cancel on the till frees
the time on the page). ADRs: ADR-0267 (online booking), ADR-0270 (plugin
cloud records). This record holds what 0.6.0 adds, the declared deviations
from ADR-0267 section 6, and the legal review of the widened `cloud_records`
declaration (ADR-0270 go-live gate G2). The Tests and Independent review
sections are filled by the lead.

AI review, not legal advice. The owner's standing rule (2026-12-22): legal
and notice text ships once a Fable legal review approves it.

## What 0.6.0 adds

| Part | Where | Commits |
|---|---|---|
| Availability upload (feed P): one snapshot `availability`, handed to core with `cloud_snapshot_put` (the plugin has no network). Put after every action and on the 15-minute tick, only when its content hash changed or six hours passed; nothing while the setting `online_booking_enabled` is off, on a replica, or when nobody serves. | `src/feed`, `src/app/online.go` `publishFeed` | `44e0579`, `5ad6f1b`, `95ba8f3` |
| `booking.created` handling: a booking made on the public page arrives as `<plugin id>.booking.created` and is written as an ordinary visit; a replayed event gets the first reply and writes nothing. Only a first name reaches the till, never a phone or an email. | `src/online/booking.go`, migration `0009_online_bookings.sql` | `b8fff9a`, `4bece38` |
| `online.page` link: `<plugin id>.online.page` brings the shop's page link (https only), shown as text on the Settings page while online booking is on. | `src/app/online.go` `onOnlinePage`, `pageURL` | `5ad6f1b` |
| Released list for till cancels (ut-docs#8692): the snapshot lists, in `released`, the cloud's own booking ids (32 lowercase hex) of online visits that are cancelled (by the shop or by the client) or marked a no-show on the till, for visits that start between two days ago and the end of the horizon, at most 500. The cloud sets those bookings to `cancelled` and offers the time again. | `src/store/sql.go` `SQLListReleasedOnline`, `src/store/online.go` `ReleasedOnline`, `src/feed/feed.go` `released` | `9709f7c` |
| Auto-confirm of a free time (owner decision 2026-12-23): in mode "Ask this till first" a request for a time that is still free by the till's own rules is booked and confirmed at once; no staff Accept. Staff cancel it on the calendar like any booking. | `src/online/booking.go`, `locales/en.json` `appointments.setting.online_mode.help` | `4bece38`, `974802b` |
| Calendar: the booking panel says "Booked online"; with sign-in off the tab bar offers every section. | `src/calendar`, `src/app/sections.go` | `18f4733`, `e978213`, `c9fd33f` |
| Wording from this review (below). | `locales/en.json`, `manifest.json`, `README.md`, `locales/locales_test.go` | `751a3c4` (red), `8431588` (green); after the independent pass `0f78a42` (red), `62b1f12` (green); after the behaviour change `5432056` (red), `3d0ba01` (green) |

Permissions new in 0.6.0: `cloud:records`, `cloud:directive`. New manifest
blocks: `cloud_records`, `settings` (`online_booking_enabled`, off by default;
`online_booking_mode`, default `request`), two hooks.

`min_pos_version`: to be set to the till release that carries the core change
(number given by the coordinator). It reads `0.44.7` in the manifest today;
`scripts/validate.sh` refuses anything below that.

## Declared deviations from ADR-0267 section 6

Checked in the code on 2026-12-23, not taken from the README.

1. **No `source = online` column value.** ADR-0267 section 6 says the
   appointments table is rebuilt so that `source` becomes
   `own | online | provider | external`, with `channel_ref`, `confirmed_by`
   and `cloud_seq` on the appointment row. 0.6.0 does not do that. A visit
   booked online is stored with `source = own`
   (`src/online/booking.go:344` and `:415`, `Source: "own"`); the CHECK of
   migration `0002_appointments.sql:4` still allows only `own` and
   `provider`. Its origin is kept in a new table, `online_bookings`
   (migration `0009_online_bookings.sql`): `booking_id` (the cloud's id,
   primary key), `appointment_id`, `cloud_seq`, `status`, `confirmed_by`,
   `reply`, `received_at`. No name and no contact are in that table.
   Reason (CLAUDE.md, "Online booking"): a source other than `own` is
   treated as provider-mastered in about 15 places, so `online` must not be
   written there before all of them are changed.
2. **The appointment id is the cloud's booking id.** Section 6 says a UUID is
   minted where the booking is born; that holds (the cloud mints it), and the
   till uses the same value as the appointment id
   (`engine.Appointment{ID: b.ev.BookingID}`), so the `released` list needs no
   mapping for a visit that was never moved. A moved visit is followed
   through `supersedes_id` (`SQLListReleasedOnline`).
3. **`cloud_seq` is stored, not used to order.** Section 6 says the till
   applies directives in sequence order, buffers a gap for up to 10 minutes
   and asks for a resend. `src/online/booking.go` validates and stores
   `cloud_seq` (`:141`, `:230`) and applies each event when it arrives; it is
   idempotent by booking id. No ordering, gap buffer or resend request was
   found in `src/online` or `src/app/online.go`.
4. **No `channel_ref`, no `external` source** (no open API booking yet), and
   `appointment-v2` does not carry `source: online` from this plugin.
5. **Not built** (README, "Not built yet"): client cancel and reschedule,
   deposits, the staff notice for a double booking (section 5's notification
   centre entry), the held appointment rows (feed H).

A cancel that travels from the till to the cloud (`released`) is not in
ADR-0267 section 3 or 6 at all: section 3 has the main till as the writer of
visit state, and section 4 allows feed P to carry the ids of the shop's own
online bookings. ut-docs#8692 uses exactly that allowance.

## The widened declaration and its legal review (ADR-0270 gate G2)

### Scope

`manifest.json` `cloud_records.snapshots[0]` was widened on this branch from
`personal: ["staff"]` to `personal: ["staff", "client_ref"]` (`9709f7c`).
Reviewed: what a shop manager is told when the plugin is installed or
updated and when the switch is turned on; the store listing line; the
client's notice `booking-privacy-v2`; the DPA `dpa-v1.1`; ADR-0267 sections
4 and 6 and ADR-0270 section 1. Roles: the shop is the controller,
TASK RUNNER TECHNOLOGY LTD (Universal Till) its processor.

No released version carried the narrower declaration: 0.5.0 on origin/main
has no `cloud_records` block and neither cloud permission, so no shop ever
accepted `["staff"]` alone and ADR-0270 section 3 "Change of scope" is not
triggered by this change.

### Facts (read 2026-12-23)

| # | Fact | Source |
|---|---|---|
| L1 | ADR-0270 section 1 defines `client_ref` as "an id that the cloud can link to a client (for example a booking id)". ADR-0267 section 4 says feed P "is declared `personal: [staff, client_ref]` (the booking ids of the shop's own online and external bookings link to a client in the cloud's hands)". | ut-docs origin/main `adr/0270-…md` section 1; `adr/0267-…md` section 4 |
| L2 | The snapshot carries: resources (id, label, kind, active), weekly hours, services (SKU, name, price, lengths, who does them), the online policy, busy intervals (resource, start, end: no name, no id, no reason), and `released`. Nothing else about a client. | `src/feed/feed.go` `Projection`, `BusyRow` |
| L3 | `released` holds only ids of the cloud's shape (`^[0-9a-f]{32}$`), each once, at most 500; a till-made id never matches. The visits listed are in state `cancelled_by_client`, `cancelled_by_shop` or `no_show`. | `src/feed/feed.go:83-102`; `src/store/sql.go` `SQLListReleasedOnline` |
| L4 | The cloud sets this shop's bookings among those ids that are `requested` or `confirmed` to `cancelled`, frees their slot claims, does not store the list, logs a count only, and sends the client nothing ("no client notices exist yet"). | ut-cloud `debug/online-booking` `5c53bc981`: `internal/bookinghost/service.go` `Report`, `cancelReleased`; `docs/api-reference.md` "Cancel from the till" |
| L5 | In the cloud a cancelled booking's contact (full name, phone, email) is cleared 24 hours after the cancel, and the row is deleted 90 days after it. | same file, sweep (`StatusIn(StatusDeclined, StatusCancelled)` with `UpdatedAtLT`), `ContactGrace`, `RowRetention` |
| L6 | *(As first read at `fb6855263`; core `1857d4c4f` added the line of F3.)* **Core shows no words for `cloud:records`.** `permissionDescKeys` has `cloud:directive` but no `cloud:records`, and `web/locales/en.json` has no `plugins.permissions.desc.cloud_records`. The store card and the update question (`plugins.update.permissions.question`: "%s v%s asks for new permissions: %s. Allow them and update?") therefore show the bare name `cloud:records`. Nothing in core shows the `personal` list. | universal-till `debug/online-booking` `fb6855263`: `internal/pages/plugin_permission_view.go:39-74`, `internal/pages/plugin_api.go:1073-1097`, `web/locales/en.json:2015-2040` |
| L7 | Core asks a manager to approve an update only for newly declared permission names (`permissionsNeedingConsent`). A later change of a `personal` list under the same permission would raise no question. | universal-till `internal/plugins/permission_consent.go:36-56` |
| L8 | *(As first read; changed the same day, see L12 to L16.)* **Switching the setting off tells the cloud nothing.** The plugin puts no snapshot while it is off and core's gate refuses any upload. The cloud goes on resolving the page until its copy's `as_of` is 72 hours old (`MaxProjectionAge`), and deletes the copy 90 days after the last report. The plugin applies a `booking.created` event whatever the switch says. A snapshot with mode `pause` makes the page unavailable. | `src/app/online.go:120-123`, `:204-217`; universal-till `internal/plugins/wasm_cloud_records.go` `cloudSnapshotAllowed`; ut-cloud `internal/bookinghost/service.go:78`, `:355-395`, `:986` |
| L9 | The cloud does not yet check an upload against its own copy of the signed manifest or a registry's highest `personal` values ("Not yet: the check against the cloud's own copy of the plugin's signed release manifest"). | ut-cloud `docs/api-reference.md`, plugin records section |
| L10 | The notice `booking-privacy-v2` says the booking records "whether the booking was requested, confirmed or expired". `declined` (till answer) and `cancelled` (L4) are now reachable. ADR-0267's note of 2026-12-23 lists "any other new way a booking ends" among the changes that need a new notice version before they go live. | ut-cloud `locales/en-GB.json` `booking_page.notice.what.text`; ut-docs `adr/0267-…md` note "notice gate G4"; `legal-reviews/2026-12-22-online-booking-privacy-notice.md` R20 |
| L11 | DPA `dpa-v1.1` clause 3.4 lists the booking's status and the staff and availability details the till sends; clause 3.6 says the contact is removed about a day "after the booking request expires or otherwise ends". Neither says the till reports a cancel by booking reference. | ut-docs `legal-reviews/2026-12-23-dpa-v1-1-online-booking.md` section 11 |

### Statute map (UK; primary sources as read in the two records named)

| Duty | Source | Applied |
|---|---|---|
| The processor acts only on the controller's documented instructions; the contract sets out the type of personal data and the categories of data subjects | UK GDPR Art. 28(3), 28(3)(a) (quoted in the DPA v1.1 record, section 2, read there on legislation.gov.uk 2026-12-23; not re-opened today) | The switch and its help are how the shop gives the instruction, so the help must say what is sent (F1, F2); DPA wording (F6) |
| Information to the data subject at collection | UK GDPR Art. 13(1), (2) (read for the notice record 2026-12-22; not re-opened today) | The notice's list of what the booking records (F5) |
| Transparency, accuracy of what is said | UK GDPR Art. 5(1)(a), Art. 12(1) (not re-opened today: unverified wording) | No statement the product does not keep (F2) |
| Storage limitation | UK GDPR Art. 5(1)(e) (not re-opened today: unverified wording) | Switch-off and the 90-day copy (F2, X1) |
| Staff data sent on the employer's instruction | ADR-0270 section 1 and section 5 "Roles and readers" (design, not statute) | Help names staff names, hours and time off (F1) |

No comparator table: these are a permission line, a setting's help and a
listing sentence, not merchant terms. The comparators for the notice and the
DPA are in their own records.

### Findings, ranked

**Must fix before release**

| # | Finding | Severity / likelihood | Current text | Approved text | Where | State |
|---|---|---|---|---|---|---|
| F1 | The switch's help did not say that a booking reference leaves the till on a cancel or no-show, although the manifest now declares `client_ref`; it named "your booking page" as the receiver and not Universal Till's cloud service; it did not say time off is sent. The help is the only place a manager is told in words what the upload carries (L6). Art. 28(3)(a): the instruction must cover what is sent. | High / certain | "On: this till sends your booking page what it needs to offer times: your services and prices, the people who serve as named on the calendar, their working hours and when they are busy. The name of a person who booked is never sent. Needs a plan with online booking and the main till. Off: nothing is sent and the page takes no bookings." | "On: this till sends Universal Till's cloud service, which runs your booking page, what the page needs to offer times: your services and prices, the people who serve as named on the calendar, their working hours and when they are busy or off (no reason is sent). When a booking made online is cancelled or marked a no-show on this till, the till also sends that booking's reference, so the page can offer the time again. This till never sends the name, phone number or email of a person who booked. Needs a plan with online booking and the main till. Off: this till tells the cloud service to delete the details it sent. While this till is online, the page closes and the details are deleted straight away. A till that is offline does it when it is online again; until then the page can stay open for up to 3 days, and the details are deleted after 90 days at the latest. Backup copies expire later. Bookings already made are not deleted, and this till still answers one made before the page closed. A booking you cancel while this is off is passed on only when you switch this on again. Your page link stays the same; after you switch this on again the page opens within about 15 minutes while this till is online." | plugin `locales/en.json` `appointments.setting.online_enabled.help` | **Done**, `8431588`, `62b1f12`, and after the behaviour change `5432056` (red) and `3d0ba01` (green; third round, below); pinned by `TestOnlineEnabledHelpSaysWhatIsSent_G2` |
| F2 | "Off: nothing is sent and the page takes no bookings" was a promise the product does not keep (L8): the page can take bookings for up to 72 hours after the switch goes off, and they are applied on the till. | High / certain for any shop that switches off | (last sentence of the text above) | (the approved text above from "Off:" to its end) | same key | **Done**, `8431588` and `62b1f12`; rewritten again in the third round (F1b) when the behaviour changed (X1) |
| F3 | The install and update question shows the bare name `cloud:records` with no words (L6). ADR-0270 section 1 says the declaration "is shown in the install permission prompt and the store listing"; gate G2 asks for reviewed wording. A manager approves a permission that lets personal data leave the till without being told so. | High / certain | none (key missing) | New key `plugins.permissions.desc.cloud_records`: "Send data from this plugin to Universal Till's cloud service, for your shop's account and for an online feature you switch on in the plugin's settings. This can include details about your staff (names as you entered them, working hours, time off) and references that the cloud service can link to one of your customers. It sends nothing while that feature is off or your plan does not include it. Only plugins published by Universal Till can have this permission." | universal-till `web/locales/en.json` (new key, with its `web/i18n-meta` entry) and `internal/pages/plugin_permission_view.go` `permissionDescKeys`: `"cloud:records": "plugins.permissions.desc.cloud_records"` | **In core** as `1857d4c4f` with exactly this text (read 2026-12-23). After the behaviour change one sentence is inexact: see the third round, F3a |
| F4 | Under ADR-0267's note of 2026-12-23 a new way a booking ends needs a new notice version before it goes live. The till's cancel makes `cancelled` reachable (L4); `declined` already was (R20). The notice's list of statuses is then incomplete (L10). The rest of the notice stays accurate: "after the booking request expires or otherwise ends" covers a cancel, and the cloud clears the contact about a day after it (L5). | Medium / certain | "…whether the booking was requested, confirmed or expired, when you made it…" | "…whether the booking was requested, confirmed, declined, cancelled (also when {{shop}} recorded that you did not come) or expired, when you made it…"; version line "Version booking-privacy-v3, 23 December 2026"; `ONLINE_BOOKING_NOTICE_VERSION` = `booking-privacy-v3` through ut-infra Terraform. Approved here as the text of `booking-privacy-v3` together with F5. | ut-cloud `locales/en-GB.json` `booking_page.notice.what.text`, `booking_page.notice.version` (and the other locale files, English governs); ut-infra variable `online_booking_notice_version` | **To route to cloud and infra** |

**Should fix**

| # | Finding | Severity / likelihood | Current text | Approved text | Where | State |
|---|---|---|---|---|---|---|
| F5 | The notice does not say the booking is copied into the shop's till diary (R21 of the notice record; true since `booking.created` is applied). The first name is blanked on the till after the shop's own period, 90 days by default, 1 to 730 (`src/store/validate.go:14-16`, `appointments.admin.settings.field.retention`), counted from the visit's end or from the cancel (`src/store/purge.go` `ref`); the main till copies first names to the shop's other tills in the `calendar` snapshot (`src/snapshot`). | Medium / certain | "…or 90 days after the request expired or otherwise ended. Backup copies are not edited one by one…" | Insert after "…otherwise ended.": "If your booking is accepted, it is also entered in {{shop}}'s own appointment diary on its tills, with your first name, the service, the staff member, the price and the time. There your first name is removed once the period {{shop}} has set has passed since your appointment ended or was cancelled (90 days unless it chose another, never more than two years). The diary entry without your name stays in {{shop}}'s records." | ut-cloud `booking_page.notice.long.text`, in the same v3 | **To route to cloud**, with F4 |
| F6 | The mode's help says staff can cancel an online booking "like any other booking" and not that the person who booked gets no message (L4). The shop cannot read the client's phone or email either (notice record gate G2, ut-docs#8679, open), so a cancelled client may still turn up. | Medium / likely | "…Paused: the page takes no bookings." | "…Paused: the page takes no bookings. When a booking made online is cancelled on this till, that frees the time on your booking page; no message is sent to the person who booked, and this till does not hold their phone number or email." | plugin `appointments.setting.online_mode.help` | **Done**, `8431588` and `62b1f12`; pinned by `TestOnlineModeHelpSaysCancelSendsNoMessage_8692` |
| F7 | The store listing (manifest `description`) ended "Bookings are kept in the plugin's own database on this till." and said nothing of online booking: read alone, it says nothing leaves the till. | Medium / certain | "…Bookings are kept in the plugin's own database on this till." | adds: "Optional online booking, off until a manager switches it on, on a plan that includes it: the till then sends Universal Till's cloud service your services and prices, the names of the people who serve as shown on the calendar, their working hours and busy times, and the reference of an online booking you cancel or mark a no-show; never a client's name, phone number or email." | plugin `manifest.json` `description` | **Done**, `8431588` |
| F8 | The DPA does not say the till reports a cancel by booking reference (L11). The data kinds are already listed (the booking's status; the staff and availability details), so `dpa-v1.1` is not made untrue; the flow is missing. | Low / certain | clause 3.6, no such bullet | For the next DPA version, a bullet in 3.6: "when a booking made online is cancelled or marked a no-show on your till, your till sends us that booking's reference; we mark the booking cancelled and offer the time again, and we send the person who booked no message;" | ut-website `src/content/legal/en-gb/dpa.mdx` (next version, own record) | **To route** (not blocking) |
| F9 | Core does not show the `personal` list per item, as ADR-0270 section 1 says it is. F3's one line is true for every declaration a first-party plugin can make today except `client` (a first name), which no released plugin declares. | Low now / rises with the next plugin | none | Per-category lines when core draws the declaration: `staff`: "Details about your staff: names or labels as you entered them, working hours, breaks and time off (no reason)."; `client_ref`: "References of bookings or records that the cloud service can link to one of your customers. Not the customer's name or contact details."; `client`: "Details about your customers: a first name."; empty list: "No details about people." | universal-till, new keys under `plugins.permissions.cloud_records.personal.*` | **To route to core** (not blocking 0.6.0) |

**Notes (behaviour, not wording; for the coordinator)**

| # | Note |
|---|---|
| X1 | **Resolved: code changed to follow ADR-0270 section 5** (core `e3e51c514`, cloud `70928c77e`, plugin `ddb32c6`; contract `unitill/temp/booking-contract-1223.md` section B2). Switching the setting off, losing `cloud:records`, or an uninstall makes the main till send one delete for its snapshot; the cloud empties the stored projection and closes the page at once. The cloud's own switch or a plan without online booking closes the page at once and its hourly sweep deletes the snapshot. An offline till keeps the 72-hour and 90-day rules. The help was rewritten for this (third round). |
| X2 | ADR-0270 section 3 "Change of scope" (a manager accepts before a widened `personal` uploads) is not built in core (L7). Not triggered by 0.6.0. Until it is built, any later change to this plugin's `cloud_records` block must not ship. |
| X3 | The cloud's check of an upload against its own copy of the signed manifest, and a registry cap on `personal`, are not built (L9). The declaration is then a statement only; `scripts/validate.sh` and `src/app/online_test.go` pin it on the plugin side. |
| X4 | In the cloud a no-show reported by the till is stored as `cancelled`. The notice names no "no-show" status, so nothing is untrue; the shop's `my.` diary will show "cancelled" for a no-show. |
| X6 | **The shop cannot reach a client it cancels.** No message is sent (L4), the till holds no contact, and nothing in the product lets the shop read the sealed phone or email (notice record gate G2, ut-docs#8679, open). The notice's purpose "if needed, to contact you about this booking" was approved on 2026-12-22 as a purpose, not a promise, for the test shop; with a shop cancel now real, ut-docs#8679 is the fix, or the notice says plainly that a cancel sends no message. Text offered by the independent pass, **not approved here** (it changes an approved purpose line and belongs with ut-docs#8679): in `booking_page.notice.short.text`, "to hold your time. If {{shop}} cancels, you are not sent a message; to check your booking, contact {{shop}}." Owner question: collect phone and email while nobody can read them? Recommendation unchanged from the notice record (Q2): only with ut-docs#8679 done. |
| X7 | Low, not changed: the mode help does not say a request waits up to 2 hours when the till is offline and then lapses; a shop with chairs and no people sends chair labels, which the help's "people who serve" does not name (no personal data). |
| X5 | ADR-0270 gate G2 asks for a `legal-reviews/` record in ut-docs. This record is in the plugin repo; a pointer or copy in `ut-docs/legal-reviews/` is the coordinator's to add. Gates G1 (DPA names plugin data), G3 (Art. 30(2) record) and G4 (clinic packs) of ADR-0270 are not closed by this review. |

### Independent pass (Opus, 2026-12-23)

The legal skill asks for a pass on a different model from the drafter (this
review ran on Fable). An Opus subagent read the five texts against the
plugin, cloud and core code, read-only. It confirmed L2, L3, L4, L5 and L8
and that no forbidden claim word is used. Its findings, all folded in:
"Off: this till sends nothing more" was still untrue (the till answers a
booking that arrives, and a cancel made while Off never reaches the page:
F1, F2 second round, `62b1f12`); Paused reaches the page only on the next
action or 15-minute tick (F1); backups outlive the 90 days (F1); the notice
sentence about the till diary missed the staff member, the price, the other
tills and the start of the retention clock (F5); a no-show is stored as
cancelled (F4); the core line should name the cloud service and the
first-party rule (F3); nobody can tell a cancelled client (F6, X6). It
noted that ut-cloud `internal/bookinghost/service.go` was being edited
while it read, so line numbers there are approximate.

### Third round: the behaviour changed (2026-12-23, later the same day)

The coordinator decided that ADR-0270 section 5 wins over the first code
(X1). Facts read again before rewriting:

| # | Fact | Source |
|---|---|---|
| L12 | When the plugin's `requires_setting` goes off on the main till, `cloud:records` is revoked, or the plugin is switched off or uninstalled, core drops the queued snapshot and records a pending delete, then sends `DELETE …/stores/plugin-records/snapshot` (no body). 429, 401, 5xx and network errors keep it pending; it survives a restart. Never for a snapshot the cloud never got, on a satellite, or for a plan lapse. | universal-till `e3e51c514` (commit text and file list; `internal/pluginsnapshotupload/delete.go`); contract section B2 |
| L13 | On that delete the cloud empties the projection row (payload and engine version, `cleared_at` set), drops the cached availability, and the page answers as for a shop with no page; the row keeps the public key, so the link is the same after off and on. Bookings are not touched. | ut-cloud `70928c77e` `internal/bookinghost/feature_off.go` `Forget`; `service.go` (`ClearedAt` checks) |
| L14 | The cloud's sweep at start and every hour does the same for a shop whose plan no longer includes online booking or whose switch is known to be off; a till that is only offline keeps the 72-hour and 90-day rules. | same file, `SweepOff`, `RunOffSweep` |
| L15 | While the setting is off the plugin forgets the hash of its last put, so the first trigger after switching on (at the latest the 15-minute tick) puts the feed; a refused feed is put again after one hour. | plugin `ddb32c6` `src/app/online.go`; contract B2 |
| L16 | `publishFeed` still returns before building anything while the setting is off, so a cancel made then is in no upload until it is on again. `onBookingCreated` still has no switch check. | `src/app/online.go` |

Findings:

| # | Finding | Severity / likelihood | Current text | Approved text | Where | State |
|---|---|---|---|---|---|---|
| F1b | Two sentences of the approved help became untrue: the page no longer stays open for up to 3 days when an online till is switched off, and the details are no longer kept for 90 days. The Paused advice is no longer needed there (the mode help still explains Paused). | High / certain | "The page can still take bookings for up to 3 days, … to Paused (…)." and "What was already sent is deleted after 90 days without new details; backup copies expire later." | the approved text of F1 above, from "Off:" to its end | plugin `appointments.setting.online_enabled.help` | **Done** (`5432056` red, `3d0ba01` green) |
| F3a | The core line says "It sends nothing while that feature is off or your plan does not include it." When the feature is switched off the till now sends one delete request (shop, plugin id and snapshot name; no content). No shop data leaves, so the promise a manager relies on holds; the sentence is inexact, not untrue in substance. | Low / certain | "It sends nothing while that feature is off or your plan does not include it." | "While that feature is off or your plan does not include it, no data is sent. When you switch the feature off, this till asks the cloud service to delete what the plugin sent." | universal-till `web/locales/en.json` `plugins.permissions.desc.cloud_records` (and its meta entry and any test that pins it) | **To route to core** (should fix, not blocking) |
| F8a | F8's DPA bullet stays. In the same next DPA version, clause 3.6's sentence "the staff and availability details your till sends us are replaced each time it sends new ones, and deleted if it has sent none for 90 days" should gain: "; they are deleted when you switch online booking off on your till, or within 24 hours when online booking is off for your shop on our side". `dpa-v1.1` is not made untrue (deletion now happens sooner than it says). | Low / certain | as quoted | as quoted | ut-website `dpa.mdx`, next version | **To route** (not blocking) |

**Backup clause: kept**, as "Backup copies expire later." The live copy is
deleted at once, but no one verified how long a database backup holds the
emptied row's earlier content, and "deleted straight away" alone would
overclaim (the same point as R6 of the notice record). No number is given
because none was verified for this data.

**The client notice needs no change for this.** F4 and F5
(`booking-privacy-v3`) stand as written: feature off deletes the shop's
availability details, not bookings; a client's booking, its contact
clearing about a day after it ends and the 90-day entry are untouched (L13).

The help says nothing about Universal Till's own switch or a plan change
closing the page (L14): that is not the manager's action on this setting,
and "Needs a plan with online booking" stays. Not added; noted here.

### Is `client_ref` the right declaration?

Yes. ADR-0270 section 1 names a booking id as the example of `client_ref`,
and ADR-0267 section 4 says feed P is declared `[staff, client_ref]` for
exactly these ids (L1). `client` is rightly not declared: no first name or
other client detail is in the snapshot (L2, L3). `staff` is rightly declared:
labels, working hours and time off without reasons are sent.

### Verdict (G2)

**APPROVED with the listed text changes.** The declaration
`personal: ["staff", "client_ref"]` is approved as it stands. The plugin's
own texts (F1, F2, F6, F7) are changed and committed. Re-approved after the behaviour change of the third round (F1b). F3 is
in core (`1857d4c4f`), so the install question now has approved wording
once the till release named in `min_pos_version` carries it; F3a is a
should-fix there. The approval of the release for a real shop still depends
on one text outside this repo: F4 with F5 (cloud, `booking-privacy-v3`).
Residual risk: X2, X3 and X6; X1 is resolved. This is a ranked
review, not a statement that the text is compliant.

### Unverified

- UK GDPR Art. 5, 12, 13 and 28 were not re-opened on legislation.gov.uk
  today; the citations rest on the two ut-docs records named above.
- Whether `dpa-v1.1` is published on the website (only its record was read).
- Whether an internal Art. 30(2) record lists this processing (ADR-0270 G3).
- How long backups of the cloud's stored snapshot live (the help says only
  "expire later").
- Whether anything outside ut-cloud `internal/bookinghost` and
  `internal/merchantexport` can read a client's sealed contact.
- Any length limit on a manifest `description` in the marketplace upload
  (none found in universal-till `internal/plugins/manifest.go`).
- For the third round core `e3e51c514` was read by its commit text and
  file list and the contract section B2, not line by line; cloud `Forget`
  and `SweepOff` were read in code. That core sends the delete "straight
  away" rests on its upload loop (2 s) and was not timed.
- The core and cloud worktrees were first read at `fb6855263` and `5c53bc981`;
  other agents were editing the cloud worktree (`service.go`) and this
  plugin's `src/app` and `src/store` (a hold-back of `released` when the
  cloud refuses the field) during the review. Those uncommitted changes
  were not reviewed; as read they do not change what is sent.
- The ut-my-shop diary, the public page template and translations of the
  notice were not read.

## Tests

Combined Tester run, 2026-12-23 (a fresh Opus agent, not the developer), at commit `cecf209`:

- `scripts/verify.sh`: pass (engine coverage 95.8%, money 100%; store tests on real SQLite).
- `scripts/realhost.sh` against a throwaway till worktree of the core booking branch:
  `TestAppointmentsRealHost_7208`, `_7115`, `_Online_8637` (with the cancel and
  released-list steps) and the seven `TestApptEvidence_*` tests: pass.
- No tracked file changed by the run.

After `cecf209` the developers re-ran `scripts/verify.sh` and the real-host
`TestAppointmentsRealHost_Online_8637` on each later commit up to `90042d7`
(steps 4c older-cloud fallback and 4d withdrawn feed added): pass. Those later
commits were not re-run by the Tester.

Real-till proof, 2026-12-23: a devplugins till built from the core booking
branch, with this plugin installed signed from a debug cloud, uploaded its
availability; two bookings made on the public page arrived on the till
calendar, were confirmed automatically, and showed as booked online. That
run was before the cancel and feature-off commits.

Red test first: each behaviour change in this release has its failing test
named in its commit message or in the sections below. One exception is
recorded: the bounded recursive statement (cost property) has no behavioural
red; its correctness test covers it.

## Independent review

Independent reviews, 2026-12-23, each by a fresh Opus agent that did not write the code:

- The combined booking review (cloud, plugin, infra): no blocker. Plugin
  notes left open: the online slot rules reuse the staff channel's rules, and
  the lead time is clamped to 20160 minutes.
- The cancel from the till: no blocker; findings and resolution in the next
  section.
- Feature off (ADR-0270 section 5): one blocker on the cloud side (fixed
  there); plugin finding: recovery after a withdrawal the plugin did not cause
  took up to six hours, fixed in `90042d7`.
- Re-review of those fixes: no blocker; the plugin change was checked for
  loops and floods and found safe.
- Legal (ADR-0270 gate G2): approved with text changes, see above.

Found in the real-till proof and fixed before this record: the calendar panel
did not say a visit was booked online (`e978213`); the navigation used the
wrong manager check (`c9fd33f`).

## Review of the cancel from the till (ut-docs#8692)

From the developer, 2026-12-23 (format only edited).

No blocker. Findings and resolution:

1. At the 500 cap the list dropped the wrong end; it now keeps upcoming
   visits soonest first, then past ones most recent first.
2. The recursive statement started from every online booking ever stored; it
   now starts from the cancelled or no-show rows of the window and walks
   back along a move's chain, so its cost is bounded by the window;
   moved-then-cancelled stays correct (store test on memdb and SQLite,
   real-host run through the plugin DB guard).
3. Against a cloud that does not know `released` every upload was refused
   for as long as a cancelled visit stayed in the window (by visit start,
   48 h ago to the end of the horizon); the plugin now reads `last_refusal`
   and, when the last put carried the list and was refused as
   `invalid_request`, puts a plain feed and holds the list back 6 h before
   one retry.

Accepted notes: other replicas offer the freed time within the 15 s
availability cache; a no-show shows as cancelled in the cloud; no
concurrency test against `ApplyResult` (safe by the status guard, read from
code).

Feature off (ADR-0270 section 5, ut-docs#8637): while the setting is off the
plugin forgets the content hash of its last put, so the first trigger after
switching on again puts the feed; a feed the cloud refused is put again
after one hour, not six.

## Cancel from the till and feature off: review findings and resolution (2026-12-23)

Cancel from the till (ut-docs#8692). No blocker. Findings and resolution:

1. At the 500 cap the released list dropped the wrong end. It now keeps
   upcoming visits, soonest first, then past ones, most recent first.
2. The recursive statement started from every online booking ever stored.
   It now starts from the cancelled or no-show rows of the window and walks
   back along a move's chain, so its cost is bounded by the window;
   moved-then-cancelled stays correct (store test on memdb and SQLite, with
   30 rows of history; real-host run through the plugin DB guard). A cost
   property has no behavioural red test.
3. Against a cloud that does not know `released`, every upload was refused
   for as long as a cancelled visit stayed in the window (by visit start, 48
   hours ago to the end of the horizon, so weeks). The plugin now reads
   `last_refusal` with `cloud_records_status`: when the last put carried the
   list and was refused as `invalid_request`, it puts a plain feed on the
   next trigger and holds the list back six hours before one more try.

Feature off (ADR-0270 section 5, ut-docs#8637). The cloud deletes the stored
feed when online booking is turned off (at once on the till's DELETE; by its
own sweep when its switch or the plan is off), so "unchanged since my last
put" no longer means "the cloud has it". Findings and resolution:

4. Switching the setting off and on again left the page closed until the
   six-hour freshness. While the setting is off the plugin now forgets the
   content hash of its last put; the first trigger after switching on puts.
5. A feed the cloud refused (its switch or the plan off) was retried only
   after six hours. It is now put again one hour after the refused put.
6. A withdrawal the plugin did not cause (the permission revoked and granted
   again, the plugin disabled and enabled) was not noticed, because the
   plugin's own setting stayed on. An unchanged feed now asks whether core
   still holds it (`cloud_records_status`, one host call per trigger); a
   readable state with no row for the feed puts it again on that trigger.
   It cannot loop or flood: one put per trigger at most, a put core refuses
   to queue records nothing, and an unreadable state is not "withdrawn".
   Tests: `TestSwitchedOffAndOnAgainPutsTheFeedAtOnce`,
   `TestARefusedFeedIsPutAgainWithinTheHour`,
   `TestAWithdrawnFeedIsPutAgainOnTheNextTrigger`; real-host steps 4c, 4d.

Accepted notes:

- Other cloud replicas offer a freed time, or stop offering a closed page's
  times, within the 15 second availability cache.
- A shop that switches online booking off, or whose plan lapsed, sends no
  more uploads, so a cancel made on the till after that does not reach the
  cloud; the page is closed then, and the booking keeps its own retention.
- A no-show shows as cancelled in the cloud.
- There is no concurrency test against the cloud's `ApplyResult`; it is safe
  by its status guard, read from the code.
- When the cloud's switch or the plan was off for more than about two hours
  the cloud's copy is gone; the page opens again when the next put is
  accepted, at most about 1 hour 15 minutes after the feature is back (the
  hourly retry of a refused feed), sooner on any diary change.
- Rolling deploy of the cloud: an upload answered by a replica still on the
  older build does not reopen a closed page; the next put that reaches a new
  replica does.
- A request that timed out on the till and arrives late (an upload after a
  delete, or the reverse) can leave the page wrongly open or closed until
  the next put or delete; core is told to drop its queued upload first and
  never to upload while a delete is pending.
- The help text of "Take bookings online" still describes the older rule (3
  days, 90 days); its wording is with the legal review, not changed here.

