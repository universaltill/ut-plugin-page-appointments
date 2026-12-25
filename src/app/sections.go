package app

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/universaltill/ut-plugin-page-appointments/src/admin"
	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
	"github.com/universaltill/ut-plugin-page-appointments/src/flat"
)

// One tile (owner 2026-12-16): the plugin has one menu page, Appointments
// (view appointments.day). Its other screens are sections inside it, chosen
// by the GET param "tab" (and "sub" in Team and Settings); an action posted
// from a section carries "z<code>_" so it reaches that section's handler.
// A slim navigation toolbar heads every section, shown by role: everyone has
// Calendar, Waiting list and Queue board; managers also Services, Team and
// Settings; a sign-in linked to one person has the calendar only.

type section struct {
	tab, sub, code, view string
	manager              bool
	label                string
}

var sections = []section{
	{tab: "waitlist", code: "w", view: calendar.ViewWaitlist, label: "appointments.nav.tab.waitlist"},
	{tab: "board", code: "q", view: calendar.ViewBoard, label: "appointments.nav.tab.board"},
	{tab: "services", code: "sv", view: admin.ViewServices, manager: true, label: "appointments.nav.tab.services"},
	{tab: "team", code: "tm", view: admin.ViewWhoDoes, manager: true, label: "appointments.nav.tab.team"},
	{tab: "team", sub: "people", code: "tp", view: admin.ViewResources, manager: true, label: "appointments.admin.resources.title"},
	{tab: "team", sub: "hours", code: "th", view: admin.ViewHours, manager: true, label: "appointments.admin.hours.title"},
	{tab: "team", sub: "timeoff", code: "tt", view: admin.ViewTimeOff, manager: true, label: "appointments.admin.timeoff.title"},
	{tab: "settings", code: "st", view: admin.ViewSettings, manager: true, label: "appointments.nav.tab.settings"},
	{tab: "settings", sub: "types", code: "sy", view: admin.ViewTypes, manager: true, label: "appointments.nav.types"},
}

// pickSection resolves the section of an ask on the Appointments page and
// rewrites it to that section's own view and action. nil: the calendar.
func pickSection(p *askPayload) *section {
	if p.View != calendar.ViewDay {
		return nil
	}
	if p.Action != "" {
		if rest, ok := strings.CutPrefix(p.Action, "z"); ok {
			code, act, ok := strings.Cut(rest, "_")
			for i := range sections {
				if s := &sections[i]; ok && s.code == code && act != "" {
					p.View, p.Action = s.view, act
					return s
				}
			}
		}
		return nil
	}
	tab, sub := p.Params["tab"], p.Params["sub"]
	for i := range sections {
		if s := &sections[i]; s.tab == tab && s.sub == sub {
			p.View = s.view
			return s
		}
	}
	return nil
}

// allowed is the one role -> sections rule: the tab bar (nav) and every
// handler (handle, before any section's view or action runs) ask it. A
// manager has every section; any other sign-in the non-manager ones; a
// sign-in linked to one person has the calendar only (owner rule,
// 2026-12-16): no waiting list, no queue board. nil is the calendar.
func allowed(sec *section, mgr, linked bool) bool {
	return allowedAs(sec, mgr, linked, false)
}

// kioskUserID is core's self-order kiosk sign-in (universal-till migration
// 001 seeds user "kiosk", role cashier; a customer screen runs under it).
// The operator of a ui.* ask is the signed-in session (core
// pluginOperator), so the id is what the plugin sees.
const kioskUserID = "kiosk"

func isKiosk(op *calendar.Operator) bool { return op != nil && op.UserID == kioskUserID }

// allowedAs is allowed for one sign-in: the kiosk / customer-screen sign-in
// has the queue board only (review 2026-12-20 P5), never the calendar, a
// till popup or any other section, by URL or by a posted action.
func allowedAs(sec *section, mgr, linked, kiosk bool) bool {
	switch {
	case kiosk:
		return sec != nil && sec.view == calendar.ViewBoard
	case sec == nil:
		return true
	case linked:
		return false
	default:
		return !sec.manager || mgr
	}
}

// boardRefresh is the board's only action (calendar boardDocument). The
// kiosk's board carries no section code, so it comes back bare. Any other
// board_ name is not the board's: it is a calendar action, refused to the
// kiosk (final review 2026-12-21 S1).
const boardRefresh = "board_refresh"

