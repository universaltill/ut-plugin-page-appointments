package calendar

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// callFake adds the optional queue-call and display-prefs stores to fakeStore.
type callFake struct {
	*fakeStore
	calls  []Call
	ticket int64
	prefs  Prefs
}

func (c *callFake) Calls() ([]Call, error) {
	out := append([]Call(nil), c.calls...)
	// newest first, like the store
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].At.After(out[i].At) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (c *callFake) find(id string) int {
	for i, x := range c.calls {
		if x.QueueID == id {
			return i
		}
	}
	return -1
}

func (c *callFake) RecordCall(k Call) error {
	if i := c.find(k.QueueID); i >= 0 {
		c.calls[i].ResourceID, c.calls[i].At, c.calls[i].Skipped = k.ResourceID, k.At, false
		c.calls[i].Count++
		return nil
	}
	k.Count, k.Skipped = 1, false
	c.calls = append(c.calls, k)
	return nil
}

func (c *callFake) Skip(id string, seq int64, at time.Time) error {
	if i := c.find(id); i >= 0 {
		c.calls[i].At, c.calls[i].Skipped = at, true
		return nil
	}
	c.calls = append(c.calls, Call{QueueID: id, Seq: seq, At: at, Skipped: true})
	return nil
}

func (c *callFake) NextTicket(floor int64) (int64, error) {
	if floor > c.ticket {
		c.ticket = floor
	}
	c.ticket++
	return c.ticket, nil
}

func (c *callFake) Display() (Prefs, error) { return c.prefs, nil }

func newCallFake(t *testing.T) *callFake {
	f := newFake(t)
	f.staff[2].Active = false
	return &callFake{fakeStore: f, prefs: Prefs{LabelPack: "barber", BoardNames: "initial"}}
}

func callDeps(c *callFake) Deps {
	d := newDeps(c.fakeStore)
	d.Store = c
	d.ShopName = func() string { return "Corner Shop" }
	return d
}

func enqueue(c *callFake, id string, seq int64, name string, at time.Time) {
	c.queue = append(c.queue, Queued{FirstName: name, ServiceSKU: "cut", Walkin: engine.Walkin{
		ID: id, Seq: seq, Arrived: at, DurationMin: 30, BufferMin: 5}})
}

func boardAsk(action string, now time.Time) Ask {
	return Ask{View: ViewBoard, Action: action, Locale: "en", Operator: cashier, Now: now}
}

// Ticket numbers come from the store's daily counter, so a ticket is never
// handed out twice even after the queue emptied.
func TestQueue_TicketFromDailyCounter(t *testing.T) {
	c := newCallFake(t)
	c.ticket = 13
	d := callDeps(c)
	run(t, d, ask("queue_add", jan14(t, 9, 0), cashier, map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}))
	if len(c.queue) != 1 || c.queue[0].Seq != 14 {
		t.Fatalf("%+v", c.queue)
	}
}

func TestQueue_CallNextRecallSkip(t *testing.T) {
	c := newCallFake(t)
	now := jan14(t, 10, 0)
	enqueue(c, "w1", 14, "Sam", jan14(t, 9, 50))
	enqueue(c, "w2", 15, "Alex", jan14(t, 9, 55))
	d := callDeps(c)
	doc := run(t, d, ask("", now, cashier, nil)).Document
	if !hasAction(doc, "call_next") || !hasAction(doc, "call_w1") || !hasAction(doc, "call_w2") {
		t.Fatalf("call buttons missing: %s", text(doc))
	}
	// Call next calls the head, to the chair that is free now
	ans := run(t, d, ask("call_next", now, cashier, nil))
	has(t, ans.Document, "Calling 14 Sam to Ana.")
	if len(c.calls) != 1 || c.calls[0].QueueID != "w1" || c.calls[0].ResourceID != "st1" || c.calls[0].Seq != 14 {
		t.Fatalf("%+v", c.calls)
	}
	has(t, ans.Document, "Now calling: 14 Sam")
	if !hasAction(ans.Document, "recall_w1") || !hasAction(ans.Document, "skip_w1") || hasAction(ans.Document, "call_w1") {
		t.Fatal("a called entry offers recall and skip")
	}
	// the next Call next skips the one already called
	run(t, d, ask("call_next", now.Add(time.Minute), cashier, nil))
	if len(c.calls) != 2 || c.calls[1].QueueID != "w2" {
		t.Fatalf("%+v", c.calls)
	}
	// recall counts up; skip keeps the entry in the queue
	run(t, d, ask("recall_w1", now.Add(2*time.Minute), cashier, nil))
	if c.calls[0].Count != 2 {
		t.Fatalf("recall: %+v", c.calls[0])
	}
	ans = run(t, d, ask("skip_w2", now.Add(3*time.Minute), cashier, nil))
	has(t, ans.Document, "15 Alex skipped.")
	if !c.calls[1].Skipped || len(c.queue) != 2 {
		t.Fatalf("skip: %+v queue %d", c.calls[1], len(c.queue))
	}
	has(t, ans.Document, "Alex (skipped)")
	// everyone called or skipped: Call next says so
	ans = run(t, d, ask("call_next", now.Add(4*time.Minute), cashier, nil))
	has(t, ans.Document, "Nobody is waiting to be called.")
	// a stale button is a notice, never a crash
	ans = run(t, d, ask("call_w9", now, cashier, nil))
	has(t, ans.Document, "no longer there")
}

