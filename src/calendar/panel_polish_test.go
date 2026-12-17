package calendar

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// The booking popover, polished (owner 2026-12-16, shot grid-detail-1366):
// icon rows (clock: when, person: who, tag: what, banknote: price) and no
// "When:"/"Barber:" prefixes or a repeated "service · length"; ONE primary
// step for the state right under the info (Start service, then Go to sale);
// a compact secondary row (Move, Change length); the length stepper only
// when Change length is pressed; destructive steps and Mark as paid already
// in More.

func openPanel(t *testing.T, f *fakeStore, op *Operator, id string) *Document {
	t.Helper()
	a := ask("calopen_d_20260114_all", jan14(t, 8, 0), op, nil)
	a.Row = "b" + id
	return run(t, newDeps(f), a).Document
}

func panelActs(t *testing.T, d *Document) (items, menu []Component) {
	t.Helper()
	acts := compOf(t, d, "actions")
	items = acts["items"].([]Component)
	if m, ok := acts["menu"].(Component); ok {
		menu = m["items"].([]Component)
	}
	return items, menu
}

func acts(cs []Component) string {
	var out []string
	for _, c := range cs {
		out = append(out, c["action"].(string))
	}
	return strings.Join(out, ",")
}

func TestPanel_IconRowsPrimaryAndCollapsedLength(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 30, "Mia")
	d := openPanel(t, f, manager, "b1")
	head := compOf(t, d, "heading")
	if lit(head["text"]) != "Mia" || head["subtitle"] != nil || lit(head["chip"]) != "Booked" {
		t.Fatalf("header %v (the service is a row, not repeated as a subtitle)", head)
	}
	rows := compOf(t, d, "list")
	var got []string
	for _, it := range rows["items"].([]Component) {
		got = append(got, lit(it))
	}
	if strings.Join(got, "|") != "Wed 14 Jan, 10:00-10:30|Ana|Cut · 30 min|25.00" {
		t.Fatalf("rows %q", got)
	}
	if ic, _ := rows["icons"].([]string); strings.Join(ic, ",") != "clock,user,tag,banknote" || rows["plain"] != true {
		t.Fatalf("row icons %v", rows["icons"])
	}
	lacks(t, d, "When:")
	items, menu := panelActs(t, d)
	if items[0]["action"] != "k_begin_b1" || items[0]["style"] != "primary" || lit(items[0]["label"]) != "appt.cal.v.start" {
		t.Fatalf("primary %v", items[0])
	}
	if a := acts(items); a != "k_begin_b1,k_move_b1,k_lenopen_b1" {
		t.Fatalf("row %s", a)
	}
	if m := acts(menu); m != "k_do_checkin_b1,k_markpaid_b1,k_ask_cancelc_b1,k_ask_cancels_b1" {
		t.Fatalf("menu %s", m)
	}
	// the stepper is collapsed until Change length is pressed
	if formField(d, "k_len_b1", "minutes") != nil {
		t.Fatal("the length stepper is open before Change length")
	}
	// the primary sits right under the info: heading, rows, then actions
	order := []string{}
	for _, c := range d.Components {
		if c["type"] == "heading" || c["type"] == "list" || c["type"] == "actions" {
			order = append(order, c["type"].(string))
		}
	}
	if strings.Join(order, ",") != "heading,list,actions" {
		t.Fatalf("panel order %v", order)
	}
	o := run(t, newDeps(f), ask("k_lenopen_b1", jan14(t, 8, 0), manager, nil)).Document
	if lf := formField(o, "k_len_b1", "minutes"); lf == nil || lf["value"] != "30" {
		t.Fatalf("Change length did not open the stepper: %s", text(o))
	}
	oi, _ := panelActs(t, o)
	if oi[0]["action"] != "k_begin_b1" || !strings.Contains(acts(oi), "k_lenshut_b1") {
		t.Fatalf("open length row %s", acts(oi))
	}
	if gridOf(t, o)["side_panel"] != true {
		t.Fatal("Change length left the calendar")
	}
	s := run(t, newDeps(f), ask("k_lenshut_b1", jan14(t, 8, 0), manager, nil)).Document
	if formField(s, "k_len_b1", "minutes") != nil || gridOf(t, s)["side_panel"] != true {
		t.Fatal("closing the length did not fold it away")
	}
}

