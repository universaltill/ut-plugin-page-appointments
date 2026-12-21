package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Booking customers (owner 2026-12-16): the person who books is one of the
// till's customers from the moment the booking is saved; a walk-in may be
// booked by first name only and linked later; linked visits carry their
// customer onto the sale.

// custStore is the fake with customer links and core's first names.
type custStore struct {
	*fakeStore
	on    bool
	names map[string]string
	links []string // appointment ids linked, in order
}

func (c *custStore) CustomersOn() bool { return c.on }
func (c *custStore) LinkCustomer(id, ref, by string, until time.Time) error {
	b := c.rows[id]
	b.CustomerRef = ref
	c.rows[id] = b
	c.links = append(c.links, id+"="+ref)
	return nil
}
func (c *custStore) named(b Booking) Booking {
	b.CustomerName = c.names[b.CustomerRef]
	return b
}
func (c *custStore) Booking(id string) (Booking, bool, error) {
	b, ok, err := c.fakeStore.Booking(id)
	return c.named(b), ok, err
}
func (c *custStore) Bookings(from, to time.Time) ([]Booking, error) {
	bs, err := c.fakeStore.Bookings(from, to)
	for i := range bs {
		bs[i] = c.named(bs[i])
	}
	return bs, err
}

func custDeps(t *testing.T, on bool) (*custStore, Deps) {
	f := newFake(t)
	cs := &custStore{fakeStore: f, on: on, names: map[string]string{"c-ravi": "Ravi"}}
	d := newDeps(f)
	d.Store = cs
	return cs, d
}

func fieldKinds(d *Document) map[string]string {
	out := map[string]string{}
	var walk func(cs []Component)
	walk = func(cs []Component) {
		for _, c := range cs {
			if fs, ok := c["fields"].([]Component); ok {
				for _, f := range fs {
					out[f["name"].(string)] = f["kind"].(string)
				}
			}
		}
	}
	walk(d.Components)
	return out
}

func TestBookingCustomer_FieldOnBookStepOnlyWithTheGrant(t *testing.T) {
	_, d := custDeps(t, true)
	step1 := run(t, d, ask("find", now8(), cashier, createForm("st1", "cut", "2026-01-14", "", "")))
	if k := fieldKinds(step1.Document); k["customer"] != "customer" || k["first_name"] != "text" {
		t.Fatalf("step two fields = %v, want the customer picker and the walk-in name", k)
	}
	_, off := custDeps(t, false)
	step1 = run(t, off, ask("find", now8(), cashier, createForm("st1", "cut", "2026-01-14", "Ana", "")))
	if k := fieldKinds(step1.Document); k["customer"] != "" {
		t.Fatalf("without customers:pick no customer field may be drawn (core would refuse the view): %v", k)
	}
}

func TestBookingCustomer_BookLinkedFromTheStart(t *testing.T) {
	cs, d := custDeps(t, true)
	form := createForm("st1", "cut", "2026-01-14", "", iso(jan14(t, 10, 0)))
	form["customer"] = "c-ravi"
	ans := run(t, d, ask("create", now8(), cashier, form))
	has(t, ans.Document, "Booked Ravi with Ana at 10:00.")
	if len(cs.rows) != 1 {
		t.Fatal(cs.rows)
	}
	for _, b := range cs.rows {
		if b.CustomerRef != "c-ravi" || b.FirstName != "" {
			t.Fatalf("booking = ref %q name %q, want linked with no name of its own", b.CustomerRef, b.FirstName)
		}
	}
}

func TestBookingCustomer_WalkinByFirstNameOrNothingRefused(t *testing.T) {
	cs, d := custDeps(t, true)
	ans := run(t, d, ask("create", now8(), cashier, createForm("st1", "cut", "2026-01-14", "", iso(jan14(t, 10, 0)))))
	has(t, ans.Document, "Pick or add a customer, or type a walk-in's first name.")
	if len(cs.rows) != 0 {
		t.Fatal("a booking with neither a customer nor a first name was saved")
	}
	ans = run(t, d, ask("create", now8(), cashier, createForm("st1", "cut", "2026-01-14", "Tom", iso(jan14(t, 10, 0)))))
	has(t, ans.Document, "Booked Tom with Ana at 10:00.")
	bad := createForm("st1", "cut", "2026-01-14", "", iso(jan14(t, 11, 0)))
	bad["customer"] = "x' OR 1=1"
	run(t, d, ask("create", now8(), cashier, bad))
	if len(cs.rows) != 1 {
		t.Fatal("a malformed customer id was booked")
	}
}

func TestBookingCustomer_SetCustomerOnAFirstNameBooking(t *testing.T) {
	cs, d := custDeps(t, true)
	cs.add(t, "ravi1", "st1", engine.CheckedIn, jan14(t, 10, 30), 30, "Ravi")
	// the till popup asks once, with the picker searching for the first name
	vis := run(t, d, tillAsk(t, "sel_ravi1")).Document
	txt := text(vis)
	if !strings.Contains(txt, "Add a customer to this sale?") {
		t.Fatalf("unlinked visit: no prompt:\n%s", txt)
	}
	var q any
	for _, c := range vis.Components {
		if fs, ok := c["fields"].([]Component); ok && c["action"] == SetCustomerAction+"ravi1" {
			q = fs[0]["query"]
		}
	}
	if q != "Ravi" {
		t.Fatalf("picker query = %v, want the first name", q)
	}
	a := tillAsk(t, SetCustomerAction+"ravi1")
	a.Form = map[string]any{"customer": "c-ravi"}
	vis = run(t, d, a).Document
	if cs.rows["ravi1"].CustomerRef != "c-ravi" || !strings.Contains(text(vis), "Ravi is the customer of this booking.") {
		t.Fatalf("not linked: %+v\n%s", cs.rows["ravi1"], text(vis))
	}
	if strings.Contains(text(vis), "Add a customer to this sale?") {
		t.Fatal("a linked visit is never asked again")
	}
	// empty or forged posts never link
	a.Form = map[string]any{"customer": ""}
	if strings.Contains(text(run(t, d, a).Document), "is the customer") {
		t.Fatal("an empty post linked")
	}
}

