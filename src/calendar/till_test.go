package calendar

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
)

// ut-docs#7115: the overlay-only view appointments.till and its "Take to
// till" suggestions (arch.md section 1-2, ux.md section 1-3).

var refRE = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

func tillAsk(t testing.TB, action string) Ask {
	return Ask{View: ViewTill, Action: action, Locale: "en", Now: jan14(t, 9, 50), Operator: cashier}
}

func twoLines(f *fakeStore, id string) {
	b := f.rows[id]
	b.Lines = []engine.Line{
		{SKU: "cut", Name: "Cut", Qty: 1, Amount: money.FromMinor(2500), DurationMin: 30},
		{SKU: "colour", Name: "Colour", Qty: 2, Amount: money.FromMinor(6000), DurationMin: 60},
	}
	f.rows[id] = b
}

type sugg struct {
	Type  string `json:"type"`
	Items []struct {
		Label  map[string]string `json:"label"`
		Detail map[string]string `json:"detail"`
		Effect struct {
			Add struct {
				SKU string `json:"sku"`
				Qty int    `json:"qty"`
				Ref string `json:"ref"`
			} `json:"add_to_basket"`
		} `json:"effect"`
	} `json:"items"`
}

func suggestionsOf(t testing.TB, d *Document) []sugg {
	t.Helper()
	var out []sugg
	for _, c := range d.Components {
		if c["type"] != "suggestions" {
			continue
		}
		b, _ := json.Marshal(c)
		var s sugg
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestTill_CheckedInBookingGetsOneSuggestionPerService(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 30), 90, "Zoe")
	twoLines(f, "a1")
	doc := run(t, newDeps(f), tillAsk(t, "")).Document
	ss := suggestionsOf(t, doc)
	if len(ss) != 1 || len(ss[0].Items) != 2 {
		t.Fatalf("suggestions %+v\n%s", ss, text(doc))
	}
	for i, it := range ss[0].Items {
		want := []string{"Cut", "Colour"}[i]
		sku := []string{"cut", "colour"}[i]
		ref := fmt.Sprintf("appt:a1:%d", i)
		if it.Label["literal"] != want || it.Detail["literal"] != []string{"Add to basket · 30 min", "Add to basket · 60 min"}[i] ||
			it.Effect.Add.SKU != sku || it.Effect.Add.Ref != ref || !refRE.MatchString(ref) {
			t.Errorf("item %d: %+v", i, it)
		}
		if it.Effect.Add.Qty != []int{1, 2}[i] {
			t.Errorf("item %d qty %d", i, it.Effect.Add.Qty)
		}
	}
	// heading: start time and first name only; first in the document
	has(t, doc, "Take to till: 10:30, Zoe")
	if doc.Components[0]["type"] != "text" {
		t.Fatalf("the section must come first: %v", doc.Components[0])
	}
	has(t, doc, "Each tap adds one service at the till price.")
	if n := strings.Count(text(doc), "Each tap adds one service"); n != 1 {
		t.Fatalf("notice shown %d times", n)
	}
}

// No client data in anything the till turns into a basket line, and no amount.
func TestTill_SuggestionsCarryNoClientDataOrAmount(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 30), 90, "Zoe")
	twoLines(f, "a1")
	doc := run(t, newDeps(f), tillAsk(t, "")).Document
	for _, c := range doc.Components {
		if c["type"] != "suggestions" {
			continue
		}
		b, _ := json.Marshal(c)
		s := string(b)
		for _, bad := range []string{"Zoe", "@", "2500", "6000", "25.00", "60.00", "amount", "price", "quote"} {
			if strings.Contains(s, bad) {
				t.Errorf("suggestions hold %q: %s", bad, s)
			}
		}
		if regexp.MustCompile(`\d{6,}`).MatchString(s) {
			t.Errorf("phone-like digits in %s", s)
		}
	}
}

