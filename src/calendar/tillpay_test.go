package calendar

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
)

// Owner 2026-12-16 (sale-screen "Appointments today" popup): the rows say what
// each visit is booked for; tapping one selects it and offers Start service,
// then Add to basket (core's signed suggestions, one per service, ref
// appt:<id>:<i>), so the paid sale completes the visit.

// curStore is the fake with the optional shop currency.
type curStore struct {
	*fakeStore
	cur string
}

func (c curStore) ShopCurrency() (string, error) { return c.cur, nil }

func payDeps(f *fakeStore) Deps {
	d := newDeps(f)
	d.Store = curStore{fakeStore: f, cur: "GBP"}
	return d
}

func skinFade(f *fakeStore, id string) {
	b := f.rows[id]
	b.Lines = []engine.Line{{SKU: "skinfade", Name: "Skin fade", Qty: 1, Amount: money.FromMinor(2200), DurationMin: 30}}
	f.rows[id] = b
}

func buttonsOf(d *Document) map[string]string {
	out := map[string]string{}
	for _, c := range d.Components {
		if c["type"] == "button" {
			l, _ := c["label"].(Component)
			s, _ := l["literal"].(string)
			if s == "" {
				s, _ = l["key"].(string)
			}
			out[c["action"].(string)] = s
		}
	}
	return out
}

func TestTillPay_RowsSayWhatIsBookedAndSelect(t *testing.T) {
	f := newFake(t)
	f.add(t, "dan", "st1", engine.Booked, jan14(t, 12, 0), 30, "Dan")
	skinFade(f, "dan")
	two := f.add(t, "kim", "st2", engine.Confirmed, jan14(t, 12, 30), 45, "Kim")
	two.Lines = []engine.Line{
		{SKU: "cut", Name: "Haircut", Qty: 1, Amount: money.FromMinor(1900), DurationMin: 30},
		{SKU: "beard", Name: "Beard trim", Qty: 1, Amount: money.FromMinor(1200), DurationMin: 15},
	}
	f.rows["kim"] = two
	d := payDeps(f)
	doc := run(t, d, tillAsk(t, "")).Document
	bs := buttonsOf(doc)
	dan := bs["sel_dan"]
	for _, want := range []string{"12:00", "Dan", "Skin fade 30 min", "£22.00", "Booked"} {
		if !strings.Contains(dan, want) {
			t.Errorf("Dan's row %q lacks %q", dan, want)
		}
	}
	if kim := bs["sel_kim"]; !strings.Contains(kim, "Haircut + Beard trim 45 min") || !strings.Contains(kim, "£31.00") {
		t.Errorf("Kim's row %q: want both services, 45 min and £31.00", kim)
	}
	for _, c := range doc.Components {
		if c["type"] == "table" {
			t.Fatal("the popup is a list of rows, not a wide table")
		}
	}
	// select Dan: details and the one next step
	sel := run(t, d, tillAsk(t, "sel_dan")).Document
	has(t, sel, "Skin fade · 30 min · £22.00")
	if b := buttonsOf(sel); b["start_dan"] != "appt.cal.v.start" || b["ovback"] == "" {
		t.Fatalf("selected booked visit: want Start service and Back, got %v", b)
	}
	if s := suggestionsOf(t, sel); len(s) != 0 {
		t.Fatal("a booked visit is started before it is added to the basket")
	}
}

func TestTillPay_StartServiceRecordsWhoAndWhen(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "dan", "st1", engine.Booked, jan14(t, 12, 0), 30, "Dan")
	skinFade(f, "dan")
	d := payDeps(f)
	ans := run(t, d, tillAsk(t, "start_dan")).Document
	if got := f.rows["dan"].State; got != engine.InService {
		t.Fatalf("state %s, want in_service", got)
	}
	// booked -> checked_in -> in_service, both by the cashier, at the ask time
	if len(f.events) != 2 || f.events[0].ToState != engine.CheckedIn || f.events[1].ToState != engine.InService {
		t.Fatalf("events %+v", f.events)
	}
	for _, ev := range f.events {
		if ev.ActorUserID != "u-cash" || !ev.At.Equal(jan14(t, 9, 50)) {
			t.Errorf("event %+v: want actor u-cash at 09:50", ev)
		}
	}
	has(t, ans, "Started")
	// the answer is the visit, now with Add to basket: one item per service
	ss := suggestionsOf(t, ans)
	if len(ss) != 1 || len(ss[0].Items) != 1 {
		t.Fatalf("suggestions %+v", ss)
	}
	it := ss[0].Items[0]
	if it.Effect.Add.SKU != "skinfade" || it.Effect.Add.Ref != "appt:dan:0" || it.Effect.Add.Qty != 1 {
		t.Fatalf("item %+v", it)
	}
	if it.Label["literal"] != "Skin fade" || it.Detail["literal"] != "Add to basket · 30 min" {
		t.Fatalf("label %q detail %q", it.Label["literal"], it.Detail["literal"])
	}
	if _, ok := buttonsOf(ans)["start_dan"]; ok {
		t.Fatal("Start service offered twice")
	}
	// pressed again (stale screen): refused, nothing written
	n := len(f.events)
	has(t, run(t, d, tillAsk(t, "start_dan")).Document, "cannot be done")
	if len(f.events) != n {
		t.Fatal("a second start wrote events")
	}
}

