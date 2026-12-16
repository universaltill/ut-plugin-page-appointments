package store

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// CallEntry is a call staff made to a queued walk-in (ut-docs#8344), or a
// skip. It holds no name: the board looks the first name up from the queue or
// the seated appointment (both keep the queue id).
type CallEntry struct {
	QueueID    string
	Seq        int64 // the ticket number
	ResourceID string
	At         time.Time
	Count      int // how often the entry was called; 0 for a skip of an entry never called
	Skipped    bool
}

// CallQueued records a call (or a recall) of a queue entry. Calling again
// counts up, moves the time, names the new resource and clears a skip.
func (r *Repository) CallQueued(ctx context.Context, c CallEntry) error {
	if c.QueueID == "" || c.Seq < 0 {
		return ErrInvalidInput
	}
	_, err := r.db.Exec(ctx, SQLUpsertCall, c.QueueID, c.Seq, c.ResourceID, c.At.Unix())
	return err
}

// SkipQueued marks a queue entry as passed over (not there when called). The
// entry stays in the queue until staff seat or remove it.
func (r *Repository) SkipQueued(ctx context.Context, queueID string, seq int64, at time.Time) error {
	if queueID == "" || seq < 0 {
		return ErrInvalidInput
	}
	_, err := r.db.Exec(ctx, SQLSkipCall, queueID, seq, at.Unix())
	return err
}

// Calls lists the calls and skips made since (the start of the business
// day), newest first.
func (r *Repository) Calls(ctx context.Context, since time.Time) ([]CallEntry, error) {
	rows, err := query(ctx, r.db, SQLListCalls, since.Unix())
	if err != nil {
		return nil, err
	}
	out := make([]CallEntry, len(rows))
	for i, w := range rows {
		out[i] = CallEntry{QueueID: w.str("queue_id"), Seq: w.i64("seq"), ResourceID: w.str("resource_id"),
			At: time.Unix(w.i64("at_utc"), 0).UTC(), Count: int(w.i64("call_count")), Skipped: w.flag("skipped")}
	}
	return out, nil
}

// ticketKey is the settings row of the daily ticket counter
// ("<shop-local date YYYY-MM-DD>:<last ticket>", keyed by the date so a shop
// zone change during the day does not restart it). Settings ignores it, so it is
// never a shop setting and SaveSettings never touches it.
const ticketKey = "queue_ticket"

// NextTicket returns the next ticket number of the current business day: one
// more than the last ticket handed out today, or than floor (the highest
// ticket in the queue) when that is higher. It restarts at 1 each business
// day. Tickets never repeat within a day, even when the queue empties because
// every walk-in was seated. The main till is the only writer (ADR-0086); the
// repository lock orders tickets within this process. A ticket taken by an
// enqueue that then fails is not reused: a gap, never a repeat.
func (r *Repository) NextTicket(ctx context.Context, floor int64) (int64, error) {
	set, err := r.Settings(ctx)
	if err != nil {
		return 0, err
	}
	loc, err := set.Location()
	if err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rows, err := query(ctx, r.db, SQLListSettings)
	if err != nil {
		return 0, err
	}
	prefix := r.clock.Now().In(loc).Format("2006-01-02") + ":"
	var last int64
	for _, w := range rows {
		if v := w.str("value"); w.str("key") == ticketKey && strings.HasPrefix(v, prefix) {
			last, _ = strconv.ParseInt(strings.TrimPrefix(v, prefix), 10, 64)
		}
	}
	if floor > last {
		last = floor
	}
	next := last + 1
	if _, err := r.db.Exec(ctx, SQLUpsertSetting, ticketKey, prefix+strconv.FormatInt(next, 10)); err != nil {
		return 0, err
	}
	return next, nil
}
