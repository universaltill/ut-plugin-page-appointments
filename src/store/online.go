package store

import (
	"context"
	"sort"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// OnlineBooking is one booking id the cloud sent and the answer the till
// gave the first time (ut-docs#8637, migration 0009). AppointmentID is the
// appointment it became, "" when the request was declined. It holds no name
// and no contact.
type OnlineBooking struct {
	BookingID     string
	AppointmentID string
	CloudSeq      int64
	// Status is what the cloud sent: requested (the till decides) or
	// confirmed (the cloud told the client so; never refused).
	Status string
	// ConfirmedBy is who confirmed an accepted booking: main_till or cloud;
	// "" for a declined request.
	ConfirmedBy string
	// Reply is the JSON answer, sent again unchanged for a replayed event.
	Reply string
	At    time.Time
}

// Online booking statuses and confirmers (ADR-0267 section 6).
const (
	OnlineRequested   = "requested"
	OnlineConfirmed   = "confirmed"
	ConfirmedByTill   = "main_till"
	ConfirmedByCloud  = "cloud"
	maxOnlineReplyLen = 300
)

func toOnline(w row) OnlineBooking {
	return OnlineBooking{BookingID: w.str("booking_id"), AppointmentID: w.str("appointment_id"), CloudSeq: w.i64("cloud_seq"),
		Status: w.str("status"), ConfirmedBy: w.str("confirmed_by"), Reply: w.str("reply"),
		At: time.Unix(w.i64("received_at"), 0).UTC()}
}

// OnlineBooking reads the stored answer for a cloud booking id.
func (r *Repository) OnlineBooking(ctx context.Context, bookingID string) (OnlineBooking, bool, error) {
	rows, err := query(ctx, r.db, SQLGetOnlineBooking, bookingID)
	if err != nil || len(rows) == 0 {
		return OnlineBooking{}, false, err
	}
	return toOnline(rows[0]), true, nil
}

// OnlineOf reads the online booking an appointment came from, if any.
func (r *Repository) OnlineOf(ctx context.Context, appointmentID string) (OnlineBooking, bool, error) {
	if appointmentID == "" {
		return OnlineBooking{}, false, nil
	}
	rows, err := query(ctx, r.db, SQLOnlineOfAppointment, appointmentID)
	if err != nil || len(rows) == 0 {
		return OnlineBooking{}, false, err
	}
	return toOnline(rows[0]), true, nil
}

// OnlineIn maps each current row of [from, to) (the rows Current lists for
// the same arguments) that came from the public page to who confirmed it,
// in one query.
func (r *Repository) OnlineIn(ctx context.Context, from, to time.Time, resourceID string) (map[string]string, error) {
	rows, err := query(ctx, r.db, SQLListOnlineWindow, from.Unix(), to.Unix(), resourceID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, w := range rows {
		out[w.str("appointment_id")] = w.str("confirmed_by")
	}
	return out, nil
}

// SaveOnlineBooking keeps the first answer for a booking id; a second call
// for the same id changes nothing (the first reply is the reply).
func (r *Repository) SaveOnlineBooking(ctx context.Context, o OnlineBooking) error {
	switch {
	case o.BookingID == "" || len(o.BookingID) > 64 || len(o.AppointmentID) > 128:
		return ErrInvalidInput
	case o.Status != OnlineRequested && o.Status != OnlineConfirmed:
		return ErrInvalidInput
	case o.ConfirmedBy != "" && o.ConfirmedBy != ConfirmedByTill && o.ConfirmedBy != ConfirmedByCloud:
		return ErrInvalidInput
	case len(o.Reply) < 2 || len(o.Reply) > maxOnlineReplyLen:
		return ErrInvalidInput
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(ctx, SQLInsertOnlineBooking, o.BookingID, o.AppointmentID, o.CloudSeq, o.Status, o.ConfirmedBy, o.Reply, o.At.Unix())
	return err
}

// notePrefix keys the small values the plugin keeps beside its settings
// (the last feed hash and time, the public page link). They are not shop
// settings: SaveSettings never writes them and Settings never reads them.
const notePrefix = "note:"

// Note reads a note ("" when unset).
func (r *Repository) Note(ctx context.Context, key string) (string, error) {
	rows, err := query(ctx, r.db, SQLListSettings)
	if err != nil {
		return "", err
	}
	for _, w := range rows {
		if w.str("key") == notePrefix+key {
			return w.str("value"), nil
		}
	}
	return "", nil
}

// SaveNote stores a note (key at most 64 bytes, value at most 512).
func (r *Repository) SaveNote(ctx context.Context, key, value string) error {
	if key == "" || len(key) > 64 || len(value) > 512 {
		return ErrInvalidInput
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(ctx, SQLUpsertSetting, notePrefix+key, value)
	return err
}

// occupiedWindow is the span of one read of Occupied. A busy shop books a
// few hundred rows in two weeks, far under the host's 1 MiB result cap.
const occupiedWindow = 14 * 24 * time.Hour

// Occupied lists the current appointments whose hold meets [from, to), with
// their holds and without their lines, ordered by start then id. It is the
// long-range read of the online feed (60 to 180 days): the range is read in
// windows of occupiedWindow so that no single result nears the host's
// result cap, and a row that meets two windows is returned once.
func (r *Repository) Occupied(ctx context.Context, from, to time.Time) ([]engine.Appointment, error) {
	var out []engine.Appointment
	seen := map[string]bool{}
	for at := from; at.Before(to); at = at.Add(occupiedWindow) {
		end := at.Add(occupiedWindow)
		if end.After(to) {
			end = to
		}
		bs, err := r.listCurrent(ctx, at, end, "")
		if err != nil {
			return nil, err
		}
		for _, b := range bs {
			if !seen[b.ID] {
				seen[b.ID] = true
				out = append(out, b.Appointment)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// ReleasedOnline lists the cloud booking ids whose visit no longer holds its
// time on the till: the live row of the appointment the booking became (a
// move is followed) is cancelled by the shop or the client, or a no-show,
// and starts in [from, to). At most limit ids: visits from now on first,
// soonest first, then past ones, most recent first, so a full list keeps
// the times the page can still sell. A booking whose visit still holds, was
// completed or was only moved is not listed; nor is a declined request (it
// never became a visit). It is what the online feed sends as released
// (ut-docs#8692).
//
// moved holds, for the listed bookings whose visit stood at another time than
// the one booked, that time: the cloud knows only the booked one.
func (r *Repository) ReleasedOnline(ctx context.Context, from, now, to time.Time, limit int) (ids []string, moved map[string]time.Time, err error) {
	if limit <= 0 {
		return nil, nil, nil
	}
	rows, err := query(ctx, r.db, SQLListReleasedOnline, from.Unix(), to.Unix(), now.Unix(), limit)
	if err != nil {
		return nil, nil, err
	}
	ids, moved = make([]string, 0, len(rows)), map[string]time.Time{}
	for _, w := range rows {
		id := w.str("booking_id")
		ids = append(ids, id)
		if at := w.i64("start_utc"); at != w.i64("booked_start_utc") {
			moved[id] = time.Unix(at, 0).UTC()
		}
	}
	return ids, moved, nil
}