func TestTill_OnlyCheckedInAndInServiceOwnBookings(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "bk", "st1", engine.Booked, jan14(t, 9, 0), 30, "A")
	f.add(t, "cf", "st1", engine.Confirmed, jan14(t, 9, 30), 30, "B")
	f.add(t, "cx", "st1", engine.CancelledByClient, jan14(t, 10, 0), 30, "C")
	f.add(t, "ns", "st1", engine.NoShow, jan14(t, 10, 30), 30, "D")
	f.add(t, "dn", "st1", engine.Completed, jan14(t, 11, 0), 30, "E")
	pv := f.add(t, "pv", "st2", engine.CheckedIn, jan14(t, 9, 0), 30, "F")
	pv.Source = "provider"
	f.rows["pv"] = pv
	doc := run(t, newDeps(f), tillAsk(t, "")).Document
	if s := suggestionsOf(t, doc); len(s) != 0 {
		t.Fatalf("suggestions for non-checkout bookings: %+v", s)
	}
	// booked bookings exist, nobody checked in: one hint, no heading
	has(t, doc, "Tap a visit to start it and add its services to the basket.")
	lacks(t, doc, "Take to till:")
	// in service counts
	f.add(t, "is", "st2", engine.InService, jan14(t, 9, 40), 30, "G")
	doc = run(t, newDeps(f), tillAsk(t, "")).Document
	if s := suggestionsOf(t, doc); len(s) != 1 || s[0].Items[0].Effect.Add.Ref != "appt:is:0" {
		t.Fatalf("%+v", s)
	}
	lacks(t, doc, "Tap a visit to start it")
}

func TestTill_NothingBookedShowsOnlyTheEmptyState(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	doc := run(t, newDeps(f), tillAsk(t, "")).Document
	has(t, doc, "Nothing booked today")
	lacks(t, doc, "Tap a visit to start it")
	lacks(t, doc, "Take to till")
}

// Flag off: the old overlay, byte for byte, and no trace of the feature.
func TestTill_FlagOffIsTheOldOverlay(t *testing.T) {
	f := newFake(t)
	f.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 30), 90, "Zoe")
	f.add(t, "a2", "st1", engine.Booked, jan14(t, 12, 0), 30, "Bo")
	d := newDeps(f)
	old, _ := json.Marshal(run(t, d, Ask{View: ViewToday, Locale: "en", Now: jan14(t, 9, 50)}).Document)
	till, _ := json.Marshal(run(t, d, tillAsk(t, "")).Document)
	if string(old) != string(till) {
		t.Fatalf("flag off differs:\nold  %s\ntill %s", old, till)
	}
	lacks(t, run(t, d, tillAsk(t, "")).Document, "till")
}

// The nav page appointments.today never emits suggestions, flag on or off.
func TestTill_TodayViewNeverEmitsSuggestions(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 30), 90, "Zoe")
	doc := run(t, newDeps(f), Ask{View: ViewToday, Locale: "en", Now: jan14(t, 9, 50)}).Document
	if s := suggestionsOf(t, doc); len(s) != 0 {
		t.Fatalf("%+v", s)
	}
	lacks(t, doc, "Take to till")
}

func TestTill_LimitsAndEdgeBookings(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	for i := 0; i < 4; i++ {
		f.add(t, fmt.Sprintf("c%d", i), "st1", engine.CheckedIn, jan14(t, 9+i, 0), 30, "Kim")
	}
	doc := run(t, newDeps(f), tillAsk(t, "")).Document
	if s := suggestionsOf(t, doc); len(s) != 3 {
		t.Fatalf("sections %d, want 3", len(s))
	}
	has(t, doc, "1 more checked-in visit(s). Pay or finish one to see the next.")

	// no lines: heading and a note, no buttons
	g := newFake(t)
	g.handoff = true
	b := g.add(t, "nl", "st1", engine.CheckedIn, jan14(t, 10, 0), 30, "Kim")
	b.Lines = nil
	g.rows["nl"] = b
	doc = run(t, newDeps(g), tillAsk(t, "")).Document
	if s := suggestionsOf(t, doc); len(s) != 0 {
		t.Fatal("suggestions for a booking without services")
	}
	has(t, doc, "This booking has no services to add. Complete it from the calendar.")
	has(t, doc, "Take to till: 10:00, Kim")
	lacks(t, doc, "Each tap adds one service") // no button shown, no notice

	// nine services: no buttons at all (partial = no completion)
	h := newFake(t)
	h.handoff = true
	b = h.add(t, "many", "st1", engine.CheckedIn, jan14(t, 10, 0), 30, "Kim")
	b.Lines = nil
	for i := 0; i < 9; i++ {
		b.Lines = append(b.Lines, engine.Line{SKU: fmt.Sprintf("s%d", i), Name: "S", Qty: 1, DurationMin: 5})
	}
	h.rows["many"] = b
	doc = run(t, newDeps(h), tillAsk(t, "")).Document
	if s := suggestionsOf(t, doc); len(s) != 0 {
		t.Fatal("nine services must show no buttons")
	}
	has(t, doc, "Too many services to add here. Complete it from the calendar with its receipt.")
	// eight is fine
	b.Lines = b.Lines[:8]
	h.rows["many"] = b
	if s := suggestionsOf(t, run(t, newDeps(h), tillAsk(t, "")).Document); len(s) != 1 || len(s[0].Items) != 8 {
		t.Fatalf("%+v", s)
	}
}