// No chair free now: the call names no chair.
func TestQueue_CallWhileEveryoneBusyNamesNoResource(t *testing.T) {
	c := newCallFake(t)
	c.add(t, "a", "st1", engine.InService, jan14(t, 10, 0), 60, "Ana")
	c.add(t, "b", "st2", engine.InService, jan14(t, 10, 0), 60, "Bo")
	enqueue(c, "w1", 3, "Sam", jan14(t, 9, 50))
	ans := run(t, callDeps(c), ask("call_next", jan14(t, 10, 5), cashier, nil))
	has(t, ans.Document, "Calling 3 Sam.")
	if c.calls[0].ResourceID != "" {
		t.Fatalf("%+v", c.calls[0])
	}
}

// A store without the call interface keeps the 0.4.0 queue: no call buttons.
func TestQueue_NoCallerNoCallButtons(t *testing.T) {
	f := newFake(t)
	f.queue = []Queued{{FirstName: "Sam", ServiceSKU: "cut", Walkin: engine.Walkin{ID: "w1", Seq: 1, Arrived: jan14(t, 9, 0), DurationMin: 30}}}
	doc := run(t, newDeps(f), ask("", jan14(t, 9, 0), cashier, nil)).Document
	if hasAction(doc, "call_next") || hasAction(doc, "call_w1") {
		t.Fatal("call buttons without a caller store")
	}
	ans := run(t, newDeps(f), ask("call_next", jan14(t, 9, 0), cashier, nil))
	has(t, ans.Document, "Check the details and try again.")
}

// The queue words follow the label pack: barber says Barber / First free
// barber, clinic says Patient / First free practitioner.
func TestQueue_WordsFollowLabelPack(t *testing.T) {
	c := newCallFake(t)
	enqueue(c, "w1", 1, "Sam", jan14(t, 9, 0))
	doc := run(t, callDeps(c), ask("", jan14(t, 9, 0), cashier, nil)).Document
	has(t, doc, "First free barber")
	c.prefs.LabelPack = "clinic"
	doc = run(t, callDeps(c), ask("", jan14(t, 9, 0), cashier, nil)).Document
	has(t, doc, "First free practitioner")
	has(t, doc, "Patient")
	lacks(t, doc, "First free barber")
	// switching the pack changed no data
	if len(c.queue) != 1 || c.queue[0].FirstName != "Sam" {
		t.Fatal("pack switch changed data")
	}
}

