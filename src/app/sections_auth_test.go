//go:build !wasip1

package app_test

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Tester round 2 (2026-12-17): a sign-in linked to one person has the
// calendar only (owner rule). The Waiting list and the Queue board were
// hidden from its tab bar but still opened by URL, and every queue action
// (Add walk-in, Call next, Seat, Remove) worked when posted. One role ->
// sections rule now serves the tab bar and every handler.

const notAllowed = "appointments.nav.not_allowed"

func linkedRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	seedShop(t, r)
	repo := store.New(r.db, nil, nil, "main")
	if err := repo.LinkStaff(context.Background(), store.StaffLink{ResourceID: "st1", UserID: "u2"}); err != nil {
		t.Fatal(err)
	}
	return r
}

func queueLen(t *testing.T, r *rig) int {
	t.Helper()
	q, err := store.New(r.db, nil, nil, "main").Queue(context.Background(), r.now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return len(q)
}

func TestLinkedStaff_SectionsByURLAreRefused(t *testing.T) {
	r := linkedRig(t)
	for _, tab := range []string{"waitlist", "board", "services", "team", "settings"} {
		out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash, "params": map[string]string{"tab": tab}})
		if !strings.Contains(out, notAllowed) && !strings.Contains(out, "forbidden") {
			t.Errorf("linked staff opened ?tab=%s: %s", tab, out)
		}
		for _, leak := range []string{"Call next", "call_next", "queue_add", "time_grid", `"tab":`} {
			if strings.Contains(out, leak) {
				t.Errorf("?tab=%s refusal shows %q: %s", tab, leak, out)
			}
		}
	}
	// the same sections, asked by their own view names, are refused too
	for _, view := range []string{"appointments.waitlist", "appointments.board"} {
		if out := r.send(t, "ui.view.ask", map[string]any{"view": view, "locale": "en", "operator": cash}); !strings.Contains(out, notAllowed) {
			t.Errorf("linked staff opened view %s: %s", view, out)
		}
	}
}

func TestLinkedStaff_ForgedQueueActionsAreRefused(t *testing.T) {
	r := linkedRig(t)
	// a manager puts one walk-in in the queue
	mq := r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "zw_queue_add", "locale": "en", "operator": mgr,
		"form": map[string]any{"first_name": "Omar", "service": "cut", "staff": "any"}})
	m := regexp.MustCompile(`"zw_(?:seat|drop)_([A-Za-z0-9_-]+)"`).FindStringSubmatch(mq)
	if m == nil {
		t.Fatalf("no queue row to act on: %s", mq)
	}
	tk := m[1]
	if queueLen(t, r) != 1 {
		t.Fatalf("queue before: %d", queueLen(t, r))
	}
	form := map[string]any{"first_name": "Tstw", "service": "cut", "staff": "any", "from": "09:00", "to": "17:00"}
	acts := []string{
		"zw_queue_add", "zw_call_next", "zw_call_" + tk, "zw_recall_" + tk, "zw_skip_" + tk, "zw_seat_" + tk, "zw_seatwhy_" + tk,
		"zw_drop_" + tk, "zw_wladd", "zw_wl_show", "zq_refresh",
		// the same actions with no section code, posted straight to the page
		"queue_add", "call_next", "call_" + tk, "recall_" + tk, "skip_" + tk, "seat_" + tk, "seatwhy_" + tk, "drop_" + tk,
		"wladd", "wl_show", "wlremove_x", "wlaccept_x", "wldecline_x", "k_queue_add", "k_call_next", "k_drop_" + tk,
		// manager sections
		"zsv_edit_service", "ztm_save", "zst_save",
	}
	for _, act := range acts {
		out := r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": act, "locale": "en", "operator": cash, "form": form, "row": "scut"})
		if !strings.Contains(out, notAllowed) && !strings.Contains(out, "forbidden") {
			t.Errorf("forged %s by linked staff was not refused: %s", act, out)
		}
	}
	for _, view := range []string{"appointments.waitlist", "appointments.board"} {
		for _, act := range []string{"queue_add", "call_next", "drop_" + tk, "wladd"} {
			if out := r.send(t, "ui.action.ask", map[string]any{"view": view, "action": act, "locale": "en", "operator": cash, "form": form}); !strings.Contains(out, notAllowed) {
				t.Errorf("forged %s on %s by linked staff: %s", act, view, out)
			}
		}
	}
	if n := queueLen(t, r); n != 1 {
		t.Fatalf("the queue changed under forged posts: %d entries", n)
	}
	// the calendar itself still works for them
	if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash}); !strings.Contains(out, "time_grid") {
		t.Fatalf("linked staff lost the calendar: %s", out)
	}
}

// The popup shows no shop-wide walk-in count to a linked sign-in.
func TestLinkedStaff_PopupHasNoQueueCount(t *testing.T) {
	r := linkedRig(t)
	r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "zw_queue_add", "locale": "en", "operator": mgr,
		"form": map[string]any{"first_name": "Omar", "service": "cut", "staff": "any"}})
	if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.today", "locale": "en", "operator": mgr}); !strings.Contains(out, "waiting") {
		t.Fatalf("manager popup lost the count: %s", out)
	}
	if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.today", "locale": "en", "operator": cash}); strings.Contains(out, "waiting") {
		t.Fatalf("linked popup shows the shop's queue: %s", out)
	}
}

// Everyone else keeps what they had: an unlinked cashier still runs the
// waiting list and sees the board; a manager everything.
func TestUnlinkedCashier_KeepsWaitingListAndBoard(t *testing.T) {
	r := newRig(t)
	seedShop(t, r)
	for _, tab := range []string{"waitlist", "board"} {
		if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash, "params": map[string]string{"tab": tab}}); strings.Contains(out, notAllowed) {
			t.Fatalf("unlinked cashier refused %s: %s", tab, out)
		}
	}
	out := r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "zw_queue_add", "locale": "en", "operator": cash,
		"form": map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}})
	if !strings.Contains(out, "Sam added to the queue") {
		t.Fatalf("unlinked cashier queue add: %s", out)
	}
}