// Start service from the panel goes to the chair at once (booked ->
// checked in -> in service, who and when on the events) and the panel stays
// open with the next primary: Go to sale.
func TestPanel_StartServiceThenGoToSale(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 30, "Mia")
	d := run(t, newDeps(f), ask("k_begin_b1", jan14(t, 10, 2), manager, nil)).Document
	if f.rows["b1"].State != engine.InService {
		t.Fatalf("state %s", f.rows["b1"].State)
	}
	if n := len(f.events); n != 2 || f.events[1].ActorUserID != "u-mgr" || f.events[1].ToState != engine.InService {
		t.Fatalf("events %+v", f.events)
	}
	if gridOf(t, d)["side_panel"] != true {
		t.Fatal("not back on the calendar with the panel open")
	}
	has(t, d, "Started: Mia with Ana at 10:02")
	items, menu := panelActs(t, d)
	if items[0]["action"] != "k_paygo_b1" || items[0]["style"] != "primary" || lit(items[0]["label"]) != "appt.cal.v.receipt" {
		t.Fatalf("primary after start %v", items[0])
	}
	if !strings.Contains(acts(menu), "k_markpaid_b1") {
		t.Fatalf("in service menu %s", acts(menu))
	}
	// checked in: Start service is the primary, Undo check-in beside it
	f.add(t, "b2", "st2", engine.CheckedIn, jan14(t, 11, 0), 30, "Lou")
	ci, _ := panelActs(t, openPanel(t, f, manager, "b2"))
	if ci[0]["action"] != "k_begin_b2" || !strings.Contains(acts(ci), "k_do_unin_b2") {
		t.Fatalf("checked-in row %s", acts(ci))
	}
}

// Mark as paid already: a manager-only step in More, with a plain confirm and
// no receipt list. The visit is completed with no sale, the event says who
// and when and that it was marked by hand, and the panel says so too.
func TestPanel_MarkAsPaidAlready(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.InService, jan14(t, 10, 0), 30, "Mia")
	_, menu := panelActs(t, openPanel(t, f, manager, "b1"))
	var mp Component
	for _, it := range menu {
		if it["action"] == "k_markpaid_b1" {
			mp = it
		}
	}
	c, _ := mp["confirm"].(Component)
	if mp == nil || lit(c["text"]) != "appt.cal.markpaid_q" || lit(c["ok"]) != "appt.cal.markpaid" {
		t.Fatalf("menu item %v", mp)
	}
	// a cashier is never offered it, and a forged post is refused
	_, cm := panelActs(t, openPanel(t, f, cashier, "b1"))
	if strings.Contains(acts(cm), "markpaid") {
		t.Fatalf("cashier menu %s", acts(cm))
	}
	d := run(t, newDeps(f), ask("k_markpaid_b1", jan14(t, 11, 0), cashier, nil)).Document
	if f.rows["b1"].State != engine.InService || len(f.events) != 0 {
		t.Fatal("a cashier marked a visit paid")
	}
	has(t, d, "manager")
	d = run(t, newDeps(f), ask("k_markpaid_b1", jan14(t, 11, 0), manager, nil)).Document
	b := f.rows["b1"]
	if b.State != engine.Completed || b.SaleRef != "" {
		t.Fatalf("visit %s sale %q", b.State, b.SaleRef)
	}
	if len(f.events) != 1 || f.events[0].Reason != engine.ReasonMarkedPaid || f.events[0].ActorUserID != "u-mgr" || !f.events[0].At.Equal(jan14(t, 11, 0)) {
		t.Fatalf("audit event %+v", f.events)
	}
	if gridOf(t, d)["side_panel"] != true {
		t.Fatal("not back on the panel")
	}
	has(t, d, "Marked as paid by hand")
	for _, c := range d.Components {
		if c["type"] == "actions" {
			t.Fatalf("a completed visit still offers %s", acts(c["items"].([]Component)))
		}
	}
	// twice: refused, nothing written
	run(t, newDeps(f), ask("k_markpaid_b1", jan14(t, 11, 1), manager, nil))
	if len(f.events) != 1 {
		t.Fatal("marked twice")
	}
	// paid through the sale: the panel says so, without the hand mark
	f.add(t, "b2", "st2", engine.Completed, jan14(t, 12, 0), 30, "Lou")
	nb := f.rows["b2"]
	nb.SaleRef = "sale-9"
	f.rows["b2"] = nb
	p := openPanel(t, f, manager, "b2")
	has(t, p, "Paid at the till")
	lacks(t, p, "by hand")
}

type eraseStore struct{ *fakeStore }

func (eraseStore) Erase(string, string) (int, error) { return 1, nil }

// A done visit keeps only More (Erase the name, a manager's step): never a
// loose destructive button standing where the main step was.
func TestPanel_DoneVisitOnlyMore(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Completed, jan14(t, 10, 0), 30, "Mia")
	a := ask("calopen_d_20260114_all", jan14(t, 11, 0), manager, nil)
	a.Row = "bb1"
	deps := newDeps(f)
	deps.Store = eraseStore{f}
	d := run(t, deps, a).Document
	items, menu := panelActs(t, d)
	if len(items) != 0 || acts(menu) != "k_erasecheck_b1" {
		t.Fatalf("done visit row %s / menu %s", acts(items), acts(menu))
	}
}
