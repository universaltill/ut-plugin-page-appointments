package store_test

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// ut-docs#8344: a call is stored per queue entry; calling again counts up and
// clears a skip; a skip keeps the entry; the list is today's, newest first.
func TestCalls_CallRecallSkipRoundTrip(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		day := at(14, 0, 0)
		if err := e.repo.CallQueued(ctx, store.CallEntry{QueueID: "w1", Seq: 1, ResourceID: "r1", At: at(14, 9, 0)}); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.CallQueued(ctx, store.CallEntry{QueueID: "w2", Seq: 2, At: at(14, 9, 5)}); err != nil {
			t.Fatal(err)
		}
		cs, err := e.repo.Calls(ctx, day)
		if err != nil || len(cs) != 2 || cs[0].QueueID != "w2" || cs[0].Count != 1 || cs[1].ResourceID != "r1" || cs[0].Skipped {
			t.Fatalf("calls = %+v %v", cs, err)
		}
		// skip w2, then recall w1 to another resource
		if err := e.repo.SkipQueued(ctx, "w2", 2, at(14, 9, 6)); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.CallQueued(ctx, store.CallEntry{QueueID: "w1", Seq: 1, ResourceID: "r2", At: at(14, 9, 7)}); err != nil {
			t.Fatal(err)
		}
		cs, _ = e.repo.Calls(ctx, day)
		if len(cs) != 2 || cs[0].QueueID != "w1" || cs[0].Count != 2 || cs[0].ResourceID != "r2" || !cs[0].At.Equal(at(14, 9, 7)) {
			t.Fatalf("recall: %+v", cs)
		}
		if !cs[1].Skipped || cs[1].Count != 1 {
			t.Fatalf("skip: %+v", cs[1])
		}
		// calling a skipped entry clears the skip
		if err := e.repo.CallQueued(ctx, store.CallEntry{QueueID: "w2", Seq: 2, At: at(14, 9, 8)}); err != nil {
			t.Fatal(err)
		}
		cs, _ = e.repo.Calls(ctx, day)
		if cs[0].QueueID != "w2" || cs[0].Skipped || cs[0].Count != 2 {
			t.Fatalf("call after skip: %+v", cs[0])
		}
		// a skip of an entry never called is stored with no call
		if err := e.repo.SkipQueued(ctx, "w3", 3, at(14, 9, 9)); err != nil {
			t.Fatal(err)
		}
		cs, _ = e.repo.Calls(ctx, day)
		if cs[0].QueueID != "w3" || !cs[0].Skipped || cs[0].Count != 0 {
			t.Fatalf("skip only: %+v", cs[0])
		}
		if err := e.repo.CallQueued(ctx, store.CallEntry{QueueID: "", Seq: 1, At: at(14, 9, 0)}); err == nil {
			t.Fatal("empty id accepted")
		}
		// next business day: yesterday's calls are not listed and the purge deletes them
		e.clk.t = at(15, 8, 0)
		if cs, _ := e.repo.Calls(ctx, at(15, 0, 0)); len(cs) != 0 {
			t.Fatalf("yesterday's calls listed: %+v", cs)
		}
		if _, err := e.repo.Purge(ctx); err != nil {
			t.Fatal(err)
		}
		if cs, _ := e.repo.Calls(ctx, at(1, 0, 0)); len(cs) != 0 {
			t.Fatalf("calls not purged: %+v", cs)
		}
	})
}

// The call table holds no name: a board looks the first name up from the
// queue or the seated row, so an erasure there reaches the board too.
func TestCalls_NoNameColumn(t *testing.T) {
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Name == "queue_calls" && strings.Contains(m.SQL, "name") {
			t.Fatalf("queue_calls stores a name:\n%s", m.SQL)
		}
	}
}

// Ticket numbers count up through the day, never repeat when the queue
// empties (a seated walk-in leaves the queue), and restart at 1 the next day.
func TestNextTicket_PerBusinessDay(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		for want := int64(1); want <= 3; want++ {
			if n, err := e.repo.NextTicket(ctx, 0); err != nil || n != want {
				t.Fatalf("ticket = %d %v, want %d", n, err, want)
			}
		}
		// a floor above the counter (an entry queued before this counter existed) wins
		if n, _ := e.repo.NextTicket(ctx, 10); n != 11 {
			t.Fatalf("floor ignored: %d", n)
		}
		if n, _ := e.repo.NextTicket(ctx, 0); n != 12 {
			t.Fatalf("after floor: %d", n)
		}
		e.clk.t = at(15, 8, 0)
		if n, _ := e.repo.NextTicket(ctx, 0); n != 1 {
			t.Fatalf("next day: %d", n)
		}
		// the counter is not a shop setting: Settings round-trips unchanged
		s, _ := e.repo.Settings(ctx)
		if err := e.repo.SaveSettings(ctx, s); err != nil {
			t.Fatal(err)
		}
		if n, _ := e.repo.NextTicket(ctx, 0); n != 2 {
			t.Fatalf("save settings reset the ticket: %d", n)
		}
	})
}

// Label pack and board names are shop settings with defaults (generic,
// initial) and refuse unknown values.
func TestSettings_LabelPackAndBoardNames(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		s, _ := e.repo.Settings(ctx)
		if s.LabelPack != "generic" || s.BoardNames != "initial" {
			t.Fatalf("defaults: %q %q", s.LabelPack, s.BoardNames)
		}
		s.LabelPack, s.BoardNames = "clinic", "number"
		if err := e.repo.SaveSettings(ctx, s); err != nil {
			t.Fatal(err)
		}
		got, _ := e.repo.Settings(ctx)
		if got.LabelPack != "clinic" || got.BoardNames != "number" {
			t.Fatalf("round trip: %+v", got)
		}
		for _, bad := range []store.Settings{{LabelPack: "dentistry", BoardNames: "initial"}, {LabelPack: "clinic", BoardNames: "surname"}} {
			b := store.DefaultSettings()
			b.LabelPack, b.BoardNames = bad.LabelPack, bad.BoardNames
			if err := e.repo.SaveSettings(ctx, b); err == nil {
				t.Errorf("%+v accepted", bad)
			}
		}
	})
}

// Review #5: the counter is keyed by the shop's local date, so changing the
// shop zone mid-day does not restart it (no repeated ticket that day).
func TestNextTicket_SurvivesZoneChange(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		e.clk.t = at(14, 12, 0)
		for i := 0; i < 3; i++ {
			if _, err := e.repo.NextTicket(ctx, 0); err != nil {
				t.Fatal(err)
			}
		}
		s, _ := e.repo.Settings(ctx)
		s.ShopZone = "Europe/Berlin" // same local date at 12:00 UTC
		if err := e.repo.SaveSettings(ctx, s); err != nil {
			t.Fatal(err)
		}
		if n, _ := e.repo.NextTicket(ctx, 0); n != 4 {
			t.Fatalf("after zone change: %d, want 4", n)
		}
	})
}
