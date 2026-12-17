package calendar

import (
	"errors"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// ViewWaitlist is the waiting list / short-notice list (ut-docs#8342).
const ViewWaitlist = "appointments.waitlist"

// Waitlister is implemented by a Store that keeps the waiting list and its
// offers (adapter.Store on migration 0005). The till holds a first name and
// an opaque person reference only, never contact (ADR-0221 section 7):
// staff call the person; sending an offer message is the cloud's job, later.
type Waitlister interface {
	// Waitlist lists the entries whose window has not ended at now.
	Waitlist(now time.Time) ([]engine.WaitEntry, error)
	AddWait(engine.WaitEntry) (engine.WaitEntry, error)
	RemoveWait(id string) error
	// CloseWait marks an entry done (its person was booked).
	CloseWait(id string) error
	Offers() ([]engine.Offer, error)
	// SaveOffers writes the engine's answer against what was read; a second
	// open or accepted offer for one freed time is refused.
	SaveOffers(before, after []engine.Offer) error
	// Freed lists the current cancelled bookings starting in [from, to).
	Freed(from, to time.Time) ([]Booking, error)
	OfferTTLMin() (int, error)
}

const (
	waitHorizon   = 14 * 24 * time.Hour // freed times looked at ahead
	maxWaitRows   = 10                  // rows with buttons (component budget)
	maxOpenOffers = 10
)

func (e *env) waitlister() (Waitlister, bool) {
	w, ok := e.deps.Store.(Waitlister)
	return w, ok
}

// freedSlot is what a cancelled booking freed.
func freedSlot(b Booking) engine.FreedSlot {
	fs := engine.FreedSlot{ID: b.ID, Start: b.Start, End: b.End}
	seen := map[string]bool{}
	for _, h := range engine.HoldsOf(b.Appointment) {
		if !seen[h.ResourceID] {
			seen[h.ResourceID] = true
			fs.ResourceIDs = append(fs.ResourceIDs, h.ResourceID)
		}
	}
	return fs
}

// stillFree reports whether no current holding booking took any of the
// freed time since the cancel.
func (e *env) stillFree(b Booking) (bool, error) {
	bs, err := e.deps.Store.Bookings(b.Start, b.End.Add(time.Duration(b.BufferMin)*time.Minute))
	if err != nil {
		return false, err
	}
	for _, x := range bs {
		if x.ID != b.ID && x.State.Holds() && engine.Overlap(x.Appointment, b.Appointment) {
			return false, nil
		}
	}
	return true, nil
}

// advanceWaitlist moves every freed time's offers on at now
// (engine.AdvanceWaitlist): expired offers close, and a time with no open or
// accepted offer goes to the next person who fits. A refusal by the store
// (another event wrote first) is left for the next look.
// offeredTo is the first name of the person holding the open offer of the
// freed time slotID, if any (shown right after the cancel that freed it).
func (e *env) offeredTo(slotID string) (string, bool) {
	w, ok := e.waitlister()
	if !ok {
		return "", false
	}
	offers, err := w.Offers()
	if err != nil {
		return "", false
	}
	entries, err := w.Waitlist(e.now)
	if err != nil {
		return "", false
	}
	for _, o := range offers {
		if o.SlotID != slotID || o.State != engine.OfferOpen {
			continue
		}
		for _, x := range entries {
			if x.ID == o.EntryID {
				if x.FirstName == "" {
					return e.wordS(labels.Walkin), true
				}
				return x.FirstName, true
			}
		}
	}
	return "", false
}

func (e *env) advanceWaitlist() error {
	w, ok := e.waitlister()
	if !ok {
		return nil
	}
	entries, err := w.Waitlist(e.now)
	if err != nil {
		return err
	}
	before, err := w.Offers()
	if err != nil {
		return err
	}
	live := false // anything to move on at all (a cancel with nobody waiting costs two reads)
	for _, x := range entries {
		live = live || x.Active
	}
	for _, o := range before {
		live = live || o.State == engine.OfferOpen || o.State == engine.OfferAccepted
	}
	if !live {
		return nil
	}
	freed, err := w.Freed(e.now, e.now.Add(waitHorizon))
	if err != nil {
		return err
	}
	accepted := map[string]bool{}
	for _, o := range before {
		if o.State == engine.OfferAccepted {
			accepted[o.SlotID] = true
		}
	}
	ttl, err := w.OfferTTLMin()
	if err != nil {
		return err
	}
	after := append([]engine.Offer(nil), before...)
	for _, b := range freed {
		if !accepted[b.ID] && len(engine.MatchingEntries(freedSlot(b), entries)) == 0 {
			continue // nobody fits: no need to look whether it is still free
		}
		free, err := e.stillFree(b)
		if err != nil {
			return err
		}
		if !free {
			continue
		}
		// An accept that never became a booking (a crash between the two
		// writes, or a booking refused after it) would block the time for
		// good: once its offer time is over and the time is still free,
		// it is released.
		for i := range after {
			if after[i].SlotID == b.ID && after[i].State == engine.OfferAccepted && !e.now.Before(after[i].ExpiresAt) {
				after[i].State = engine.OfferExpired
			}
		}
		after, _ = engine.AdvanceWaitlist(freedSlot(b), entries, after, e.now, ttl, e.deps.IDs)
	}
	// Expire every open offer past its time (also of times no longer
	// looked at: started, or outside the window).
	for i := range after {
		if after[i].State == engine.OfferOpen && !e.now.Before(after[i].ExpiresAt) {
			after[i].State = engine.OfferExpired
		}
	}
	err = w.SaveOffers(before, after)
	if errors.Is(err, engine.ErrSlotTaken) || errors.Is(err, ErrGone) {
		return nil // another event wrote first; the next look moves on
	}
	return err
}

func (e *env) waitlistDocument(lead ...Component) (*Document, error) {
	doc := &Document{Version: 1, Title: Key("appt.cal.wl_title")}
	doc.Components = append(doc.Components, lead...)
	// the walk-in queue first: who is here now (was on the Day list)
	q, err := e.queuePanel()
	if err != nil {
		return nil, err
	}
	doc.Components = append(doc.Components, q...)
	w, ok := e.waitlister()
	if !ok {
		return doc, nil
	}
	doc.Components = append(doc.Components, heading(Key("appt.cal.wl_later")))
	if err := e.advanceWaitlist(); err != nil {
		return nil, err
	}
	entries, err := w.Waitlist(e.now)
	if err != nil {
		return nil, err
	}
	offers, err := w.Offers()
	if err != nil {
		return nil, err
	}
	freed, err := w.Freed(e.now.Add(-24*time.Hour), e.now.Add(waitHorizon))
	if err != nil {
		return nil, err
	}
	byEntry := map[string]engine.WaitEntry{}
	for _, x := range entries {
		byEntry[x.ID] = x
	}
	bySlot := map[string]Booking{}
	for _, b := range freed {
		bySlot[b.ID] = b
	}
	doc.Components = append(doc.Components, heading(Key("appt.cal.wl_title")), para(Key("appt.cal.wl_help")))
	shown := 0
	offered := map[string]bool{}
	for _, o := range offers {
		if o.State != engine.OfferOpen {
			continue
		}
		offered[o.EntryID] = true
		ent, okE := byEntry[o.EntryID]
		b, okB := bySlot[o.SlotID]
		if !okE || !okB || shown >= maxOpenOffers || token(o.ID) == "" {
			continue
		}
		shown++
		doc.Components = append(doc.Components,
			notice("info", e.t.lit("appt.cal.wl_offer", ent.FirstName, e.dateLabel(e.date(b.Start))+" "+e.span(b), e.staffName(b.ResourceID), e.hm(o.ExpiresAt))),
			button("wlaccept_"+token(o.ID), Key("appt.cal.wl_accept"), "primary"),
			button("wldecline_"+token(o.ID), Key("appt.cal.wl_decline"), "secondary"))
	}
	if len(entries) == 0 {
		doc.Components = append(doc.Components, emptyState(Key("appt.cal.wl_empty"), Key("appt.cal.wl_empty_body")))
	} else {
		rows := make([][]any, 0, len(entries))
		for _, x := range entries {
			with := e.t.s("appt.cal.wl_anyone")
			if len(x.ResourceIDs) > 0 {
				names := make([]string, len(x.ResourceIDs))
				for i, id := range x.ResourceIDs {
					names[i] = e.staffName(id)
				}
				with = strings.Join(names, ", ")
			}
			status := "appt.cal.wl_waiting"
			switch {
			case !x.Active:
				status = "appt.cal.wl_booked"
			case offered[x.ID]:
				status = "appt.cal.wl_offered"
			}
			svc := ""
			if len(x.SKUs) > 0 {
				svc = e.serviceLabel(x.SKUs[0])
			}
			rows = append(rows, []any{float64(x.Seq), x.FirstName, svc,
				e.dateLabel(e.date(x.From)) + " " + e.ltr(e.hm(x.From)+"-"+e.hm(x.To)), with, e.t.s(status)})
		}
		doc.Components = append(doc.Components, table(
			[]Component{Key("appt.cal.wl_col_no"), e.word(labels.Person), e.word(labels.Service), Key("appt.cal.wl_col_window"), Key("appt.cal.wl_col_with"), Key("appt.cal.wl_col_status")},
			[]string{"number", "text", "text", "text", "text", "text"}, rows))
		for i, x := range entries {
			if i >= maxWaitRows {
				break
			}
			if tk := token(x.ID); tk != "" {
				doc.Components = append(doc.Components, button("wlremove_"+tk, Lit(e.t.s("appt.cal.wl_remove", x.FirstName)), "secondary"))
			}
		}
	}
	doc.Components = append(doc.Components, heading(Key("appt.cal.wl_add")), e.waitForm())
	return doc, nil
}

func (e *env) waitForm() Component {
	staffOpts := []Component{option(anyStaff, Key("appt.cal.wl_anyone"))}
	for _, s := range e.leadStaff() {
		staffOpts = append(staffOpts, option(s.ID, Lit(s.Name)))
	}
	svcOpts := e.activeServiceOptions()
	return form("wladd", Key("appt.cal.wl_add_submit"),
		field("first_name", Key("appt.cal.first_name_only"), "text", true, nil, nil),
		field("service", e.word(labels.Service), "select", true, nil, svcOpts),
		field("date", Key("appt.cal.date"), "select", true, isoDate(e.today()), e.dateOptions(e.today())),
		field("from", Key("appt.cal.wl_from"), "text", true, "09:00", nil),
		field("to", Key("appt.cal.wl_to"), "text", true, "17:00", nil),
		field("staff", e.word(labels.Practitioner), "select", false, anyStaff, staffOpts))
}

// waitAct runs a waiting-list action and answers the waiting-list page.
func (e *env) waitAct(a Ask) (*Document, error) {
	w, ok := e.waitlister()
	if !ok {
		return e.waitlistDocument()
	}
	name := a.Action
	switch {
	case name == "wl_show":
		return e.waitlistDocument()
	case name == "wladd":
		ent, err := e.waitEntry(a)
		if err != nil {
			if isUserError(err) {
				return e.waitlistDocument(e.errNotice(err))
			}
			return nil, err
		}
		if _, err := w.AddWait(ent); err != nil {
			if isUserError(err) {
				return e.waitlistDocument(e.errNotice(err))
			}
			return e.waitlistDocument(e.errNotice(engine.ErrInvalid))
		}
		return e.waitlistDocument(notice("info", e.t.lit("appt.cal.wl_added", ent.FirstName)))
	case strings.HasPrefix(name, "wlremove_"):
		if err := w.RemoveWait(untoken(strings.TrimPrefix(name, "wlremove_"))); err != nil {
			return nil, err
		}
		return e.waitlistDocument(notice("info", Key("appt.cal.wl_removed")))
	case strings.HasPrefix(name, "wldecline_"):
		offers, err := w.Offers()
		if err != nil {
			return nil, err
		}
		after, err := engine.DeclineOffer(untoken(strings.TrimPrefix(name, "wldecline_")), offers)
		if err == nil {
			err = w.SaveOffers(offers, after)
		}
		if err != nil {
			return e.waitlistDocument(e.offerErr(err))
		}
		return e.waitlistDocument(notice("info", Key("appt.cal.wl_declined")))
	case strings.HasPrefix(name, "wlaccept_"):
		return e.waitAccept(w, untoken(strings.TrimPrefix(name, "wlaccept_")))
	}
	return e.waitlistDocument(e.errNotice(engine.ErrInvalid))
}

func (e *env) offerErr(err error) Component {
	switch {
	case errors.Is(err, engine.ErrSlotTaken), errors.Is(err, errSlotTaken):
		return e.errNotice(errSlotTaken)
	case errors.Is(err, engine.ErrOfferExpired), errors.Is(err, ErrGone):
		return e.errNotice(engine.ErrOfferExpired)
	}
	return e.errNotice(engine.ErrInvalid)
}

// waitEntry reads the add form: a first name (the booking rule), one active
// service, a window on one day in shop time at least the service long, and
// optionally the person to book with.
func (e *env) waitEntry(a Ask) (engine.WaitEntry, error) {
	name, err := CleanName(formStr(a.Form, "first_name"), false)
	if err != nil {
		return engine.WaitEntry{}, err
	}
	svc, ok := e.serviceBySKU(formStr(a.Form, "service"))
	if !ok || !svc.Active {
		return engine.WaitEntry{}, engine.ErrInactiveService
	}
	d, ok := parseISODate(formStr(a.Form, "date"))
	if !ok || before(d, e.today()) {
		return engine.WaitEntry{}, errDatePast
	}
	from, err := e.localTime(d, formStr(a.Form, "from"))
	if err != nil {
		return engine.WaitEntry{}, err
	}
	to, err := e.localTime(d, formStr(a.Form, "to"))
	if err != nil {
		return engine.WaitEntry{}, err
	}
	_, line := e.request(svc)
	if to.Sub(from) < time.Duration(line.DurationMin)*time.Minute {
		return engine.WaitEntry{}, errTimeInvalid
	}
	ent := engine.WaitEntry{FirstName: name, SKUs: []string{svc.SKU}, DurationMin: line.DurationMin, From: from, To: to}
	if sid := formStr(a.Form, "staff"); sid != "" && sid != anyStaff {
		found := false
		for _, s := range e.leadStaff() {
			found = found || s.ID == sid
		}
		if !found {
			return engine.WaitEntry{}, engine.ErrResourceNotEligible
		}
		ent.ResourceIDs = []string{sid}
	}
	return ent, nil
}

// waitAccept books an accepted offer. The accept is written first (the store
// lets one accepted offer per freed time exist, so a second accept loses
// there: "slot taken"), then the booking goes through the normal conflict
// check and guarded insert; if the time was taken meanwhile, the offer is
// closed as expired and the operator is told.
func (e *env) waitAccept(w Waitlister, id string) (*Document, error) {
	offers, err := w.Offers()
	if err != nil {
		return nil, err
	}
	var off *engine.Offer
	for i := range offers {
		if offers[i].ID == id {
			off = &offers[i]
		}
	}
	if off == nil {
		return e.waitlistDocument(e.errNotice(engine.ErrOfferExpired))
	}
	after, err := engine.AcceptOffer(id, offers, e.now)
	if err != nil {
		return e.waitlistDocument(e.offerErr(err))
	}
	entries, err := w.Waitlist(e.now.Add(-waitHorizon))
	if err != nil {
		return nil, err
	}
	var ent *engine.WaitEntry
	for i := range entries {
		if entries[i].ID == off.EntryID {
			ent = &entries[i]
		}
	}
	freed, err := w.Freed(e.now.Add(-24*time.Hour), e.now.Add(waitHorizon))
	if err != nil {
		return nil, err
	}
	var slot *Booking
	for i := range freed {
		if freed[i].ID == off.SlotID {
			slot = &freed[i]
		}
	}
	if ent == nil || slot == nil || len(ent.SKUs) == 0 || !ent.Active {
		return e.waitlistDocument(e.errNotice(engine.ErrOfferExpired))
	}
	// One person, one booking: the person's other open offers close with
	// this accept.
	for i := range after {
		if after[i].ID != id && after[i].EntryID == ent.ID && after[i].State == engine.OfferOpen {
			after[i].State = engine.OfferExpired
		}
	}
	if err := w.SaveOffers(offers, after); err != nil {
		return e.waitlistDocument(e.offerErr(err))
	}
	doc, booked, err := e.bookOffer(*ent, *slot)
	if err != nil || !booked {
		// give the accept back: the time is not bookable any more
		cur, rerr := w.Offers()
		if rerr == nil {
			back := append([]engine.Offer(nil), cur...)
			for i := range back {
				if back[i].ID == id && back[i].State == engine.OfferAccepted {
					back[i].State = engine.OfferExpired
				}
			}
			_ = w.SaveOffers(cur, back)
		}
		return doc, err
	}
	// The visit is booked: a failed close leaves the entry listed (staff
	// can remove it) but never reports the booking as failed.
	_ = w.CloseWait(ent.ID)
	return doc, nil
}

// bookOffer books the entry's service at the freed start with the freed
// time's lead resource (or the entry's preferred one among the freed
// resources), through the same search and checks as the booking form.
func (e *env) bookOffer(ent engine.WaitEntry, freed Booking) (*Document, bool, error) {
	svc, ok := e.serviceBySKU(ent.SKUs[0])
	if !ok || !svc.Active {
		d, err := e.waitlistDocument(e.errNotice(engine.ErrInactiveService))
		return d, false, err
	}
	staffID := freed.ResourceID
	if len(ent.ResourceIDs) > 0 {
		staffID = ""
		fs := freedSlot(freed)
		for _, want := range ent.ResourceIDs {
			for _, have := range fs.ResourceIDs {
				if want == have && staffID == "" {
					staffID = want
				}
			}
		}
	}
	st, ok := e.staffByID(staffID)
	if !ok || !st.Active || st.ProviderMastered {
		d, err := e.waitlistDocument(e.errNotice(errSlotTaken))
		return d, false, err
	}
	p := picked{staff: st, svc: svc, date: e.date(freed.Start), name: ent.FirstName}
	req, line := e.request(svc)
	slots, err := e.freeSlots(st.ID, req, p.date, "", "")
	if err != nil {
		return nil, false, err
	}
	var slot *engine.VisitSlot
	for i := range slots {
		if slots[i].Start.Equal(freed.Start) && slot == nil {
			slot = &slots[i]
		}
	}
	if slot == nil {
		d, err := e.waitlistDocument(e.errNotice(errSlotTaken))
		return d, false, err
	}
	cand := engine.Appointment{ID: e.deps.IDs(), OriginTillID: e.shop.OriginTill, Source: "own", ResourceID: st.ID,
		Start: slot.Start, End: slot.End, BufferMin: slot.BufferMin, State: engine.Booked, Lines: []engine.Line{line}, CreatedAt: e.now}
	if isV2(svc.Service) {
		cand.Holds = slot.Holds
	}
	around, err := e.deps.Store.Bookings(slot.Start.Add(-24*time.Hour), slot.Start.Add(48*time.Hour))
	if err != nil {
		return nil, false, err
	}
	res, err := engine.CheckConflict(cand, engineAppts(around), e.policy, nil, clockAt{e.now}, e.deps.IDs)
	if err != nil {
		if isUserError(err) {
			d, derr := e.waitlistDocument(e.errNotice(errSlotTaken))
			return d, false, derr
		}
		return nil, false, err
	}
	// A protected time is never booked from the waiting list: the person
	// has no type here, and a reason needs the booking form.
	rules, err := e.slotRules(p.date, "")
	if err != nil {
		return nil, false, err
	}
	if _, err := engine.CheckSlotRules(cand, rules, e.now, nil, clockAt{e.now}, e.deps.IDs); err != nil {
		lead := e.errNotice(err)
		if typ, ok := e.lockedType(rules, cand); ok {
			lead = notice("warn", e.t.lit("appt.cal.protected_need_reason", e.typeLabel(typ)))
		}
		d, derr := e.waitlistDocument(lead)
		return d, false, derr
	}
	ev := engine.Event{ID: e.deps.IDs(), AppointmentID: cand.ID, ActorUserID: e.op.ActorID(), At: e.now,
		Kind: engine.KindStateChange, ToState: cand.State}
	if err := e.deps.Store.Commit(Change{Insert: &Booking{Appointment: cand, FirstName: ent.FirstName}, Events: append(res.Events, ev)}); err != nil {
		if errors.Is(err, engine.ErrConflict) {
			d, derr := e.waitlistDocument(e.errNotice(errSlotTaken))
			return d, false, derr
		}
		return nil, false, err
	}
	d, err := e.waitlistDocument(notice("info", e.t.lit("appt.cal.booked", ent.FirstName, st.Name, e.hm(cand.Start))))
	return d, true, err
}

// walkinsDocument is where every walk-in queue action lands: the walk-ins
// and waiting list page.
func (e *env) walkinsDocument(lead ...Component) (*Document, error) {
	return e.waitlistDocument(lead...)
}