// The ref is the same on every draw, so core's one-line-per-ref rule makes
// Add to basket idempotent per booking.
func TestTillPay_AddRefsAreStablePerBooking(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "kim", "st1", engine.InService, jan14(t, 9, 30), 45, "Kim")
	twoLines(f, "kim")
	d := payDeps(f)
	refs := func() []string {
		var out []string
		for _, s := range suggestionsOf(t, run(t, d, tillAsk(t, "sel_kim")).Document) {
			for _, it := range s.Items {
				out = append(out, it.Effect.Add.Ref)
			}
		}
		return out
	}
	a, b := refs(), refs()
	if strings.Join(a, ",") != "appt:kim:0,appt:kim:1" || strings.Join(a, ",") != strings.Join(b, ",") {
		t.Fatalf("refs %v then %v", a, b)
	}
}

func TestTillPay_PaidAndSwitchOffAndPriceChange(t *testing.T) {
	f := newFake(t)
	f.add(t, "dan", "st1", engine.InService, jan14(t, 9, 0), 30, "Dan")
	skinFade(f, "dan")
	f.services = append(f.services, ServiceInfo{Service: engine.Service{SKU: "skinfade", DurationMin: 30}, Name: "Skin fade", Price: money.FromMinor(2400)})
	d := payDeps(f)
	// switch off: no basket buttons, says how to pay instead
	sel := run(t, d, tillAsk(t, "sel_dan")).Document
	if len(suggestionsOf(t, sel)) != 0 {
		t.Fatal("switch off must not offer basket lines")
	}
	has(t, sel, "switched off in the Appointments settings")
	// the catalogue price changed since booking: said before paying
	has(t, sel, "Booked at £22.00, the till charges £24.00 for Skin fade.")
	// paid: no actions, says so
	b := f.rows["dan"]
	b.State, b.SaleRef = engine.Completed, "sale-1"
	f.rows["dan"] = b
	sel = run(t, d, tillAsk(t, "sel_dan")).Document
	has(t, sel, "Paid")
	if bs := buttonsOf(sel); len(bs) != 1 || bs["ovback"] == "" {
		t.Fatalf("paid visit buttons %v", bs)
	}
}

// Requirement 3: a linked sign-in sees and starts only its own visits; the
// self-order kiosk sign-in never starts anything.
func TestTillPay_OnlyOwnVisitsAndNoKiosk(t *testing.T) {
	f := newFake(t)
	f.add(t, "dan", "st1", engine.Booked, jan14(t, 12, 0), 30, "Dan")
	f.add(t, "lee", "st2", engine.Booked, jan14(t, 12, 0), 30, "Lee")
	d := payDeps(f)
	kiosk := tillAsk(t, "start_dan")
	kiosk.Operator = &Operator{UserID: "kiosk", Role: "cashier"}
	run(t, d, kiosk)
	if f.rows["dan"].State != engine.Booked {
		t.Fatal("the kiosk sign-in started a service")
	}
	kiosk.Action = "sel_dan"
	if _, ok := buttonsOf(run(t, d, kiosk).Document)["start_dan"]; ok {
		t.Fatal("Start service offered to the kiosk sign-in")
	}
}

