# ut-plugin-page-appointments

A `page`-type plugin (ADR-0009 naming: `ut-plugin-{type}-{name}`) for Universal Till:
an own appointment calendar for service shops (ADR-0221).

Status: wired to the till's plugin-owned database (ABI 2, `db:own`; ut-docs#7208).
Day calendar, walk-in queue, check-in, completion with a paid receipt, name
erasure and the staff, services, hours and settings pages run inside the
till. Bookings live in `plugin-data/<id>/plugin.db`; migrations ship in the
artifact (`db/migrations`) and the till applies them at install. Nothing is
published until ADR-0221 is accepted and the owner enables publishing.

- `scripts/verify.sh`: the full local gate (also what CI runs).
- `scripts/realhost.sh /path/to/universal-till`: runs the packaged artifact
  against the real till host (manifest validator, install migrations, wasm
  guest, backup and restore, `keep_years` retention).
- Replicas (ut-docs#7207): the main till publishes a read-only `calendar`
  snapshot (`snapshot_set`, on every change and on the 15-minute tick); a
  replica till shows it as a read-only day calendar and writes nothing. The
  manifest declares `records:sync` and `records_forward.snapshots`.
- Retention purge: the schedule tick blanks expired names; opening the
  calendar only clears yesterday's walk-in queue (#7268).
- Checkout handoff (ut-docs#7115, dark: setting `checkout_handoff`, default
  off, manager toggle on the Settings page). When on, the sell-screen
  Appointments button opens the overlay view `appointments.till`, which lists
  a "Take to till" button per service of each checked-in visit (core
  `suggestions`, `add_to_basket` with ref `appt:<id>:<i>`, priced from the
  catalogue by the till). The plugin hook `sale.completed` completes the visit
  once every service line (matched by `ref` and `ref_plugin` = this plugin) is
  in a paid sale; redelivery changes nothing. Main till only: on a replica,
  and whenever the event is lost, complete a visit by choosing its receipt.
  `appointments.today` (the nav page) never offers the buttons, because core
  refuses suggestions outside the overlay. Only a sale of type `sale` counts:
  a return, or a type this plugin does not know, completes nothing.
- NOT dark, whatever the switch says: the manifest page entry `till` (needed
  so the button can open the view) is also a menu tile, "Appointments at the
  till". With the switch off it shows the same content as "Appointments
  today". With the switch on, core refuses that page whenever it holds a
  "Take to till" button. So: do not turn `checkout_handoff` on for any shop
  and do not publish this version until core has an overlay-only page entry
  (ut-docs#7487). The hook also means the till starts this plugin on every
  completed sale, switch on or off (it returns at once when off).
- Queue board (ut-docs#8344, route A): staff call walk-ins from the queue
  panel ("Call next", "Call N", "Call N again", "Skip N"); ticket numbers come
  from a daily counter and never repeat within a business day. The read-only
  page `appointments.board` (menu "Queue board", `/plugin/appointments/board`)
  is for a screen customers see, for example a window on the till's second
  monitor or HDMI TV: now calling (ticket, initial and the practitioner or
  place), the next five with an estimated wait, and when it was drawn. It
  shows a ticket number plus, per the Settings page, nothing, a first initial
  (default) or a first name: never a surname, phone or service. Calls are
  stored without names (migration 0004) and purged with the queue each day.
  It refreshes when someone presses Refresh. Settings "Redraw the queue
  board every N seconds" (`board_refresh_s`, 0 = off, 3 to 60) adds a timed
  `refresh` to the board document; leave it at 0 until the till release that
  supports timed refresh is out (an older till refuses a document carrying
  it). The cloud screen link
  (route B) is a later slice; `src/board` already builds its bounded
  (<= 8 KiB) snapshot.
- Label packs (ut-docs#8354): the shop picks the words its screens use
  (General, Salon, Barber, Clinic) on the Settings page; the default is
  General. A pack changes words only, never data; the engine and store hold
  no vertical words (guard test in `src/labels`). Every till calendar screen
  (day view, booking page, New booking, queue, waiting list, till overlay,
  board) draws who serves, who is served, the service and the arrival states
  from the pack; a guard test keeps "Staff" / "Client" out of the calendar's
  own text. The setup pages name a person who serves in the pack's words
  too (Barber, Stylist, Practitioner), and the replica page uses the main
  till's pack, carried in its snapshot (`pack`).
- Engine v2 (ut-docs#8341, #8342; `src/engine`, stored by migration 0005): service
  segments (active / processing / buffer; the catalogue item duration #8298
  as the default), several resources per visit (practitioner, room, chair,
  equipment) with `room_busy`-style reasons, breaks and rotating weeks,
  appointment types, protected blocks (locked until 24 h before), online
  rules, the waitlist offer flow, and `Merge`, the idempotent, order-free
  apply of a batch (property and fuzz tests: own bookings never overlap).
  Shared vectors: `src/engine/testdata/vectors_v2.json` (`-update` to
  regenerate). The day view shows processing gaps, lists a visit under every
  resource it holds, cuts breaks out of the hours line and marks protected
  times. Migration 0005 stores holds, segments, the wider resource kinds,
  appointment types, protected times, the waiting list and extension-field
  declarations in place (0.4/0.5 rows read back unchanged). The booking form
  searches with `VisitAvailability`: a time option names the room and the
  processing gap ("09:00 · Room 1 · gap 09:30-10:00"), the person serving can
  be booked again inside a gap, and a protected time needs its type or a
  recorded reason. A service with no waiting time and no extra need books
  exactly as in 0.4.
- Waiting list (ut-docs#8342; page `appointments.waitlist`, "Waiting list"):
  staff add a first name, a service, a day window and optionally who; a
  cancel offers the freed time to the first person who fits, staff call them
  and press Accept and book or Declined; an unanswered offer expires after
  `offer_ttl_min` (default 15) and moves on when the page is next opened. Only
  one accept per freed time can win. The till sends no messages.
- Setup (page `appointments.types`, "Types and protected times"): appointment
  types with their own length, and protected times per person. Resource kinds
  now include practitioner, room, equipment and other; a service can have a
  waiting step, a last part and "Also needs" a room, chair or equipment.
  A service that needs a place must also need a person (refused on save;
  an older stored one is flagged on the Services page). The Hours page sets
  breaks and rotating weeks (week 1, week 2...).
- Who serves (hand test 2026-12-16): only people (practitioner, 0.4 staff)
  appear in the Staff pickers and serve walk-ins; a chair is a place, like a
  room. A shop with no person at all keeps its chairs as who (0.4 shops).
  Seating a walk-in for a service that needs a room holds a free room, or
  says it is taken. The board shows "from 09:00" for a wait over an hour.
- Hand test round 3: the queue estimate places an engine-v2 walk-in as a
  whole visit (`engine.EstimateVisit`), so it waits for the room ("11:00 Ana
  · Room 1"), and a time on another day names the day ("from Thu 09:00").
  Seating a walk-in into a kept (protected) time asks for a recorded reason,
  as a booking does. Migration 0006 refuses the place-only service shape in
  the database too (rows stored before it are left as they are and flagged).
- Online booking readiness: `engine.PublicAvailability` builds the read-only
  free/busy snapshot the cloud booking host will need (free starts per
  service and day for the online channel, merged busy time per resource, no
  names, no ids, no reasons; deterministic JSON). Shared vectors:
  `src/engine/testdata/public_availability_v1.json`. Nothing sends it yet.
- `src/contract`: the appointment-v2 wire shapes, v1/v2 negotiation and
  downgrade, neutral kinds, extension fields (health-level fields refused).
- Not yet: provider calendars, deposits, reminders, phone requests from a
  replica (#7121), `min_pos_version` (set at release to the first stable till
  with ut-docs#7206 and universal-till#2811).
