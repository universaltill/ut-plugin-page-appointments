package calendar

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/universaltill/ut-plugin-page-appointments/src/flat"
	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// View names the plugin registers (manifest entries, wired by the host slice).
const (
	ViewDay   = "appointments.day"
	ViewToday = "appointments.today"
	// ViewTill is the sell-screen overlay with the "Take to till" suggestions
	// (ut-docs#7115). Core accepts suggestions only when a view is opened over
	// the sell screen and the ask carries no hint, so the overlay button opens
	// this view and the nav page (ViewToday) never emits suggestions.
	ViewTill = "appointments.till"
)

// Component is one view-document component. The view format refuses unknown
// fields, so builders below are the only place that spells them.
type Component = flat.Map

// Document is a v1 view document.
type Document struct {
	Version    int         `json:"version"`
	Title      Component   `json:"title,omitempty"`
	Refresh    *Refresh    `json:"refresh,omitempty"`
	Components []Component `json:"components"`
}

// Refresh asks the till to re-ask the view every EverySeconds seconds while
// it is on screen (3..60; an unchanged document is answered 204 by core and
// nothing redraws). Core's G2 seam (ADR-0121 section 7 amendment, local core
// work 2026-12-15, not released): a till without it refuses the document, so
// only the queue board sets it, and only when the shop turned it on.
type Refresh struct {
	EverySeconds int `json:"every_s"`
}

// Refresh limits of the view format.
const (
	minRefreshS = 3
	maxRefreshS = 60
)

// Answer is the plugin's reply to a view or action ask: a document or a
// redirect to one of the plugin's own routes, never both.
type Answer struct {
	Document *Document `json:"document,omitempty"`
	Redirect string    `json:"redirect,omitempty"`
}

// MarshalJSON keeps the wire shape {"document":…} / {"redirect":…}.
func (a Answer) MarshalJSON() ([]byte, error) {
	if (a.Document == nil) == (a.Redirect == "") {
		return nil, fmt.Errorf("answer needs exactly one of document or redirect")
	}
	type plain Answer
	return json.Marshal(plain(a))
}

// Key is a text from the plugin's own locale bundle.
func Key(k string) Component { return Component{"key": k} }

// Lit is a text shown as typed (the till escapes it).
func Lit(s string) Component { return Component{"literal": s} }

func heading(t Component) Component { return Component{"type": "heading", "text": t} }
func para(t Component) Component    { return Component{"type": "text", "text": t} }
func notice(level string, t Component) Component {
	return Component{"type": "notice", "level": level, "text": t}
}
func button(action string, label Component, style string) Component {
	return Component{"type": "button", "action": action, "label": label, "style": style}
}

// suggestionItem is one core "suggestions" entry: a service name, the start
// time, and the add_to_basket effect with the opaque per-line ref. No price,
// no client data: core prices from the catalogue and signs the button.
//
// customer, when set, is the visit's linked customer id (customers:pick):
// core puts that customer on the sale with the line when the sale has none
// (owner 2026-12-16), never replacing one the cashier chose.
func suggestionItem(label, detail, sku string, qty int, ref string, customer ...string) Component {
	add := Component{"sku": sku, "qty": qty, "ref": ref}
	if len(customer) > 0 && customer[0] != "" {
		add["customer"] = customer[0]
	}
	return Component{"label": Lit(label), "detail": Lit(detail), "effect": Component{"add_to_basket": add}}
}

// customerItem is the core suggestion that puts the visit's customer on the
// sale by itself (set_customer); core draws "On the sale" once it is.
func customerItem(label, detail, customer string) Component {
	return Component{"label": Lit(label), "detail": Lit(detail), "effect": Component{"set_customer": Component{"customer": customer}}}
}