func TestTillPay_PriceFormat(t *testing.T) {
	for _, c := range []struct {
		loc, cur string
		minor    int64
		want     string
	}{
		{"en", "GBP", 2200, "£22.00"},
		{"en", "EUR", 1950, "€19.50"},
		{"de", "EUR", 1950, "19,50 €"},
		{"en", "CHF", 500, "CHF 5.00"},
		{"en", "", 500, "5.00"},
	} {
		if got := priceText(c.loc, c.cur, money.FromMinor(c.minor)); got != c.want {
			t.Errorf("%s %s %d = %q, want %q", c.loc, c.cur, c.minor, got, c.want)
		}
	}
}

// The document still passes the host's checks with everything on.
func TestTillPay_DocumentsValid(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "dan", "st1", engine.InService, jan14(t, 9, 0), 30, "Dan")
	d := payDeps(f)
	for _, a := range []string{"", "sel_dan", "ovback"} {
		doc := run(t, d, tillAsk(t, a)).Document
		if errs := CheckDocument(*doc); len(errs) != 0 {
			b, _ := json.Marshal(doc)
			t.Fatalf("%s: %v\n%s", a, errs, b)
		}
	}
}

// focusStore adds the remembered "go to sale" visit to the fake.
type focusStore struct {
	curStore
	focus map[string]string
}

func (s *focusStore) TillFocus(u string) (string, error) { return s.focus[u], nil }
func (s *focusStore) SaveTillFocus(u, id string) error   { s.focus[u] = id; return nil }

// Owner 2026-12-16: Complete/Pay on the calendar goes to the sale. The panel
// posts GoToSaleAction+token: the visit is put in the chair, remembered for
// this sign-in, and the answer is a redirect to the overlay-only till page
// (core opens the sell screen with the popup on that visit, once).
func TestGoToSale_FromTheCalendar(t *testing.T) {
	f := newFake(t)
	f.handoff = true
	f.add(t, "dan", "st1", engine.Booked, jan14(t, 12, 0), 30, "Dan")
	skinFade(f, "dan")
	fs := &focusStore{curStore: curStore{fakeStore: f, cur: "GBP"}, focus: map[string]string{}}
	d := newDeps(f)
	d.Store = fs
	ans := run(t, d, ask(GoToSaleAction+"dan", jan14(t, 11, 58), cashier, nil))
	if ans.Redirect != "/plugin/appointments"+TillRouteSuffix {
		t.Fatalf("answer %+v, want the till route", ans)
	}
	if f.rows["dan"].State != engine.InService || len(f.events) != 2 || fs.focus["u-cash"] != "dan" {
		t.Fatalf("state %s events %d focus %v", f.rows["dan"].State, len(f.events), fs.focus)
	}
	// the till popup opens on Dan with Add to basket, once
	pop := run(t, d, tillAsk(t, "")).Document
	if s := suggestionsOf(t, pop); len(s) != 1 || s[0].Items[0].Effect.Add.Ref != "appt:dan:0" {
		t.Fatalf("popup %s", text(pop))
	}
	has(t, pop, "12:00 Dan")
	if fs.focus["u-cash"] != "" {
		t.Fatal("focus not cleared after the popup read it")
	}
	if _, ok := buttonsOf(run(t, d, tillAsk(t, "")).Document)["sel_dan"]; !ok {
		t.Fatal("the next draw is the list again")
	}
	// already in the chair: just goes (no new events)
	run(t, d, ask(GoToSaleAction+"dan", jan14(t, 12, 5), cashier, nil))
	if len(f.events) != 2 || fs.focus["u-cash"] != "dan" {
		t.Fatalf("events %d focus %v", len(f.events), fs.focus)
	}
	// paid: stays on the calendar and says so
	b := f.rows["dan"]
	b.State, b.SaleRef = engine.Completed, "sale-1"
	f.rows["dan"] = b
	ans = run(t, d, ask(GoToSaleAction+"dan", jan14(t, 12, 40), cashier, nil))
	if ans.Redirect != "" {
		t.Fatal("a paid visit went to the sale again")
	}
	has(t, ans.Document, "Paid. This visit is done.")
	// another person's visit for a linked sign-in, or the kiosk: refused
	k := ask(GoToSaleAction+"dan", jan14(t, 12, 40), &Operator{UserID: "kiosk", Role: "cashier"}, nil)
	b.State = engine.Booked
	f.rows["dan"] = b
	if run(t, d, k).Redirect != "" || f.rows["dan"].State != engine.Booked {
		t.Fatal("the kiosk sign-in went to the sale")
	}
}
