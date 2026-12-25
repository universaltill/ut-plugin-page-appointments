package adapter_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
	"github.com/universaltill/ut-plugin-page-appointments/src/store/memdb"
)

// queryCount counts the host calls that read.
type queryCount struct {
	store.DB
	n int
}

func (c *queryCount) Query(ctx context.Context, q string, a ...any) ([]byte, error) {
	c.n++
	return c.DB.Query(ctx, q, a...)
}

// Review round 5 of ut-docs#8351 (H1): the reasons two visits share a time
// are read for the whole view in one host call, and in none when no two
// visits share staff or a room, however many are at the same time. What is
// shown stays: the reason on both visits, none after the put-back, the
// latest override only, and none for a visit beside another one's staff.
func TestOverlapReasonsAreOneHostCall(t *testing.T) {
	backends := map[string]func(*testing.T) store.DB{
		"memdb": func(*testing.T) store.DB { return memdb.New() },
		"sqlite": func(t *testing.T) store.DB {
			c := newCLIDB(t)
			ms, err := store.Migrations()
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				if err := c.script(m.SQL); err != nil {
					t.Fatal(err)
				}
			}
			return c
		},
	}
	at := func(h, m int) time.Time { return time.Date(2026, 1, 14, h, m, 0, 0, time.UTC) }
	for name, open := range backends {
		t.Run(name, func(t *testing.T) {
			db := &queryCount{DB: open(t)}
			r := newRigOn(t, db)
			n := 0
			ids := func() string { n++; return fmt.Sprintf("n-%d", n) }
			override := func(id, reason string, names ...string) engine.Event {
				n++
				return engine.Event{ID: fmt.Sprintf("o-%d", n), AppointmentID: id, ActorUserID: "online", At: r.clk.t,
					Kind: engine.KindConflictOverride, FromState: engine.Booked, ToState: engine.Booked, Reason: reason, ConflictingIDs: names}
			}
			put := func(id, staff, room string, start time.Time, extra ...engine.Event) {
				a := engine.Appointment{ID: id, OriginTillID: "till-main", Source: "own", ResourceID: staff, Start: start, End: start.Add(30 * time.Minute),
					BufferMin: 5, State: engine.Booked, Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, DurationMin: 30, BufferMin: 5}}, CreatedAt: r.clk.t}
				if room != "" {
					a.Holds = []engine.Hold{{ResourceID: staff, Kind: "staff", Segment: engine.SegmentActive, Start: a.Start, End: a.End},
						{ResourceID: room, Kind: "room", Segment: engine.SegmentActive, Start: a.Start, End: a.End}}
				}
				evs := append([]engine.Event{{ID: id + "-e", AppointmentID: id, At: r.clk.t, Kind: engine.KindStateChange, ToState: engine.Booked}}, extra...)
				if err := r.repo.Insert(context.Background(), store.Booking{Appointment: a, FirstName: "Ana"}, evs); err != nil {
					t.Fatal(err)
				}
			}
			read := func() map[string]string {
				rows, err := r.st.Bookings(at(0, 0), at(23, 0))
				if err != nil {
					t.Fatal(err)
				}
				got := map[string]string{}
				for _, b := range rows {
					if b.Overlap != "" {
						got[b.ID] = b.Overlap
					}
					one, _, err := r.st.Booking(b.ID)
					if err != nil || one.Overlap != b.Overlap {
						t.Errorf("%s: the panel says %q, the day view %q (%v)", b.ID, one.Overlap, b.Overlap, err)
					}
				}
				return got
			}
			calls := func() int {
				db.n = 0
				if _, err := r.st.Bookings(at(0, 0), at(23, 0)); err != nil {
					t.Fatal(err)
				}
				return db.n
			}

			// one visit alone: the base number of calls
			put("alone", "st1", "", at(9, 0))
			base := calls()
			// two staff at the same time share nothing
			put("other", "st2", "", at(9, 0))
			if got := calls(); got != base {
				t.Errorf("two staff at one time: %d host calls, want %d as for one visit", got, base)
			}

			// the same staff twice, the same room twice, and one visit in the
			// other's cleanup time (named, but the times do not meet)
			put("a", "st1", "", at(11, 0))
			put("b", "st1", "", at(11, 0), override("b", "first", "a"), override("b", "second", "a"))
			put("r1", "st1", "room", at(13, 0))
			put("r2", "st2", "room", at(13, 0), override("r2", "room twice", "r1"))
			put("p", "st1", "", at(15, 0))
			put("q", "st1", "", at(15, 30), override("q", "cleanup", "p"))
			if got := calls(); got != base+1 {
				t.Errorf("three pairs: %d host calls, want %d", got, base+1)
			}
			want := map[string]string{"a": "second", "b": "second", "r1": "room twice", "r2": "room twice"}
			if got := read(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("reasons %v, want %v", got, want)
			}

			// a goes back to its time: b's override is cleared
			moved, err := r.repo.Get(context.Background(), "a")
			if err != nil {
				t.Fatal(err)
			}
			back, err := engine.Supersede(moved.Appointment, at(10, 0), "st1", "a2", ids)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.repo.Insert(context.Background(), store.Booking{Appointment: back, FirstName: "Ana"}, nil); err != nil {
				t.Fatal(err)
			}
			if err := r.repo.ClearOverlaps(context.Background(), "a", at(11, 0), at(11, 30), "online", store.OverlapCleared, r.clk.t, ids); err != nil {
				t.Fatal(err)
			}
			// a later visit beside b whose override names a protected time, no
			// visit, gets none
			put("late", "st1", "", at(11, 0), override("late", "protected time", "block-1"))
			delete(want, "a")
			delete(want, "b")
			if got := read(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("after the put-back: reasons %v, want %v", got, want)
			}
		})
	}
}
