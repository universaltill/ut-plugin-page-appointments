package app

import (
	"encoding/json"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
)

// The short way writes the very text the long way writes, and takes only the
// calendar's own page (ut-docs#8351).
func TestDecorateGrid_SameTextAsDecorateAny(t *testing.T) {
	type c = calendar.Component
	below, top := c{"kind": "chips", "place": "below", "label": c{"literal": "Zoë & <Co>"}}, c{"kind": "buttons", "place": "top_start", "items": []c{{"n": 1}}}
	bar := func(gs ...c) c { return c{"type": "toolbar", "groups": gs, "title": c{"key": "k"}} }
	grid := c{"type": "month_grid", "days": []c{{"date": "2026-01-14", "today": true, "more": 27}}}
	mgr, cashier := &calendar.Operator{UserID: "u1", Role: "manager"}, &calendar.Operator{UserID: "u2", Role: "cashier"}
	for name, d := range map[string]*calendar.Document{
		"chips below":       {Version: 1, Title: c{"key": "t"}, Components: []c{bar(top, below, below), grid}},
		"nothing below":     {Version: 1, Components: []c{{"type": "notice"}, bar(top), {"type": "time_grid"}}},
		"no groups":         {Version: 1, Components: []c{bar(), grid}},
		"two bars, refresh": {Version: 1, Title: c{}, Refresh: &calendar.Refresh{EverySeconds: 5}, Components: []c{bar(below), bar(top), grid}},
	} {
		for _, op := range []*calendar.Operator{nil, mgr, cashier} {
			for i := range sections {
				want, err := decorateAny(calendar.Answer{Document: d}, &sections[i], op)
				if err != nil {
					t.Fatal(err)
				}
				got, ok := decorateGrid(calendar.Answer{Document: d}, op)
				if !ok || string(got) != string(want.(json.RawMessage)) {
					t.Fatalf("%s\n got %s (taken: %v)\nwant %s", name, got, ok, want)
				}
			}
		}
	}
	for name, a := range map[string]any{
		"no grid":    calendar.Answer{Document: &calendar.Document{Version: 1, Components: []c{bar(top)}}},
		"no toolbar": calendar.Answer{Document: &calendar.Document{Version: 1, Components: []c{grid}}},
		"redirect":   calendar.Answer{Redirect: "/plugin/appointments"},
		"admin":      map[string]any{"document": map[string]any{}},
	} {
		if out, ok := decorateGrid(a, mgr); ok {
			t.Errorf("%s was taken: %s", name, out)
		}
	}
}