// customerField is core's customer picker (customers:pick): value is the
// linked customer id ("" none), query prefills the search (a first name).
func customerField(name string, label Component, value, query string) Component {
	f := Component{"name": name, "label": label, "kind": "customer"}
	if value != "" {
		f["value"] = value
	}
	if query != "" && value == "" {
		f["query"] = query
	}
	return f
}

func suggestions(items ...Component) Component {
	return Component{"type": "suggestions", "items": items}
}

func list(items ...Component) Component { return Component{"type": "list", "items": items} }
func emptyState(title, body Component) Component {
	return Component{"type": "empty_state", "title": title, "body": body}
}

func table(cols []Component, kinds []string, rows [][]any) Component {
	cs := make([]Component, len(cols))
	for i := range cols {
		cs[i] = Component{"label": cols[i], "kind": kinds[i]}
	}
	if rows == nil {
		rows = [][]any{}
	}
	return Component{"type": "table", "columns": cs, "rows": rows}
}

func form(action string, submit Component, fields ...Component) Component {
	return Component{"type": "form", "action": action, "submit": submit, "fields": fields}
}

func field(name string, label Component, kind string, required bool, value any, options []Component) Component {
	f := Component{"name": name, "label": label, "kind": kind}
	if required {
		f["required"] = true
	}
	if value != nil {
		f["value"] = value
	}
	if options != nil {
		f["options"] = options
	}
	return f
}

func option(value string, label Component) Component {
	return Component{"value": value, "label": label}
}

// Limits of the view format (plugin-views.md "Limits").
const (
	maxComponents = 200
	maxString     = 4096
	maxAnswer     = 256 << 10
)

// maxSuggestions and suggestionRefRE are core's caps on a suggestions
// component (pluginview/suggestions.go): 20 items, a ref is an id, never prose.
const maxSuggestions = 20

var suggestionRefRE = lazyre.New(`^[A-Za-z0-9._:-]{1,64}$`)

var nameRE = lazyre.New(`^[a-z0-9][a-z0-9_]{0,63}$`)

// rowKeyRE is core's row-key grammar (pluginview itemIDRe).
var rowKeyRE = lazyre.New(`^[A-Za-z0-9_.-]{1,64}$`)

