package calendar

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// The booking panel, Apple Calendar style (owner 2026-12-16, "these buttons
// are so ugly"): a header with the person's colour dot, the name, a muted
// "service · length" and a status chip (the service is now an icon row,
// panel_polish_test.go); rows without bullets; ONE primary
// action for the state plus a compact secondary row; every destructive step
// in a More menu (red only on its confirm step; erasing the name has its own
// confirm page); a round close on the grid, Escape too.
func TestPanel_HeaderActionsMenuClose(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 30, "Mia")
	a := ask("calopen_d_20260114_all", jan14(t, 8, 0), manager, nil)
	a.Row = "bb1"
	d := run(t, newDeps(f), a).Document
	var head, acts, rows Component
	for _, c := range d.Components {
		switch c["type"] {
		case "heading":
			if head == nil {
				head = c
			}
		case "actions":
			acts = c
		case "list":
			rows = c
		case "button":
			t.Errorf("a loose button is left in the panel: %v", c["action"])
		}
	}
	if head == nil || lit(head["text"]) != "Mia" || head["subtitle"] != nil || head["tone"] != 1 || lit(head["chip"]) != "Booked" {
		t.Fatalf("header %v", head)
	}
	if rows == nil || rows["plain"] != true {
		t.Fatalf("rows %v", rows)
	}
	if acts == nil {
		t.Fatal("no action row")
	}
	items := acts["items"].([]Component)
	if items[0]["action"] != "k_begin_b1" || items[0]["style"] != "primary" {
		t.Fatalf("primary %v", items[0])
	}
	prim := 0
	var row []string
	for _, it := range items {
		if it["style"] == "primary" {
			prim++
		}
		row = append(row, it["action"].(string))
	}
	if prim != 1 || !strings.Contains(strings.Join(row, ","), "k_move_b1") {
		t.Fatalf("row %v", row)
	}
	var menu []string
	for _, it := range acts["menu"].(Component)["items"].([]Component) {
		menu = append(menu, it["action"].(string))
	}
	m := strings.Join(menu, ",")
	// (erasing the name joins the menu when the store can erase: desk_test)
	for _, want := range []string{"k_do_checkin_b1", "k_ask_cancelc_b1", "k_ask_cancels_b1"} {
		if !strings.Contains(m, want) {
			t.Fatalf("menu %s lacks %s", m, want)
		}
	}
	g := gridOf(t, d)
	if c, _ := g["close_action"].(Component); c == nil || c["action"] != "cal_d_20260114_all" {
		t.Fatalf("close_action %v", g["close_action"])
	}
	// the confirm step stays red; erasing has its own page
	er := run(t, newDeps(f), ask("erasecheck_b1", jan14(t, 8, 0), manager, nil)).Document
	if !hasAction(er, "erase_b1") {
		t.Fatal("no erase confirm")
	}
}

// The standalone booking page (opened outside the grid) keeps its Back.
func TestPanel_StandalonePageKeepsBack(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 30, "Mia")
	d := run(t, newDeps(f), ask("open_b1", jan14(t, 8, 0), manager, nil)).Document
	if !hasAction(d, "day_20260114") || !hasAction(d, "begin_b1") || !hasAction(d, "do_checkin_b1") {
		t.Fatalf("page actions %v", actionsOf(d))
	}
}