// sectionOf names the section an ask belongs to by its own words when it
// came without a section code: the section's own view name, or a queue,
// waiting-list or board action posted straight to the page (a forged or
// old post). nil: the calendar.
func sectionOf(p askPayload) *section {
	byView := func(v string) *section {
		for i := range sections {
			if sections[i].view == v && sections[i].sub == "" {
				return &sections[i]
			}
		}
		return nil
	}
	if p.View == calendar.ViewWaitlist || p.View == calendar.ViewBoard {
		return byView(p.View)
	}
	if p.View != calendar.ViewDay || p.Action == "" {
		return nil
	}
	name := strings.TrimPrefix(p.Action, "k_")
	if name == boardRefresh {
		return byView(calendar.ViewBoard)
	}
	for _, q := range []string{"queue_add", "call_next", "call_", "recall_", "skip_", "seat_", "seatwhy_", "drop_", "wl"} {
		if strings.HasPrefix(name, q) {
			return byView(calendar.ViewWaitlist)
		}
	}
	return nil
}

// refusal answers a section the sign-in may not open: a plain notice and
// the way back to the calendar, nothing of the section itself.
func refusal(sec *section) any {
	k := "appointments.nav.not_allowed"
	if sec != nil && sec.manager {
		k = "appointments.admin.error.forbidden"
	}
	return map[string]any{"document": map[string]any{"version": 1, "title": key("appointments.nav.appointments"), "components": []any{
		map[string]any{"type": "notice", "level": "error", "text": key(k)},
		map[string]any{"type": "button", "action": "today", "label": key("appointments.nav.tab.calendar"), "style": "secondary"},
	}}}
}

// kioskRefusal is the kiosk sign-in's answer to anything but the board: a
// plain notice, no way into the calendar.
func kioskRefusal() any {
	return map[string]any{"document": map[string]any{"version": 1, "title": key("appointments.nav.appointments"), "components": []any{
		map[string]any{"type": "notice", "level": "error", "text": key("appointments.nav.not_allowed")},
	}}}
}

// decorate adds the section navigation on top of an answer's document and,
// inside a section, marks every action with its code. An answer without a
// document (a redirect) is left alone.
func decorate(ans any, sec *section, op *calendar.Operator, linkedOnly bool) (any, error) {
	if linkedOnly {
		return ans, nil
	}
	if out, ok := decorateGrid(ans, op); ok {
		return out, nil
	}
	return decorateAny(ans, sec, op)
}

// decorateAny is decorate for a document of any shape.
func decorateAny(ans any, sec *section, op *calendar.Operator) (any, error) {
	raw, err := json.Marshal(ans)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	doc, ok := m["document"].(map[string]any)
	if !ok {
		return ans, nil
	}
	comps, _ := doc["components"].([]any)
	for _, c := range comps {
		// an answer that is the calendar (a section action that lands on
		// it) is drawn as the calendar
		if cm, ok := c.(map[string]any); ok && (cm["type"] == "time_grid" || cm["type"] == "month_grid") {
			sec = nil
		}
	}
	if sec != nil {
		markActions(comps, "z"+sec.code+"_")
	}
	n := nav(sec, op)
	for _, c := range comps {
		// a document has at most one toolbar (core): the calendar's own
		// takes the section navigation as one more group
		if cm, ok := c.(map[string]any); ok && cm["type"] == "toolbar" {
			// the navigation is the first row under the top bar
			gs, _ := cm["groups"].([]any)
			var out []any
			placed := false
			for _, g := range gs {
				if gm, ok := g.(map[string]any); ok && gm["place"] == "below" && !placed {
					out, placed = append(out, navRows(n)...), true
				}
				out = append(out, g)
			}
			if !placed {
				out = append(out, navRows(n)...)
			}
			cm["groups"] = out
			return json.RawMessage(mustJSON(m)), nil
		}
	}
	if sec == nil {
		// a step started on the calendar (New booking, a confirm page) is
		// not a section: no navigation there
		return json.RawMessage(mustJSON(m)), nil
	}
	doc["components"] = append([]any{n}, comps...)
	return json.RawMessage(mustJSON(m)), nil
}

