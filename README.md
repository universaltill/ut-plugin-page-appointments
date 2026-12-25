# ut-plugin-page-appointments

A `page`-type plugin (ADR-0009 naming: `ut-plugin-{type}-{name}`) for Universal Till:
an own appointment calendar for service shops (ADR-0221).

Status: wired to the till's plugin-owned database (ABI 2, `db:own`; ut-docs#7208).
A Day / Week / Month calendar drawn by the till's own calendar components
(0.8.0, needs a till with `toolbar` / `time_grid` / `month_grid`: tap a free
time to book it, tap a booking to open it beside the grid; drag its bottom edge or use the
Length stepper to change one booking's length), the walk-ins and waiting list page,
each person's own calendar for their linked till sign-in (manager links it; needs `view:users`),
walk-in queue, check-in, start service and take to the sale (completed by the paid sale), name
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
- Take to the sale (ut-docs#7115, setting `checkout_handoff`, on by default
  since 2026-12-16, manager toggle on the Settings page). The sell-screen
  Appointments button opens the overlay-only page `appointments.till`
  (`config.overlay_only`, ut-docs#7487: no menu tile): one row per visit with
  what it is booked for (services, length, price, who, state). A tap opens the
  visit: Start service (booked -> checked in -> in service, who and when on
  the events), then Add to basket, one button per service (core
  `suggestions`, `add_to_basket` with ref `appt:<id>:<i>`, priced from the
  catalogue by the till; core never adds the same ref twice while it is in
  the basket and draws it as "In basket"). A booked price that differs from
  today's catalogue price is said before paying. Go to sale on the calendar
  (action `paygo_<token>`) does the same from a booking and lands on the sell
  screen with the popup open on that visit. The plugin hook `sale.completed`
  completes the visit once every service line (matched by `ref` and
  `ref_plugin` = this plugin) is in a paid sale; redelivery changes nothing; a
  voided sale is never sent and a return completes nothing. Main till only.
  The old "pick the receipt" page is gone (owner 2026-12-16); there is no
  manual completion screen any more (see the open card in the notes).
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
- Online booking (0.6.0, ut-docs#8637, ADR-0267, ADR-0270; main till only,
  needs till v0.46.0 or later). Off by default: a manager turns on "Take
  bookings online" in this plugin's settings on the till (the manifest
  setting `online_booking_enabled`; core's upload gate reads the same
  switch, with the plan). While it is on, the plugin hands core one
  snapshot, `availability` (`src/feed`, `cloud_snapshot_put`; the plugin has
  no network): the people who serve (id, calendar name, kind), their weekly
  hours, the services (name, price, lengths, who does them), the online
  policy and every interval a person cannot be booked (bookings with their
  buffers, time off, locked protected times, a rota's off weeks). It carries
  no name of a person who booked, no id of the till's own, no reason for
  time off. It is put after every change and on the 15-minute tick, only
  when its content changed or six hours passed.
  Switching it off puts no more snapshots, and core then asks the cloud to
  delete the stored one (ADR-0270 section 5; contract B2): while the main
  till is online the page closes and the cloud's copy is emptied at once.
  An offline till sends the delete when it is online again; until then the
  older limits hold (the page closes when the copy is 72 hours old, the row
  goes after 90 days). Bookings already made are not deleted; one made
  before the page closed is still applied and answered here; a cancel made
  while it is off reaches the cloud only once it is on again. The page link
  survives an off/on cycle. The setting's help says so (legal review
  2026-12-23, record `docs/code-reviews/2026-12-23-online-booking-0.6.0.md`).
  Cancel from the till (ut-docs#8692): when staff cancel a visit that was
  booked online (cancelled by the shop or by the client) or mark it a
  no-show, the next snapshot, put by that same action, lists the cloud's own
  booking id in `released` (`store.ReleasedOnline`), and the cloud cancels
  its booking and offers the time on the page again. Only ids the cloud
  itself sent are listed (32 lowercase hex), at most 500, for visits that
  start between two days ago and the end of the horizon: upcoming visits
  first, soonest first, then past ones, most recent first, so a full list
  never drops a time the page can still sell. The statement starts from the
  cancelled rows of that window and walks back along a move's chain, so its
  cost does not grow with the shop's history. A desk booking is never listed, and a moved visit is listed only if the row
  it became is cancelled. The field is absent while nothing is released.
  A listed visit that staff had moved is also in `released_moved` with the
  time it stood at (`{"id","start"}`): the cloud knows only the booked time,
  and its message to the client must name the right one. Both lists are held
  back together.
  The list is part of the content hash, so the put is not held back as
  unchanged. A cloud that does not know the field yet refuses the whole
  snapshot (`invalid_request`) and the till never resends a refused
  revision: the plugin reads that with `cloud_records_status`, and when the
  last put carried the list and was refused that way it puts a plain feed
  on the next trigger (at the latest the 15-minute tick) and holds the list
  back for six hours before one more try (`releasedHeldBack`), so the
  availability keeps arriving and only the cancel is late.
- **Feature off and on again (ADR-0270 section 5).** When online booking is
  switched off on the till, core tells the cloud to delete the stored feed
  at once and the page closes; the cloud does the same within the hour when
  its own switch or the plan is off. So while the setting is off the plugin
  forgets the content hash of its last put: the first trigger after
  switching on again puts the feed even when nothing changed. And a feed
  the cloud refused is put again one hour later (`refusedRetry`), not after
  the six-hour freshness: the plugin reads the refusal with
  `cloud_records_status`, at most once per tick after that hour. A feed
  withdrawn behind the plugin's back (the permission revoked and granted
  again, the plugin disabled and enabled: core dropped the queued snapshot
  while the setting stayed on) is found the same way: an unchanged feed
  asks whether core still holds it (`CloudHeld`, one host call per
  trigger), and when the state is readable and has no row for the feed it
  is put again on that trigger. One put per trigger at most; an unreadable
  state is not "withdrawn". The page link is the same after an off/on
  cycle. The cloud's cancel is final: when a manager corrects a no-show
  the id leaves the list, the cloud keeps its booking cancelled, and the
  till's busy time covers the visit, so the page does not offer the time.
  The till has no delete of a visit. Because these ids link to a client in
  the cloud's hands, the manifest declares the snapshot
  `personal: [staff, client_ref]` (ADR-0267 section 4, ADR-0270 section 1). A booking made on the public page arrives as
  the event `<plugin id>.booking.created` (`src/online`): a request is
  booked and confirmed automatically when the time is still free by the
  till's own rules (no staff Accept; staff cancel it on the calendar like
  any booking; owner decision 2026-12-23), else
  answered `declined` (`slot_taken`, `unknown_service`, `expired`); a
  booking the cloud already confirmed (mode "Confirm at once") is always
  stored, and flagged with the bookings it overlaps. The visit is written
  like a desk booking (same tables, moves, sale handoff, replicas); its
  origin is kept in `online_bookings` (migration 0009), keyed by the cloud's
  booking id, so a redelivered event gets the same answer and writes
  nothing. Only a first name reaches the till, never a phone or an email.
  The booking's panel says "Booked online". The event
  `<plugin id>.online.page` brings the shop's page link, shown as text on
  the Settings page with the lead time and horizon fields. The event
  `<plugin id>.availability.wanted` makes the plugin put the snapshot at
  once: the cloud deleted its copy while its own switch or the plan was off
  and is on again (ut-docs#8705). A client's own changes (ut-docs#8351, `src/online/change.go`; the cloud's part is
  behind a switch that is off): `<plugin id>.booking.cancelled` cancels the
  visit, also one staff moved, unless it has begun (`visit_started`);
  `<plugin id>.booking.move` moves it when the new time is free by the same
  rules as a new online booking, else answers `declined` (`slot_taken`,
  `changed_by_shop`, `visit_started`, `expired`, `unknown_booking`) and
  changes nothing. The answer is kept in `online_bookings` under the change's
  own id. `<plugin id>.booking.move_undone` (0.7.0) puts a visit this till
  moved back to its old time when the cloud could not keep the move (the
  till's yes arrived after the move ran out and the new time had been
  confirmed to someone else); it is stored even beside another visit, with an
  override event, as a booking the cloud confirmed is; the visit the cloud
  confirmed at the new time then gets an override event naming no visit (the
  overlap ended). It is not put back once the visit began, staff changed it
  or the old time has begun (`visit_started`, `changed_by_shop`, `expired`);
  that answer carries `holds` (where the visit is; `ends_at` is the end
  without the cleanup time) so the cloud can show the client that time. A visit sharing its time with another shows the
  override's reason in the calendar panel ("Two visits at this time: …"). The cloud gives the
  client's link only to a till that reports 0.7.0 or later. The Settings page has the cut-off (until when a person who booked
  may do so); it is in the feed (`policy.self_cutoff_min`) only once a
  manager changed it and the cloud said it takes the field. The clinic pack
  marks the feed `policy.special_category`, also only for a cloud that takes
  it: the cloud lists the optional fields it decodes in `online.page`
  (`accepts`), because an older cloud refuses the whole upload with a field it
  does not know. The cut-off is shown on the Settings page only where the cloud
  takes it, and a refused upload is shown there. Not built yet: deposits, a notice to staff for a double
  booking, the held appointment rows (feed H).
- `engine.PublicAvailability` (free starts per service and day, vectors in
  `src/engine/testdata/public_availability_v1.json`) is kept for the shared
  engine module of ADR-0267 section 2; the feed above does not use it.
- `src/contract`: the appointment-v2 wire shapes, v1/v2 negotiation and
  downgrade, neutral kinds, extension fields (health-level fields refused).
- Not yet: provider calendars, deposits, reminders, phone requests from a
  replica (#7121).