// CheckDocument validates a document against the parts of the view format
// this package uses, so a bad document fails a test instead of the till
// refusing it. It returns every problem found.
func CheckDocument(d Document) []string {
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if d.Version != 1 {
		add("version %d", d.Version)
	}
	if len(d.Components) > maxComponents {
		add("%d components (max %d)", len(d.Components), maxComponents)
	}
	if b, err := json.Marshal(d); err != nil || len(b) > maxAnswer {
		add("answer size %d / %v", len(b), err)
	}
	checkText := func(where string, v any) {
		c, ok := v.(Component)
		if !ok {
			add("%s: not a text", where)
			return
		}
		k, lit := c["key"], c["literal"]
		if (k == nil) == (lit == nil) {
			add("%s: need exactly one of key/literal", where)
		}
		if s, _ := lit.(string); lit != nil && (s == "" || len(s) > maxString) {
			add("%s: literal empty or too long", where)
		}
	}
	if d.Title != nil {
		checkText("title", d.Title)
	}
	if r := d.Refresh; r != nil && (r.EverySeconds < minRefreshS || r.EverySeconds > maxRefreshS) {
		add("refresh every_s %d (%d..%d)", r.EverySeconds, minRefreshS, maxRefreshS)
	}
	for i, c := range d.Components {
		w := fmt.Sprintf("component %d (%v)", i, c["type"])
		switch c["type"] {
		case "heading", "text":
			checkText(w, c["text"])
			for _, k := range []string{"subtitle", "chip"} {
				if x, ok := c[k]; ok {
					checkText(w+" "+k, x)
				}
			}
			if tn, ok := c["tone"]; ok {
				if n, _ := tn.(int); n < 0 || n > 8 {
					add("%s: tone %v", w, tn)
				}
			}
		case "actions":
			checkActions(add, checkText, w, c)
		case "notice":
			checkText(w, c["text"])
			if l := c["level"]; l != "info" && l != "warn" && l != "error" {
				add("%s: level %v", w, l)
			}
		case "list":
			items, _ := c["items"].([]Component)
			if len(items) == 0 || len(items) > 200 {
				add("%s: %d items", w, len(items))
			}
			for _, it := range items {
				checkText(w, it)
			}
			// icons: one of core's per row, plain lists only (core rule)
			if ic, ok := c["icons"]; ok {
				names, _ := ic.([]string)
				if c["plain"] != true || len(names) != len(items) {
					add("%s: icons need a plain list and one per item", w)
				}
				for _, n := range names {
					if !actionIcons[n] {
						add("%s: icon %v", w, n)
					}
				}
			}
		case "suggestions":
			items, _ := c["items"].([]Component)
			if len(items) == 0 || len(items) > maxSuggestions {
				add("%s: %d items (1..%d)", w, len(items), maxSuggestions)
			}
			for i, it := range items {
				checkText(fmt.Sprintf("%s item %d label", w, i), it["label"])
				if it["detail"] != nil {
					checkText(fmt.Sprintf("%s item %d detail", w, i), it["detail"])
				}
				eff, _ := it["effect"].(Component)
				if sc, ok := eff["set_customer"].(Component); ok {
					cid, _ := sc["customer"].(string)
					if len(eff) != 1 || len(sc) != 1 || !store.ValidCustomerRef(cid) {
						add("%s item %d: bad set_customer %v", w, i, sc)
					}
					continue
				}
				ab, _ := eff["add_to_basket"].(Component)
				sku, _ := ab["sku"].(string)
				qty, _ := ab["qty"].(int)
				ref, _ := ab["ref"].(string)
				if len(eff) != 1 || sku == "" || len(sku) > 128 || qty < 1 || qty > 999 || !suggestionRefRE.Get().MatchString(ref) {
					add("%s item %d: bad add_to_basket (sku %q qty %d ref %q)", w, i, sku, qty, ref)
				}
				if c, ok := ab["customer"]; ok {
					cid, _ := c.(string)
					if !store.ValidCustomerRef(cid) {
						add("%s item %d: bad customer %v", w, i, c)
					}
				}
			}
		case "stat_tiles":
			tiles, _ := c["tiles"].([]Component)
			if len(tiles) == 0 || len(tiles) > 24 {
				add("%s: %d tiles", w, len(tiles))
			}
			for i, tl := range tiles {
				checkText(fmt.Sprintf("%s tile %d label", w, i), tl["label"])
				switch v := tl["value"].(type) {
				case string, float64, nil:
				default:
					add("%s tile %d: value %T", w, i, v)
				}
				if len(tl) != 2 {
					add("%s tile %d: %d fields", w, i, len(tl))
				}
			}
		case "empty_state":
			checkText(w, c["title"])
		case "button":
			checkAction(add, w, c["action"])
			checkText(w, c["label"])
			if s := c["style"]; s != "primary" && s != "secondary" && s != "danger" {
				add("%s: style %v", w, s)
			}
		case "table":
			cols, _ := c["columns"].([]Component)
			rows, _ := c["rows"].([][]any)
			if len(cols) == 0 || len(cols) > 20 || rows == nil || len(rows) > 500 {
				add("%s: %d columns, rows %v", w, len(cols), rows == nil)
			}
			for ri, r := range rows {
				if len(r) != len(cols) {
					add("%s: row %d has %d cells", w, ri, len(r))
				}
			}
			// ut-docs#7468: one row button, a key per row (nil: no button).
			ra, hasRA := c["row_action"].(Component)
			keys, hasKeys := c["row_keys"].([]*string)
			if hasRA != hasKeys || (c["row_action"] != nil && !hasRA) || (c["row_keys"] != nil && !hasKeys) {
				add("%s: row_action and row_keys go together", w)
			}
			if hasRA {
				checkAction(add, w+" row_action", ra["action"])
				checkText(w+" row_action", ra["label"])
				if st := ra["style"]; st != nil && st != "secondary" && st != "" {
					add("%s: row_action style %v", w, st)
				}
				if len(keys) != len(rows) {
					add("%s: %d row_keys for %d rows", w, len(keys), len(rows))
				}
				for i, k := range keys {
					if k != nil && !rowKeyRE.Get().MatchString(*k) {
						add("%s: row key %d %q", w, i, *k)
					}
				}
			}
		case "form":
			checkAction(add, w, c["action"])
			checkText(w, c["submit"])
			fs, _ := c["fields"].([]Component)
			if len(fs) == 0 || len(fs) > 50 {
				add("%s: %d fields", w, len(fs))
			}
			seen := map[string]bool{}
			for _, f := range fs {
				n, _ := f["name"].(string)
				if !nameRE.Get().MatchString(n) || seen[n] {
					add("%s: field name %q", w, n)
				}
				seen[n] = true
				checkText(w+" field "+n, f["label"])
				switch f["kind"] {
				case "text", "number", "money", "select", "toggle":
				case "customer":
					if v, ok := f["value"]; ok {
						if cid, _ := v.(string); !store.ValidCustomerRef(cid) {
							add("%s: customer field %s value %v", w, n, v)
						}
					}
				default:
					add("%s: field kind %v", w, f["kind"])
				}
				if q, ok := f["query"]; ok {
					qs, _ := q.(string)
					if f["kind"] != "customer" || len(qs) > 100 {
						add("%s: field %s query %v", w, n, q)
					}
				}
				if _, st := f["step"]; st || f["presets"] != nil || f["min"] != nil || f["max"] != nil {
					checkStepper(add, w+" field "+n, f)
				}
				if f["kind"] == "select" {
					if os, _ := f["options"].([]Component); len(os) == 0 || len(os) > 100 {
						add("%s: select %s has %d options", w, n, len(os))
					}
				}
			}
		case "toolbar":
			checkText(w+" title", c["title"])
			gs, _ := c["groups"].([]Component)
			for gi, g := range gs {
				gw := fmt.Sprintf("%s group %d", w, gi)
				checkText(gw, g["label"])
				switch g["kind"] {
				case "segmented", "buttons", "chips":
				default:
					add("%s: kind %v", gw, g["kind"])
				}
				items, _ := g["items"].([]Component)
				for ii, it := range items {
					iw := fmt.Sprintf("%s item %d", gw, ii)
					checkText(iw, it["label"])
					_, hasP := it["params"].(map[string]string)
					if (it["action"] != nil) == hasP {
						add("%s: needs exactly one of action/params", iw)
					}
					if it["action"] != nil {
						checkAction(add, iw, it["action"])
					}
					if b, ok := it["badge"].(Component); ok {
						if l, _ := b["literal"].(string); len(l) > 8 {
							add("%s: badge %q too long", iw, l)
						}
					}
				}
			}
		case "time_grid":
			checkTimeGrid(add, w, c, checkText)
		case "month_grid":
			days, _ := c["days"].([]Component)
			if n := len(days); n < 28 || n > 42 || n%7 != 0 {
				add("%s: %d days", w, n)
			}
			for i, d := range days {
				checkText(fmt.Sprintf("%s day %d", w, i), d["label"])
				if ls, _ := d["lines"].([]Component); len(ls) > 4 {
					add("%s day %d: %d lines", w, i, len(ls))
				}
			}
		default:
			add("%s: unknown component type", w)
		}
	}
	sort.Strings(errs)
	return errs
}