// Owner 2026-12-16 (popup on the 18097 till): no red message before the
// operator acted, and "Set customer" with nothing picked says what to do on
// THIS form; the walk-in first-name wording belongs to New booking only.
func TestBookingCustomer_SetCustomerNothingPickedSaysPickOrNew(t *testing.T) {
	cs, d := custDeps(t, true)
	cs.add(t, "dan1", "st1", engine.InService, jan14(t, 12, 0), 30, "Dan")
	vis := run(t, d, tillAsk(t, "sel_dan1")).Document
	for _, c := range vis.Components {
		if c["type"] == "notice" && c["level"] == "error" {
			t.Fatalf("the popup opened with an error notice: %v", c)
		}
	}
	a := tillAsk(t, SetCustomerAction+"dan1")
	a.Form = map[string]any{"customer": ""}
	txt := text(run(t, d, a).Document)
	if !strings.Contains(txt, "Pick a customer from the list, or press New customer.") {
		t.Fatalf("empty Set customer: want the pick-or-new hint:\n%s", txt)
	}
	if strings.Contains(txt, "walk-in") {
		t.Fatalf("the Set customer form has no first-name field; never ask for one:\n%s", txt)
	}
}

// Owner 2026-12-16 hand test, calendar panel at 1366 px: core floats a form
// that comes RIGHT AFTER the panel's action row as the step that row opened
// (Change length; app.css ".pv-aside .pv-actions + form"), over the info and
// the primary button. The customer box is information about the booking, not
// an opened step: it sits with the info, above the action row.
func TestBookingCustomer_PanelCustomerBoxIsNotAfterTheActionRow(t *testing.T) {
	cs, d := custDeps(t, true)
	cs.add(t, "lee1", "st1", engine.InService, jan14(t, 14, 0), 30, "Lee")
	// the picker opens from the panel's one-line customer button (round 3)
	det := run(t, d, ask("custopen_lee1", now8(), cashier, nil)).Document
	cust, acts := -1, -1
	for i, c := range det.Components {
		if c["type"] == "actions" && acts < 0 {
			acts = i
		}
		if c["type"] == "form" && c["action"] == SetCustomerAction+"lee1" {
			cust = i
		}
	}
	if cust < 0 || acts < 0 {
		t.Fatalf("panel: customer form at %d, action row at %d; want both", cust, acts)
	}
	if cust > acts {
		t.Fatalf("customer form at %d comes after the action row at %d: core floats it over the panel", cust, acts)
	}
}

func TestBookingCustomer_LinkedVisitCarriesCustomerToTheSale(t *testing.T) {
	cs, d := custDeps(t, true)
	cs.handoff = true
	b := cs.add(t, "v1", "st1", engine.InService, jan14(t, 10, 0), 30, "")
	b.CustomerRef = "c-ravi"
	cs.rows["v1"] = b
	doc := run(t, d, tillAsk(t, "sel_v1")).Document
	var add, set int
	for _, c := range doc.Components {
		if c["type"] != "suggestions" {
			continue
		}
		for _, it := range c["items"].([]Component) {
			eff := it["effect"].(Component)
			if ab, ok := eff["add_to_basket"].(Component); ok && ab["customer"] == "c-ravi" {
				add++
			}
			if sc, ok := eff["set_customer"].(Component); ok && sc["customer"] == "c-ravi" {
				set++
			}
		}
	}
	if add != 1 || set != 1 {
		t.Fatalf("suggestions: %d add_to_basket with the customer, %d set_customer; want 1 and 1", add, set)
	}
	if strings.Contains(text(doc), "Add a customer to this sale?") {
		t.Fatal("a linked visit gets no prompt")
	}
}

func TestBookingCustomer_MoveAndLengthKeepTheCustomer(t *testing.T) {
	cs, d := custDeps(t, true)
	b := cs.add(t, "m1", "st1", engine.Booked, jan14(t, 10, 0), 30, "")
	b.CustomerRef = "c-ravi"
	cs.rows["m1"] = b
	form := map[string]any{"staff": "st2", "date": "2026-01-14", "time": iso(jan14(t, 12, 0))}
	run(t, d, ask("domove_m1", now8(), manager, form))
	moved := 0
	for id, r := range cs.rows {
		if id != "m1" && r.CustomerRef == "c-ravi" {
			moved++
		}
	}
	if moved != 1 {
		t.Fatalf("the moved row lost its customer: %+v", cs.rows)
	}
}

func TestBookingCustomer_ErasedCustomerReadsCustomer(t *testing.T) {
	cs, d := custDeps(t, true)
	b := cs.add(t, "e1", "st1", engine.Booked, jan14(t, 10, 0), 30, "")
	b.CustomerRef = "c-gone" // core has no name for it any more
	cs.rows["e1"] = b
	doc := run(t, d, ask("open_e1", now8(), manager, nil)).Document
	if !strings.Contains(text(doc), "Customer") {
		t.Fatalf("a linked booking without a name reads Customer:\n%s", text(doc))
	}
}