func TestTill_HeadingWithoutNameAndLongNames(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	long := strings.Repeat("Deep conditioning treatment ", 3)
	b := f.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 0), 30, "")
	b.Lines = []engine.Line{{SKU: "cut", Name: long, Qty: 1, DurationMin: 30}}
	f.rows["a1"] = b
	doc := run(t, newDeps(f), tillAsk(t, "")).Document
	if h := doc.Components[0]["text"].(Component)["literal"]; h != "Take to till: 10:00" {
		t.Fatalf("heading %q", h) // time only, not the walk-in label
	}
	has(t, doc, long) // not truncated
	g := newFake(t)
	g.handoff = true
	g.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 0), 30, strings.Repeat("N", 40))
	has(t, run(t, newDeps(g), tillAsk(t, "")).Document, "Take to till: 10:00, "+strings.Repeat("N", 40))
}

// Actions posted from the overlay arrive with View == ViewTill: the answer is
// the till document again, with the section for the client just checked in.
func TestTill_CheckInFromTheOverlayShowsTheSection(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "a", "st1", engine.Booked, jan14(t, 10, 0), 30, "Ana")
	ans := run(t, newDeps(f), tillAsk(t, "ci_a"))
	has(t, ans.Document, "Check in done for Ana.")
	if s := suggestionsOf(t, ans.Document); len(s) != 1 || s[0].Items[0].Effect.Add.Ref != "appt:a:0" {
		t.Fatalf("%+v", s)
	}
	// "Open calendar" works from the till view too
	ans = run(t, newDeps(f), tillAsk(t, "opencal"))
	if ans.Redirect != "/plugin/appointments" {
		t.Fatalf("%+v", ans)
	}
}

func TestTill_UnknownLocaleFallsBackToEnglishWithoutLeftRight(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 0), 30, "Zoe")
	a := tillAsk(t, "")
	a.Locale = "fa"
	doc := run(t, newDeps(f), a).Document
	has(t, doc, "Take to till: 10:00, Zoe")
	b, _ := json.Marshal(doc)
	for _, bad := range []string{"left", "right"} {
		if strings.Contains(strings.ToLower(string(b)), bad) {
			t.Errorf("document says %q: %s", bad, b)
		}
	}
}

func TestCheckDocument_Suggestions(t *testing.T) {
	good := Component{"type": "suggestions", "items": []Component{suggestionItem("Cut", "10:00", "cut", 1, "appt:a1:0")}}
	if errs := CheckDocument(Document{Version: 1, Components: []Component{good}}); len(errs) != 0 {
		t.Fatal(errs)
	}
	for name, c := range map[string]Component{
		"bad ref":   {"type": "suggestions", "items": []Component{suggestionItem("Cut", "10:00", "cut", 1, "appt a1")}},
		"empty ref": {"type": "suggestions", "items": []Component{suggestionItem("Cut", "10:00", "cut", 1, "")}},
		"no items":  {"type": "suggestions", "items": []Component{}},
		"qty 0":     {"type": "suggestions", "items": []Component{suggestionItem("Cut", "10:00", "cut", 0, "r")}},
		"no sku":    {"type": "suggestions", "items": []Component{suggestionItem("Cut", "10:00", "", 1, "r")}},
	} {
		if errs := CheckDocument(Document{Version: 1, Components: []Component{c}}); len(errs) == 0 {
			t.Errorf("%s accepted", name)
		}
	}
	many := make([]Component, 21)
	for i := range many {
		many[i] = suggestionItem("Cut", "10:00", "cut", 1, "r")
	}
	if errs := CheckDocument(Document{Version: 1, Components: []Component{{"type": "suggestions", "items": many}}}); len(errs) == 0 {
		t.Error("21 items accepted")
	}
}

// Tester (7115): the whole rendered till overlay, not only the suggestions,
// carries no amount, no contact detail and no surname. The first name appears
// only in the heading and the table, as before.
func TestTill_WholeOverlayHasNoAmountOrContact(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 30), 90, "Zoe")
	twoLines(f, "a1")
	doc := run(t, newDeps(f), tillAsk(t, "")).Document
	b, _ := json.Marshal(doc)
	s := string(b)
	for _, bad := range []string{"2500", "6000", "25.00", "60.00", "£", "@", "tel:", "phone", "email", "notes"} {
		if strings.Contains(s, bad) {
			t.Errorf("till overlay holds %q: %s", bad, s)
		}
	}
	if regexp.MustCompile(`\d{6,}`).MatchString(s) {
		t.Errorf("phone-like digits in %s", s)
	}
}