func checkAction(add func(string, ...any), w string, v any) {
	if s, _ := v.(string); !nameRE.Get().MatchString(s) {
		add("%s: action name %v", w, v)
	}
}

// checkTimeGrid mirrors core's time_grid rules (pluginview/timegrid.go):
// spans on the axis, slots on the step and unique per column, keys in the
// row-key grammar, an action for keyed blocks and for slots.
func checkTimeGrid(add func(string, ...any), w string, c Component, checkText func(string, any)) {
	minutes, _ := c["minutes"].(int)
	step, _ := c["step_min"].(int)
	if minutes < 15 || minutes > 1560 || step < 5 || step > 240 {
		add("%s: minutes %d step %d", w, minutes, step)
		return
	}
	cols, _ := c["columns"].([]Component)
	if len(cols) == 0 || len(cols) > 20 {
		add("%s: %d columns", w, len(cols))
	}
	for i, col := range cols {
		checkText(fmt.Sprintf("%s column %d", w, i), col["label"])
		if ns, _ := col["notes"].([]Component); len(ns) > 3 {
			add("%s column %d: %d notes", w, i, len(ns))
		}
	}
	span := func(where string, x Component) {
		f, _ := x["from"].(int)
		t, _ := x["to"].(int)
		if f < 0 || t <= f || t > minutes {
			add("%s: span %d..%d on a %d-minute axis", where, f, t, minutes)
		}
	}
	colOK := func(where string, x Component) {
		if ci, ok := x["col"].(int); ok && (ci < 0 || ci >= len(cols)) {
			add("%s: col %d", where, ci)
		}
	}
	shades, _ := c["shades"].([]Component)
	for i, s := range shades {
		span(fmt.Sprintf("%s shade %d", w, i), s)
		colOK(fmt.Sprintf("%s shade %d", w, i), s)
	}
	blocks, _ := c["blocks"].([]Component)
	keyed := false
	for i, b := range blocks {
		bw := fmt.Sprintf("%s block %d", w, i)
		span(bw, b)
		colOK(bw, b)
		checkText(bw, b["title"])
		if tone, _ := b["tone"].(int); tone < 1 || tone > 8 {
			add("%s: tone %v", bw, b["tone"])
		}
		if r, _ := b["resizable"].(bool); r {
			if _, ok := b["key"].(string); !ok || c["resize_action"] == nil {
				add("%s: resizable needs a key and a resize_action", bw)
			}
		}
		if k, ok := b["key"].(string); ok {
			keyed = true
			if !rowKeyRE.Get().MatchString(k) {
				add("%s: key %q", bw, k)
			}
		}
		f, _ := b["from"].(int)
		t, _ := b["to"].(int)
		ls, _ := b["light_spans"].([]Component)
		if len(ls) > 4 {
			add("%s: %d light spans", bw, len(ls))
		}
		for _, l := range ls {
			lf, _ := l["from"].(int)
			lt, _ := l["to"].(int)
			if lf < f || lt > t || lt <= lf {
				add("%s: light span %d..%d outside %d..%d", bw, lf, lt, f, t)
			}
		}
	}
	if keyed && c["block_action"] == nil {
		add("%s: keyed blocks need a block_action", w)
	}
	slots, _ := c["slots"].([]Component)
	if len(slots) > 2000 {
		add("%s: %d slots", w, len(slots))
	}
	seen := map[[2]int]bool{}
	for i, s := range slots {
		sw := fmt.Sprintf("%s slot %d", w, i)
		at, _ := s["at"].(int)
		ci, _ := s["col"].(int)
		k, _ := s["key"].(string)
		if at%step != 0 || at < 0 || at+step > minutes || seen[[2]int{ci, at}] || !rowKeyRE.Get().MatchString(k) {
			add("%s: at %d col %d key %q", sw, at, ci, k)
		}
		seen[[2]int{ci, at}] = true
		colOK(sw, s)
		checkText(sw, s["label"])
	}
	if len(slots) > 0 && c["slot_action"] == nil {
		add("%s: slots need a slot_action", w)
	}
	if c["select_action"] != nil && c["slot_action"] == nil {
		add("%s: select_action needs a slot_action", w)
	}
	for _, a := range []string{"block_action", "slot_action", "resize_action", "select_action", "close_action"} {
		if x, ok := c[a].(Component); ok {
			checkAction(add, w+" "+a, x["action"])
			checkText(w+" "+a, x["label"])
		}
	}
	if n, ok := c["now"].(Component); ok {
		if at, _ := n["at"].(int); at < 0 || at > minutes {
			add("%s: now at %d", w, at)
		}
	}
}

