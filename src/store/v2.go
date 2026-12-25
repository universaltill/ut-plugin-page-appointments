package store

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/universaltill/ut-plugin-page-appointments/src/contract"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
)

// Engine v2 storage (migration 0005, ut-docs#8341, #8342, #8354): holds and
// line segments of a visit, service segments and required kinds, resource
// breaks and rota, appointment types, protected blocks, online rules, the
// waitlist with its offers, and extension-field declarations. A 0.4/0.5 row
// has none of these and reads back exactly as before.

// Errors of the v2 storage (stable codes).
var (
	ErrOfferTaken = errors.New("slot_taken")
	// ErrTooMany: a bounded read hit its limit where a cut list would be
	// wrong (protected times: a missing block would make its time bookable).
	ErrTooMany = errors.New("too_many")
)

// ValidKind reports whether a resource kind may be stored: the 0.4 kinds
// staff and chair, and the neutral v2 kinds.
func ValidKind(k string) bool {
	switch k {
	case engine.ResourceStaff, engine.ResourceChair, engine.ResourcePractitioner, engine.ResourceRoom,
		engine.ResourceEquipment, contract.KindOther:
		return true
	}
	return false
}

var typeCodeRE = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,39}$`)

func validType(code string) error {
	if code == "" || typeCodeRE.Get().MatchString(code) {
		return nil
	}
	return ErrInvalidInput
}

// scope is the resource filter of a conflict read: the lead resource for a
// 0.4 row, every resource ("") for a row that holds several.
func scope(a engine.Appointment) string {
	if len(a.Holds) > 0 {
		return ""
	}
	return a.ResourceID
}

// validHolds checks what the database cannot: a known segment, a resource,
// a positive length, and every hold inside [start, end + buffer) (the
// guarded insert's window prefilter and listCurrent rely on it, review
// 2026-12-16 finding 5).
func validHolds(a engine.Appointment) error {
	limit := a.End.Add(time.Duration(a.BufferMin) * time.Minute)
	for _, h := range a.Holds {
		if h.Start.Before(a.Start) || h.End.After(limit) {
			return ErrInvalidInput
		}
		switch h.Segment {
		case engine.SegmentActive, engine.SegmentProcessing, engine.SegmentBuffer:
		default:
			return ErrInvalidInput
		}
		if h.ResourceID == "" || !h.End.After(h.Start) {
			return ErrInvalidInput
		}
	}
	return nil
}

func toHold(w row) engine.Hold {
	return engine.Hold{ResourceID: w.str("resource_id"), Kind: w.str("kind"), Segment: engine.SegmentKind(w.str("segment")),
		Start: time.Unix(w.i64("start_utc"), 0).UTC(), End: time.Unix(w.i64("end_utc"), 0).UTC()}
}

func (r *Repository) loadHolds(ctx context.Context, b *Booking) error {
	rows, err := query(ctx, r.db, SQLListHolds, b.ID)
	if err != nil {
		return err
	}
	b.Holds = nil
	for _, w := range rows {
		b.Holds = append(b.Holds, toHold(w))
	}
	return nil
}

func sameHolds(a, b []engine.Hold) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ResourceID != y.ResourceID || x.Kind != y.Kind || x.Segment != y.Segment || !x.Start.Equal(y.Start) || !x.End.Equal(y.End) {
			return false
		}
	}
	return true
}

func sameSegments(a, b []engine.Segment) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// encodeSegments is the JSON of a segment list, "" for none (a 0.4 line).
func encodeSegments(segs []engine.Segment) (string, error) {
	if len(segs) == 0 {
		return "", nil
	}
	for _, s := range segs {
		if s.Min <= 0 || (s.Kind != engine.SegmentActive && s.Kind != engine.SegmentProcessing && s.Kind != engine.SegmentBuffer) {
			return "", ErrInvalidInput
		}
	}
	b, err := json.Marshal(segs)
	return string(b), err
}

func decodeSegments(s string) ([]engine.Segment, error) {
	if s == "" {
		return nil, nil
	}
	var out []engine.Segment
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// encodeServiceTiming validates and encodes a service's own segments and
// required kinds ("" each for a 0.4 service).
func encodeServiceTiming(s engine.Service) (segs, reqs string, err error) {
	if len(s.Segments) > 0 {
		if _, err := engine.ServiceSegments(s); err != nil {
			return "", "", ErrInvalidInput
		}
		if segs, err = encodeSegments(s.Segments); err != nil {
			return "", "", err
		}
	}
	if len(s.Requires) > 0 {
		seen := map[string]bool{}
		for _, q := range s.Requires {
			k := q.Kind
			if k == engine.ResourceStaff {
				k = engine.ResourcePractitioner
			}
			if !ValidKind(k) || seen[k] || len(q.ResourceIDs) > 100 {
				return "", "", ErrInvalidInput
			}
			seen[k] = true
		}
		if !engine.LedByPerson(s) {
			return "", "", ErrServiceNoPerson
		}
		b, err := json.Marshal(s.Requires)
		if err != nil {
			return "", "", err
		}
		reqs = string(b)
	}
	return segs, reqs, nil
}

func decodeServiceTiming(segs, reqs string, s *engine.Service) error {
	var err error
	if s.Segments, err = decodeSegments(segs); err != nil {
		return err
	}
	if reqs != "" {
		if err := json.Unmarshal([]byte(reqs), &s.Requires); err != nil {
			return err
		}
		if len(s.Requires) == 0 {
			s.Requires = nil
		}
	}
	return nil
}

// ---- resource breaks and rota ----------------------------------------------

func validWindows(ws map[time.Weekday][]engine.Window) bool {
	for d, list := range ws {
		if d < time.Sunday || d > time.Saturday {
			return false
		}
		for i, w := range list {
			if w.StartMin < 0 || w.StartMin >= w.EndMin || w.EndMin > 1440 {
				return false
			}
			for _, o := range list[:i] {
				if w.StartMin < o.EndMin && o.StartMin < w.EndMin {
					return false
				}
			}
		}
	}
	return true
}

func decodeTiming(breaks, rota string, r *engine.Resource) error {
	if breaks != "" {
		if err := json.Unmarshal([]byte(breaks), &r.Breaks); err != nil {
			return err
		}
		if len(r.Breaks) == 0 {
			r.Breaks = nil
		}
	}
	if rota != "" {
		var ro engine.Rota
		if err := json.Unmarshal([]byte(rota), &ro); err != nil {
			return err
		}
		if len(ro.Weeks) > 0 {
			r.Rota = &ro
		}
	}
	return nil
}

// SetBreaks replaces a resource's breaks (one statement). Empty clears them.
func (r *Repository) SetBreaks(ctx context.Context, resourceID string, breaks map[time.Weekday][]engine.Window) error {
	if resourceID == "" || !validWindows(breaks) {
		return ErrInvalidInput
	}
	v := ""
	if len(breaks) > 0 {
		b, err := json.Marshal(breaks)
		if err != nil {
			return err
		}
		v = string(b)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n, err := r.db.Exec(ctx, SQLSetResourceBreaks, resourceID, v)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// SetRota replaces a resource's rotating weeks (nil clears it; the weekly
// hours apply again). At most 8 weeks.
func (r *Repository) SetRota(ctx context.Context, resourceID string, rota *engine.Rota) error {
	if resourceID == "" {
		return ErrInvalidInput
	}
	v := ""
	if rota != nil && len(rota.Weeks) > 0 {
		if len(rota.Weeks) > 8 || rota.Anchor.Y < 2000 || rota.Anchor.M < 1 || rota.Anchor.M > 12 || rota.Anchor.D < 1 || rota.Anchor.D > 31 {
			return ErrInvalidInput
		}
		for _, w := range rota.Weeks {
			if !validWindows(w) {
				return ErrInvalidInput
			}
		}
		b, err := json.Marshal(rota)
		if err != nil {
			return err
		}
		v = string(b)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n, err := r.db.Exec(ctx, SQLSetResourceRota, resourceID, v)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// MaxBlocksRead is SQLListBlocks' LIMIT.
const MaxBlocksRead = 500

// Now is the repository clock (the admin pages list from it).
func (r *Repository) Now() time.Time { return r.clock.Now() }

// ---- appointment types -----------------------------------------------------

// TypeRecord is an appointment type with its active flag.
type TypeRecord struct {
	engine.AppointmentType
	Active bool
}

// SaveType upserts an appointment type.
func (r *Repository) SaveType(ctx context.Context, t TypeRecord) error {
	t.Name = strings.TrimSpace(t.Name)
	if t.Code == "" || validType(t.Code) != nil || utf8.RuneCountInString(t.Name) > 60 || t.DurationMin < 0 || t.DurationMin > engine.MaxVisitMin {
		return ErrInvalidInput
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(ctx, SQLUpsertType, t.Code, t.Name, t.DurationMin, b2i(t.Online), b2i(t.Active))
	return err
}

// Types lists every appointment type, by code.
func (r *Repository) Types(ctx context.Context) ([]TypeRecord, error) {
	rows, err := query(ctx, r.db, SQLListTypes)
	if err != nil {
		return nil, err
	}
	out := make([]TypeRecord, len(rows))
	for i, w := range rows {
		out[i] = TypeRecord{AppointmentType: engine.AppointmentType{Code: w.str("code"), Name: w.str("name"),
			DurationMin: int(w.i64("duration_min")), Online: w.flag("online")}, Active: w.flag("active")}
	}
	return out, nil
}

// ---- protected blocks ------------------------------------------------------

// AddBlock stores a protected block and returns its id.
func (r *Repository) AddBlock(ctx context.Context, b engine.ProtectedBlock) (string, error) {
	if b.ResourceID == "" || b.Type == "" || validType(b.Type) != nil || !b.End.After(b.Start) ||
		b.End.Sub(b.Start) > 24*time.Hour || b.UnlockBeforeMin < 0 || b.UnlockBeforeMin > 43200 {
		return "", ErrInvalidInput
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if b.ID == "" {
		b.ID = r.ids()
	}
	_, err := r.db.Exec(ctx, SQLInsertBlock, b.ID, b.ResourceID, b.Type, b.Start.Unix(), b.End.Unix(), b.UnlockBeforeMin)
	return b.ID, err
}

// DeleteBlock removes a protected block.
func (r *Repository) DeleteBlock(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	n, err := r.db.Exec(ctx, SQLDeleteBlock, id)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// Blocks lists the protected blocks meeting [from, to), by start then id.
func (r *Repository) Blocks(ctx context.Context, from, to time.Time) ([]engine.ProtectedBlock, error) {
	rows, err := query(ctx, r.db, SQLListBlocks, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	if len(rows) >= MaxBlocksRead {
		return nil, ErrTooMany // fail closed, never a silently cut list
	}
	out := make([]engine.ProtectedBlock, len(rows))
	for i, w := range rows {
		out[i] = engine.ProtectedBlock{ID: w.str("id"), ResourceID: w.str("resource_id"), Type: w.str("type"),
			Start: time.Unix(w.i64("start_utc"), 0).UTC(), End: time.Unix(w.i64("end_utc"), 0).UTC(),
			UnlockBeforeMin: int(w.i64("unlock_before_min"))}
	}
	return out, nil
}

// ---- waitlist ------------------------------------------------------------------

// AddWait stores a waitlist entry. The first name follows the booking rule
// (40 characters, no digit or @); PersonRef is opaque (no contact).
// Seq is assigned (one after the highest); the id is generated when empty.
func (r *Repository) AddWait(ctx context.Context, w engine.WaitEntry) (engine.WaitEntry, error) {
	name, err := ValidateFirstName(w.FirstName)
	if err != nil {
		return w, err
	}
	w.FirstName = name
	if name == "" || w.DurationMin <= 0 || w.DurationMin > engine.MaxVisitMin || !w.To.After(w.From) ||
		len(w.PersonRef) > 64 || len(w.SKUs) > 10 || len(w.ResourceIDs) > 50 {
		return w, ErrInvalidInput
	}
	skus, _ := json.Marshal(nonNil(w.SKUs))
	rids, _ := json.Marshal(nonNil(w.ResourceIDs))
	r.mu.Lock()
	defer r.mu.Unlock()
	if w.ID == "" {
		w.ID = r.ids()
	}
	w.CreatedAt = r.clock.Now().UTC().Truncate(time.Second)
	w.Active = true
	w.From, w.To = w.From.UTC(), w.To.UTC()
	if _, err := r.db.Exec(ctx, SQLInsertWait, w.ID, w.FirstName, w.PersonRef, string(skus), w.DurationMin, string(rids),
		w.From.Unix(), w.To.Unix(), w.CreatedAt.Unix()); err != nil {
		return w, err
	}
	rows, err := query(ctx, r.db, SQLWaitSeq, w.ID)
	if err != nil || len(rows) == 0 {
		return w, errors.Join(ErrNotFound, err)
	}
	w.Seq = rows[0].i64("seq")
	return w, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Waitlist lists the entries whose window has not ended at now (active or
// done), in offer order.
func (r *Repository) Waitlist(ctx context.Context, now time.Time) ([]engine.WaitEntry, error) {
	rows, err := query(ctx, r.db, SQLListWait, now.Unix())
	if err != nil {
		return nil, err
	}
	out := make([]engine.WaitEntry, len(rows))
	for i, w := range rows {
		e := engine.WaitEntry{ID: w.str("id"), Seq: w.i64("seq"), FirstName: w.str("first_name"), PersonRef: w.str("person_ref"),
			DurationMin: int(w.i64("duration_min")), From: time.Unix(w.i64("from_utc"), 0).UTC(), To: time.Unix(w.i64("to_utc"), 0).UTC(),
			Active: w.flag("active"), CreatedAt: time.Unix(w.i64("created_at"), 0).UTC()}
		_ = json.Unmarshal([]byte(w.str("skus")), &e.SKUs)
		_ = json.Unmarshal([]byte(w.str("resource_ids")), &e.ResourceIDs)
		if len(e.SKUs) == 0 {
			e.SKUs = nil
		}
		if len(e.ResourceIDs) == 0 {
			e.ResourceIDs = nil
		}
		out[i] = e
	}
	return out, nil
}

// RemoveWait deletes an entry (staff remove it, or the person is booked).
func (r *Repository) RemoveWait(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.db.Exec(ctx, SQLDeleteWait, id); err != nil {
		return err
	}
	_, err := r.db.Exec(ctx, SQLPurgeOffers)
	return err
}

// Offers lists every stored offer, oldest first.
func (r *Repository) Offers(ctx context.Context) ([]engine.Offer, error) {
	rows, err := query(ctx, r.db, SQLListOffers)
	if err != nil {
		return nil, err
	}
	out := make([]engine.Offer, len(rows))
	for i, w := range rows {
		out[i] = engine.Offer{ID: w.str("id"), EntryID: w.str("entry_id"), SlotID: w.str("slot_id"),
			At: time.Unix(w.i64("at_utc"), 0).UTC(), ExpiresAt: time.Unix(w.i64("expires_utc"), 0).UTC(), State: engine.OfferState(w.str("state"))}
	}
	return out, nil
}

// SaveOffers writes what engine.AdvanceWaitlist / AcceptOffer / DeclineOffer
// returned against what was read (before): new offers are inserted, changed
// states are moved with a guard on the state read. A second open or accepted
// offer for one slot is refused by the unique indexes (ErrOfferTaken), so
// two tills or two taps can never both win.
func (r *Repository) SaveOffers(ctx context.Context, before, after []engine.Offer) error {
	old := map[string]engine.Offer{}
	for _, o := range before {
		old[o.ID] = o
	}
	ids := make([]string, 0, len(after))
	byID := map[string]engine.Offer{}
	for _, o := range after {
		ids = append(ids, o.ID)
		byID[o.ID] = o
	}
	sort.SliceStable(ids, func(i, j int) bool { // state moves (expiry) before new offers
		_, oi := old[ids[i]]
		_, oj := old[ids[j]]
		return oi && !oj
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		o := byID[id]
		prev, seen := old[id]
		switch {
		case !seen:
			if !o.ExpiresAt.After(o.At) {
				return ErrInvalidInput
			}
			if _, err := r.db.Exec(ctx, SQLInsertOffer, o.ID, o.EntryID, o.SlotID, o.At.Unix(), o.ExpiresAt.Unix(), string(o.State)); err != nil {
				if isUnique(err) {
					return ErrOfferTaken
				}
				return err
			}
		case prev.State != o.State:
			n, err := r.db.Exec(ctx, SQLSetOfferState, o.ID, string(o.State), string(prev.State))
			if err != nil {
				if isUnique(err) {
					return ErrOfferTaken
				}
				return err
			}
			if n == 0 {
				return ErrStale
			}
		}
	}
	return nil
}

// CloseWait marks an entry done (its person was booked). Idempotent.
func (r *Repository) CloseWait(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(ctx, SQLSetWaitDone, id)
	return err
}

// Freed lists the current cancelled rows starting in [from, to) with their
// holds (no lines: what a freed time offers is its span and resources).
// Two queries in all, never one per row (review 2026-12-16 finding 11).
func (r *Repository) Freed(ctx context.Context, from, to time.Time) ([]Booking, error) {
	rows, err := query(ctx, r.db, SQLListFreed, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	out := make([]Booking, len(rows))
	idx := make(map[string]int, len(rows))
	last := from
	for i, w := range rows {
		out[i] = toBooking(w)
		idx[out[i].ID] = i
		if e := out[i].End.Add(time.Duration(out[i].BufferMin) * time.Minute); e.After(last) {
			last = e
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	hrows, err := query(ctx, r.db, SQLListHoldsWindow, from.Unix(), last.Unix(), "")
	if err != nil {
		return nil, err
	}
	for _, w := range hrows {
		if i, ok := idx[w.str("appointment_id")]; ok {
			out[i].Holds = append(out[i].Holds, toHold(w))
		}
	}
	return out, nil
}

// purgeWaitlist deletes the entries whose window ended before cutoff, and
// their offers: a waitlist name lives no longer than the time it waits for.
func (r *Repository) purgeWaitlist(ctx context.Context, cutoff time.Time) (int64, error) {
	n, err := r.db.Exec(ctx, SQLPurgeWait, cutoff.Unix())
	if err != nil {
		return n, err
	}
	_, err = r.db.Exec(ctx, SQLPurgeOffers)
	return n, err
}

// ---- extension fields --------------------------------------------------------

// DeclareField stores an extension-field declaration (appointment-v2). A
// health or special field is refused (contract.ErrSensitiveRefused) before
// any write; the table's CHECK refuses it again.
func (r *Repository) DeclareField(ctx context.Context, d contract.FieldDecl) error {
	if err := contract.ValidateDecl(d); err != nil {
		return err
	}
	ch, _ := json.Marshal(nonNil(d.Choices))
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(ctx, SQLUpsertField, d.Key, d.Entity, d.Type, d.LabelKey, d.Sensitivity, string(ch), d.DeclaredBy)
	return err
}

// Fields lists the declarations, by key.
func (r *Repository) Fields(ctx context.Context) ([]contract.FieldDecl, error) {
	rows, err := query(ctx, r.db, SQLListFields)
	if err != nil {
		return nil, err
	}
	out := make([]contract.FieldDecl, len(rows))
	for i, w := range rows {
		d := contract.FieldDecl{Key: w.str("key"), Entity: w.str("entity"), Type: w.str("type"), LabelKey: w.str("label_key"),
			Sensitivity: w.str("sensitivity"), DeclaredBy: w.str("declared_by")}
		_ = json.Unmarshal([]byte(w.str("choices")), &d.Choices)
		if len(d.Choices) == 0 {
			d.Choices = nil
		}
		out[i] = d
	}
	return out, nil
}