// decorateGrid is decorate for the calendar itself (a grid under its own
// toolbar), the big documents: the navigation goes straight into the
// document, which is written once, instead of written, read back and written
// again. That took half of the month view's time in the guest (#8351). The
// answer is the same text; false leaves it to decorate.
func decorateGrid(ans any, op *calendar.Operator) (json.RawMessage, bool) {
	a, ok := ans.(calendar.Answer)
	if !ok || a.Document == nil || a.Redirect != "" {
		return nil, false
	}
	d := a.Document
	at, grid := -1, false
	for i, c := range d.Components {
		switch c["type"] {
		case "toolbar":
			if at < 0 {
				at = i
			}
		case "time_grid", "month_grid":
			grid = true
		}
	}
	if at < 0 || !grid {
		return nil, false
	}
	gs, ok := d.Components[at]["groups"].([]calendar.Component)
	if !ok {
		return nil, false
	}
	below := slices.IndexFunc(gs, func(g calendar.Component) bool { return g["place"] == "below" })
	if below < 0 {
		below = len(gs)
	}
	var groups []any
	for i, g := range gs {
		if i == below {
			groups = append(groups, navRows(nav(nil, op))...)
		}
		groups = append(groups, g)
	}
	if below == len(gs) {
		groups = append(groups, navRows(nav(nil, op))...)
	}
	comps := slices.Clone(d.Components)
	comps[at] = maps.Clone(comps[at])
	comps[at]["groups"] = groups
	doc := map[string]any{"version": d.Version, "components": comps}
	if len(d.Title) > 0 {
		doc["title"] = d.Title
	}
	if d.Refresh != nil {
		doc["refresh"] = d.Refresh
	}
	out, err := flat.Append(nil, map[string]any{"document": doc})
	return out, err == nil
}

// markActions prefixes every posted action in the components (buttons,
// forms, toolbar items, table row actions, action rows and menus), never a
// GET link. Over-long names are left alone (the section then answers the
// calendar, a safe fallback).
func markActions(v any, prefix string) {
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			markActions(it, prefix)
		}
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok && k == "action" && s != "" && len(s)+len(prefix) <= 64 {
				x[k] = prefix + s
				continue
			}
			markActions(val, prefix)
		}
	}
}

func key(k string) map[string]any { return map[string]any{"key": k} }

// nav is the slim section navigation: the main sections, then the sub
// pages of Team or Settings. The role is read as the handler reads it
// (Operator.IsManager: no operator, sign-in off, has no role limits), so
// the bar offers exactly the sections the handler serves.
func nav(sec *section, op *calendar.Operator) map[string]any {
	mgr := op.IsManager()
	tab, sub := "", ""
	if sec != nil {
		tab, sub = sec.tab, sec.sub
	}
	item := func(label string, params map[string]string, cur bool) map[string]any {
		it := map[string]any{"label": key(label), "params": params}
		if cur {
			it["current"] = true
		}
		return it
	}
	items := []any{item("appointments.nav.tab.calendar", map[string]string{"tab": "calendar"}, tab == "")}
	for _, s := range sections {
		if s.sub != "" || !allowed(&s, mgr, false) {
			continue
		}
		items = append(items, item(s.label, map[string]string{"tab": s.tab}, s.tab == tab))
	}
	groups := []any{map[string]any{"kind": "segmented", "place": "top_start", "label": key("appointments.nav.sections"), "items": items}}
	if tab == "team" || tab == "settings" {
		var subs []any
		for _, s := range sections {
			if s.tab != tab {
				continue
			}
			lbl := s.label
			if s.sub == "" {
				lbl = "appointments.nav.sub." + tab
			}
			p := map[string]string{"tab": s.tab}
			if s.sub != "" {
				p["sub"] = s.sub
			}
			subs = append(subs, item(lbl, p, s.sub == sub))
		}
		if tab == "team" {
			subs = append(subs, map[string]any{"label": key("appt.cal.links.title"), "action": "links"})
		}
		groups = append(groups, map[string]any{"kind": "chips", "place": "below", "label": key("appointments.nav.tab." + tab), "items": subs})
	}
	title := "appointments.nav.appointments"
	for _, s := range sections {
		if s.tab == tab && s.sub == "" {
			title = s.label
		}
	}
	return map[string]any{"type": "toolbar", "title": key(title), "groups": groups}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// navRows are the navigation's groups as rows under a top bar.
func navRows(n map[string]any) []any {
	var out []any
	for _, g := range n["groups"].([]any) {
		gm := g.(map[string]any)
		gm["place"] = "below"
		out = append(out, gm)
	}
	return out
}