// checkStepper mirrors core's number stepper rules (pluginview/form.go):
// a number field, a step 1..100000, min <= max, at most 8 distinct presets
// inside min..max, a whole-number value.
func checkStepper(add func(string, ...any), w string, f Component) {
	if f["kind"] != "number" {
		add("%s: a stepper on a %v field", w, f["kind"])
		return
	}
	step, _ := f["step"].(int)
	if step < 0 || step > 100000 {
		add("%s: step %d", w, step)
	}
	mn, hasMin := f["min"].(int)
	mx, hasMax := f["max"].(int)
	if hasMin && hasMax && mn > mx {
		add("%s: min %d over max %d", w, mn, mx)
	}
	ps, _ := f["presets"].([]int)
	if len(ps) > 8 {
		add("%s: %d presets", w, len(ps))
	}
	seen := map[int]bool{}
	for _, p := range ps {
		if (hasMin && p < mn) || (hasMax && p > mx) || seen[p] {
			add("%s: preset %d", w, p)
		}
		seen[p] = true
	}
	if v, ok := f["value"].(string); ok && v != "" {
		for i, r := range v {
			if !(r >= '0' && r <= '9') && !(i == 0 && r == '-') {
				add("%s: value %q is not a whole number", w, v)
				break
			}
		}
	}
}

