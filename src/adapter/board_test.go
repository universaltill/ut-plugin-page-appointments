package adapter_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/adapter"
	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
)

var (
	_ calendar.QueueCaller  = (*adapter.Store)(nil)
	_ calendar.DisplayPrefs = (*adapter.Store)(nil)
)

// ut-docs#8344 end to end through the repository: tickets from the daily
// counter, call next, the board shows the call with an initial only, and a
// skip keeps the entry.
func TestQueueCallsAndBoardThroughTheRepository(t *testing.T) {
	r := newRig(t)
	r.clk.t = time.Date(2026, 1, 14, 10, 0, 0, 0, time.UTC)
	cash := &calendar.Operator{UserID: "u-c", Role: "cashier"}
	for _, n := range []string{"Sam", "Alex"} {
		r.ask("queue_add", cash, map[string]any{"first_name": n, "service": "cut", "staff": "any"})
	}
	q, _ := r.st.Queue()
	if len(q) != 2 || q[0].Seq != 1 || q[1].Seq != 2 {
		t.Fatalf("tickets: %+v", q)
	}
	if got := r.doc(r.ask("call_next", cash, nil)); !strings.Contains(got, "Calling 1 Sam to ST1.") {
		t.Fatalf("call: %s", got)
	}
	ans, err := r.d.Handle(calendar.Ask{View: calendar.ViewBoard, Locale: "en", Now: r.clk.t})
	if err != nil {
		t.Fatal(err)
	}
	board := r.doc(ans)
	if !strings.Contains(board, `"1 S."`) || strings.Contains(board, "Sam") || strings.Contains(board, "Alex") {
		t.Fatalf("board: %s", board)
	}
	// seat Sam, then a new walk-in gets ticket 3, never 1 again
	seat := "seat_" + strings.ReplaceAll(q[0].ID, "-", "_")
	r.ask(seat, cash, nil)
	r.ask("queue_add", cash, map[string]any{"first_name": "Robin", "service": "cut", "staff": "any"})
	q, _ = r.st.Queue()
	if len(q) != 2 || q[1].Seq != 3 {
		t.Fatalf("after seating: %+v", q)
	}
	r.clk.t = r.clk.t.Add(time.Minute)
	r.ask("skip_"+strings.ReplaceAll(q[0].ID, "-", "_"), cash, nil)
	cs, _ := r.st.Calls()
	if len(cs) != 2 || !cs[0].Skipped || cs[0].Seq != 2 {
		t.Fatalf("calls: %+v", cs)
	}
}

func TestDisplayPrefsFromSettings(t *testing.T) {
	r := newRig(t)
	p, err := r.st.Display()
	if err != nil || p.LabelPack != "generic" || p.BoardNames != "initial" {
		t.Fatalf("%+v %v", p, err)
	}
	s, _ := r.repo.Settings(context.Background())
	s.LabelPack, s.BoardNames = "clinic", "number"
	if err := r.repo.SaveSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if p, _ := r.st.Display(); p.LabelPack != "clinic" || p.BoardNames != "number" {
		t.Fatalf("%+v", p)
	}
}