func boardJSON(t *testing.T, d *Document) string {
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBoard_ShowsCallAndNextWithInitialsOnly(t *testing.T) {
	c := newCallFake(t)
	now := jan14(t, 10, 0)
	enqueue(c, "w1", 14, "Sam", jan14(t, 9, 50))
	enqueue(c, "w2", 15, "Alex", jan14(t, 9, 55))
	enqueue(c, "w3", 16, "Robin", jan14(t, 9, 56))
	d := callDeps(c)
	run(t, d, ask("call_next", now, cashier, nil))
	doc := run(t, d, boardAsk("", now)).Document
	js := boardJSON(t, doc)
	has(t, doc, "Corner Shop")
	has(t, doc, "Now calling")
	has(t, doc, "14 S.")
	has(t, doc, "Ana")                     // the chair the call named
	has(t, doc, "14 S., please go to Ana") // the call card while the call is fresh
	for _, bad := range []string{"Sam", "Alex", "Robin", "Cut"} {
		if strings.Contains(js, bad) {
			t.Fatalf("board shows %q (a name or a service):\n%s", bad, js)
		}
	}
	rows := rowsOf(doc)
	// the called entry is not in "next"; Alex waits for Bo's free chair now, Robin for Ana after Sam
	if len(rows) != 2 || rows[0][0] != float64(15) || rows[0][1] != "A." || rows[0][2] != "Now" || rows[1][1] != "R." || rows[1][2] != "about 35 min" {
		t.Fatalf("rows = %v", rows)
	}
	has(t, doc, "Updated 10:00")
	if !hasAction(doc, "board_refresh") {
		t.Fatal("no refresh button")
	}
	// after the call card time the call stays, without the card
	doc = run(t, d, boardAsk("", now.Add(time.Minute))).Document
	lacks(t, doc, "please go to")
	has(t, doc, "14 S.")
}

func TestBoard_NameModes(t *testing.T) {
	c := newCallFake(t)
	enqueue(c, "w1", 7, "Sam", jan14(t, 9, 50))
	c.prefs.BoardNames = "number"
	doc := run(t, callDeps(c), boardAsk("", jan14(t, 10, 0))).Document
	rows := rowsOf(doc)
	if len(rows) != 1 || len(rows[0]) != 2 || rows[0][0] != float64(7) {
		t.Fatalf("number mode: %v", rows)
	}
	lacks(t, doc, "S.")
	c.prefs.BoardNames = "first"
	rows = rowsOf(run(t, callDeps(c), boardAsk("", jan14(t, 10, 0))).Document)
	if rows[0][1] != "Sam" {
		t.Fatalf("first mode: %v", rows)
	}
}

// The board is read-only: any action on it only redraws it, nothing changes.
func TestBoard_ReadOnly(t *testing.T) {
	c := newCallFake(t)
	enqueue(c, "w1", 1, "Sam", jan14(t, 9, 50))
	d := callDeps(c)
	for _, a := range []string{"call_next", "drop_w1", "seat_w1", "queue_add", "board_refresh", "nope"} {
		ans := run(t, d, boardAsk(a, jan14(t, 10, 0)))
		if ans.Document == nil || len(c.calls) != 0 || len(c.queue) != 1 || len(c.rows) != 0 {
			t.Fatalf("%s changed something", a)
		}
		has(t, ans.Document, "Now calling")
	}
}

func TestBoard_EmptyAndNoShopName(t *testing.T) {
	c := newCallFake(t)
	d := callDeps(c)
	d.ShopName = nil
	doc := run(t, d, boardAsk("", jan14(t, 10, 0))).Document
	has(t, doc, "Queue board")
	has(t, doc, "Nobody is waiting")
	has(t, doc, "Please wait")
}

// A clinic board says the room or practitioner, never a vertical-specific word
// the pack does not use; the seated walk-in keeps the call on the board with
// the name from the seated row.
func TestBoard_SeatedCallStaysWithName(t *testing.T) {
	c := newCallFake(t)
	c.prefs.LabelPack = "clinic"
	now := jan14(t, 10, 0)
	enqueue(c, "w1", 4, "Sam", jan14(t, 9, 50))
	d := callDeps(c)
	run(t, d, ask("call_next", now, cashier, nil))
	run(t, d, ask("seat_w1", now, cashier, nil))
	if len(c.queue) != 0 {
		t.Fatal("not seated")
	}
	doc := run(t, d, boardAsk("", now.Add(2*time.Minute))).Document
	has(t, doc, "4 S.")
}

// The board document stays in the view format's limits with a long queue.
func TestBoard_LongQueueBounded(t *testing.T) {
	c := newCallFake(t)
	for i := 0; i < 80; i++ {
		enqueue(c, "w"+string(rune('a'+i%26))+string(rune('a'+i/26)), int64(i+1), "Sam", jan14(t, 9, 0))
	}
	doc := run(t, callDeps(c), boardAsk("", jan14(t, 10, 0))).Document
	if n := len(rowsOf(doc)); n != 5 {
		t.Fatalf("rows = %d", n)
	}
}

// With call buttons, a long queue still fits the view format's component
// limit (run() validates the document), and only the head gets call buttons.
func TestQueue_CallButtonsCapped(t *testing.T) {
	c := newCallFake(t)
	for i := 0; i < maxQueueButtons+15; i++ {
		enqueue(c, "w"+string(rune('a'+i%26))+string(rune('a'+i/26)), int64(i+1), "Sam", jan14(t, 9, 0))
	}
	for i := 0; i < 3; i++ {
		c.add(t, "b"+string(rune('a'+i)), "st1", engine.Booked, jan14(t, 11+i, 0), 30, "Bo")
	}
	doc := run(t, callDeps(c), ask("", jan14(t, 9, 30), cashier, nil)).Document
	n := 0
	for _, x := range doc.Components {
		if a, _ := x["action"].(string); strings.HasPrefix(a, "call_w") {
			n++
		}
	}
	if n != maxCallRows {
		t.Fatalf("call buttons = %d, want %d", n, maxCallRows)
	}
}

// Review #1: the worst case of the day page (a full queue with call buttons, a
// called entry, every per-booking button) stays within the view format's
// component limit (run() validates the document).
func TestDayPage_WorstCaseComponentBudget(t *testing.T) {
	c := newCallFake(t)
	for i := 0; i < maxQueueButtons+30; i++ {
		enqueue(c, "w"+string(rune('a'+i%26))+string(rune('a'+i/26)), int64(i+1), "Sam", jan14(t, 9, 0))
	}
	c.calls = append(c.calls, Call{QueueID: "waa", Seq: 1, ResourceID: "st1", At: jan14(t, 9, 29), Count: 1})
	for i := 0; i < maxOpenButtons+40; i++ {
		res := []string{"st1", "st2"}[i%2]
		c.add(t, "b"+string(rune('a'+i%26))+string(rune('a'+i/26)), res, engine.Booked, jan14(t, 9, 0).Add(time.Duration(i/2)*5*time.Minute), 5, "Bo")
	}
	doc := run(t, callDeps(c), ask("", jan14(t, 9, 30), cashier, nil)).Document
	t.Logf("worst case: %d components", len(doc.Components))
	if n := len(doc.Components); n > maxComponents {
		t.Fatalf("%d components", n)
	}
}

// Review #2: a skip of the newest call clears "now calling" (it never falls
// back to an older call), and a called walk-in already in service is not
// shown as being called.
func TestBoard_SkipClearsNowCallingAndServedCallDrops(t *testing.T) {
	c := newCallFake(t)
	now := jan14(t, 10, 0)
	enqueue(c, "w1", 6, "Sam", jan14(t, 9, 50))
	enqueue(c, "w2", 7, "Alex", jan14(t, 9, 51))
	d := callDeps(c)
	run(t, d, ask("call_w1", now, cashier, nil))
	run(t, d, ask("call_w2", now.Add(time.Minute), cashier, nil))
	run(t, d, ask("skip_w2", now.Add(2*time.Minute), cashier, nil))
	doc := run(t, d, boardAsk("", now.Add(3*time.Minute))).Document
	has(t, doc, "Please wait")
	lacks(t, doc, "6 S.")
	// a seated walk-in that is now in service is no longer "being called"
	c2 := newCallFake(t)
	c2.add(t, "w9", "st1", engine.InService, jan14(t, 9, 55), 30, "Robin")
	c2.calls = []Call{{QueueID: "w9", Seq: 9, ResourceID: "st1", At: now, Count: 1}}
	doc = run(t, callDeps(c2), boardAsk("", now.Add(time.Minute))).Document
	lacks(t, doc, "9 R.")
	has(t, doc, "Please wait")
}

// Review #3: with more called-but-unseated entries than call rows, the next
// called entry still gets its Call again / Skip buttons.
func TestQueue_CalledEntriesKeepTheirButtons(t *testing.T) {
	c := newCallFake(t)
	now := jan14(t, 10, 0)
	ids := []string{"wa", "wb", "wc", "wd", "we", "wf", "wg"}
	for i, id := range ids {
		enqueue(c, id, int64(i+1), "Sam", jan14(t, 9, i))
	}
	d := callDeps(c)
	for i := 0; i < 6; i++ {
		run(t, d, ask("call_next", now.Add(time.Duration(i)*time.Minute), cashier, nil))
	}
	doc := run(t, d, ask("", now.Add(10*time.Minute), cashier, nil)).Document
	if !hasAction(doc, "recall_wf") || !hasAction(doc, "skip_wf") || !hasAction(doc, "call_wg") {
		t.Fatalf("buttons: %s", text(doc))
	}
}

// The board asks the till to redraw it on a timer only when the shop turned
// the board refresh on (setting board_refresh_s): an older till refuses the
// whole document when it carries "refresh", so off is the default.
func TestBoard_RefreshFollowsSetting(t *testing.T) {
	c := newCallFake(t)
	d := callDeps(c)
	doc := run(t, d, boardAsk("", jan14(t, 10, 0))).Document
	if doc.Refresh != nil {
		t.Fatalf("refresh without the setting: %+v", doc.Refresh)
	}
	b, _ := json.Marshal(doc)
	if strings.Contains(string(b), `"refresh"`) {
		t.Fatalf("an older till would refuse this document: %s", b)
	}
	c.prefs.BoardRefreshS = 10
	doc = run(t, d, boardAsk("", jan14(t, 10, 0))).Document
	if doc.Refresh == nil || doc.Refresh.EverySeconds != 10 {
		t.Fatalf("%+v", doc.Refresh)
	}
	b, _ = json.Marshal(doc)
	if !strings.Contains(string(b), `"refresh":{"every_s":10}`) {
		t.Fatalf("wire shape: %s", b)
	}
	// only the board refreshes: the day page never does
	if day := run(t, d, Ask{View: ViewDay, Locale: "en", Now: jan14(t, 10, 0)}).Document; day.Refresh != nil {
		t.Fatal("day page refreshes")
	}
	for _, bad := range []int{2, 61} {
		if errs := CheckDocument(Document{Version: 1, Refresh: &Refresh{EverySeconds: bad}}); len(errs) == 0 {
			t.Errorf("refresh %d accepted", bad)
		}
	}
}