// actionIcons mirrors core's action icon subset (pluginview/actions.go).
var actionIcons = map[string]bool{"check": true, "clock": true, "pencil": true, "x": true, "user": true,
	"receipt": true, "rotate-ccw": true, "eye-off": true, "plus": true, "arrow-left": true, "ellipsis": true, "key": true, "users": true,
	"tag": true, "banknote": true, "calendar": true, "scissors": true, "map-pin": true}

// checkActions mirrors core's actions row (ut-docs#8451): 1..4 items (0
// with a menu), at most one primary, no danger in the row, a menu of 1..8 items.
func checkActions(add func(string, ...any), checkText func(string, any), w string, c Component) {
	items, _ := c["items"].([]Component)
	_, hasMenu := c["menu"].(Component)
	if (len(items) == 0 && !hasMenu) || len(items) > 4 {
		add("%s: %d items (1..4, or 0 with a menu)", w, len(items))
	}
	prim := 0
	icon := func(x Component) {
		if ic, ok := x["icon"]; ok && !actionIcons[fmt.Sprint(ic)] {
			add("%s: icon %v", w, ic)
		}
	}
	for _, it := range items {
		checkAction(add, w, it["action"])
		checkText(w, it["label"])
		icon(it)
		switch it["style"] {
		case nil, "secondary":
		case "primary":
			prim++
		default:
			add("%s: item style %v", w, it["style"])
		}
	}
	if prim > 1 {
		add("%s: %d primary items", w, prim)
	}
	if m, ok := c["menu"].(Component); ok {
		checkText(w+" menu", m["label"])
		mi, _ := m["items"].([]Component)
		if len(mi) == 0 || len(mi) > 8 {
			add("%s: menu has %d items (1..8)", w, len(mi))
		}
		for _, it := range mi {
			checkAction(add, w+" menu", it["action"])
			checkText(w+" menu", it["label"])
			icon(it)
			if cf, ok := it["confirm"]; ok {
				c, _ := cf.(Component)
				checkText(w+" menu confirm", c["text"])
				checkText(w+" menu confirm", c["ok"])
			}
		}
	}
}
