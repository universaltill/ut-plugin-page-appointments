package admin

import (
	"context"
	"fmt"
	"strings"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Services and who does them (part C, owner 2026-12-16: "depending on the
// service it should block the time, they can change it"; "not everyone can
// do all the services"). The Services page lists every service with its
// length; Change opens one service's screen ("Haircut · 45 min") with
// steppers. A booking keeps the length it was made with: changing a service
// only changes new bookings. Who does what is engine.Service.All /
// ResourceIDs, edited per person on the Who does what page (and per service
// with the toggles on its screen).

// lengthPresets are the quick lengths beside the length stepper.
var lengthPresets = []int{15, 30, 45, 60, 90, 120}

func intp(n int) *int { return &n }

// stepper is a whole-minute number field with -/+ 5 buttons.
func stepper(name, labelKey string, value, min int, required bool, presets []int) Field {
	return Field{Name: name, Label: K(labelKey), Kind: "number", Required: required, Value: fmt.Sprint(value),
		Step: 5, Min: intp(min), Max: intp(engine.MaxVisitMin), Presets: presets}
}

// serviceName is the catalogue name of a service, else its code.
func (h *Handler) serviceName(sku string) string {
	if h.Names != nil {
		if n, ok := h.Names(sku); ok && n != "" {
			return n
		}
	}
	return sku
}

// parts splits a service's timing into the form's fields: the first part,
// the wait (processing) after it, the last part after the wait, the buffer.
func parts(s engine.Service) (first, wait, last, buffer int) {
	if len(s.Segments) == 0 {
		return s.DurationMin, 0, 0, s.BufferMin
	}
	for i, g := range s.Segments {
		switch {
		case i == 0:
			first = g.Min
		case g.Kind == engine.SegmentProcessing:
			wait += g.Min
		case g.Kind == engine.SegmentBuffer:
			buffer += g.Min
		default:
			last += g.Min
		}
	}
	return first, wait, last, buffer
}

// serviceMinutes is the service time a booking takes (buffer left out).
func serviceMinutes(s engine.Service) int {
	segs, err := engine.ServiceSegments(s)
	if err != nil {
		return s.DurationMin
	}
	n := 0
	for _, g := range segs {
		if g.Kind != engine.SegmentBuffer {
			n += g.Min
		}
	}
	return n
}

// everyone reports whether a service is done by everyone who serves: a 0.4
// service set to All, an engine-v2 one whose person requirement lists no one.
func everyone(s engine.Service) bool {
	if len(s.Requires) == 0 {
		return s.All
	}
	for _, q := range s.Requires {
		if engine.IsPerson(q.Kind) {
			return len(q.ResourceIDs) == 0
		}
	}
	return false
}

// doneBy names who does a service: "Everyone", the names, or "" (no one).
// A 0.4 service lists any resource by id (a chair in a person-less shop).
func doneBy(locale string, s engine.Service, rs []store.ResourceRecord) string {
	if everyone(s) {
		return cell(locale, "appointments.admin.whodoes.everyone")
	}
	var ns []string
	for _, r := range rs {
		in := contains(s.ResourceIDs, r.ID)
		if len(s.Requires) > 0 {
			in = engine.IsPerson(r.Kind) && does(s, r.ID)
		}
		if r.Active && in {
			ns = append(ns, r.DisplayName)
		}
	}
	return strings.Join(ns, ", ")
}

func rowKey(s string) *string { return &s }

func (h *Handler) servicesDoc(ctx context.Context, locale, sku string) (Document, error) {
	svcs, err := h.Repo.Services(ctx)
	if err != nil {
		return Document{}, err
	}
	rs, err := h.Repo.Resources(ctx)
	if err != nil {
		return Document{}, err
	}
	set, err := h.Repo.Settings(ctx)
	if err != nil {
		return Document{}, err
	}
	pack := labels.Get(set.LabelPack)
	cs := []Component{paragraph("appointments.admin.services.intro")}
	cs = append(cs, serviceWarnings(locale, pack, svcs, rs)...)
	var cur *engine.Service
	if len(svcs) == 0 {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.services.empty.title")})
	} else {
		rows := make([][]any, len(svcs))
		keys := make([]*string, len(svcs))
		for i, s := range svcs {
			if s.SKU == sku {
				c := s
				cur = &c
			}
			_, wait, _, buf := parts(s)
			var price any
			if h.Prices != nil {
				if p, ok := h.Prices(s.SKU); ok {
					price = Money(p, set.Currency)
				}
			}
			who := doneBy(locale, s, rs)
			if who == "" {
				who = cell(locale, "appointments.admin.whodoes.no_one")
			}
			rows[i] = []any{h.serviceName(s.SKU), serviceMinutes(s), buf, wait, who, needsText(locale, pack, s),
				cell(locale, yesNo(s.Active, "appointments.admin.resources.status.active", "appointments.admin.resources.status.inactive")), price}
			if skuPattern.Get().MatchString(s.SKU) && len(s.SKU) < 64 {
				keys[i] = rowKey("s" + s.SKU)
			}
		}
		t := table([]Column{
			{K("appointments.admin.services.col.service"), "text"}, {K("appointments.admin.services.col.length"), "number"},
			{K("appointments.admin.services.col.buffer"), "number"}, {K("appointments.admin.services.col.wait"), "number"},
			{K("appointments.admin.services.col.resources"), "text"}, {K("appointments.admin.services.col.needs"), "text"},
			{K("appointments.admin.services.col.status"), "text"}, {K("appointments.admin.services.col.price"), "money"},
		}, rows)
		t.RowAction = &RowAction{Action: ActEditService, Label: K("appointments.admin.services.change"), Style: "secondary"}
		t.RowKeys = keys
		cs = append(cs, t)
	}
	// one service's screen, or the form for a new one
	first, wait, last, buf := 30, 0, 0, 0
	need, active, all := "", true, true
	code := ""
	if cur != nil {
		first, wait, last, buf = parts(*cur)
		active, all, code = cur.Active, everyone(*cur), cur.SKU
		for _, q := range cur.Requires {
			if !engine.IsPerson(q.Kind) {
				need = q.Kind
			}
		}
		cs = append(cs, Heading{Type: "heading", Text: L(fmt.Sprintf(cell(locale, "appointments.admin.services.edit_title"),
			h.serviceName(cur.SKU), serviceMinutes(*cur)))},
			notice("info", "appointments.admin.services.length_note"))
	} else {
		cs = append(cs, heading("appointments.admin.services.form"), paragraph("appointments.admin.services.price_hint"))
	}
	fields := []Field{
		{Name: "sku", Label: K("appointments.admin.services.field.sku"), Kind: "text", Required: true, Value: code},
		stepper("duration_min", "appointments.admin.services.field.duration", first, 5, true, lengthPresets),
		stepper("buffer_min", "appointments.admin.services.field.buffer", buf, 0, true, []int{0, 5, 10, 15}),
		stepper("processing_min", "appointments.admin.services.field.processing", wait, 0, false, nil),
		stepper("finish_min", "appointments.admin.services.field.finish", last, 0, false, nil),
		{Name: "needs", Label: K("appointments.admin.services.field.needs"), Kind: "select", Options: needOptions(pack), Value: need},
		{Name: "active", Label: K("appointments.admin.services.field.active"), Kind: "toggle", Value: active},
		{Name: "all_resources", Label: K("appointments.admin.services.field.all"), Kind: "toggle", Value: all},
	}
	for _, t := range resourceToggles(servers(rs)) {
		on := cur != nil && !all && contains(cur.ResourceIDs, t.id)
		fields = append(fields, Field{Name: t.field, Label: L(fmt.Sprintf(cell(locale, "appointments.admin.services.done_by"), t.label)), Kind: "toggle", Value: on})
	}
	cs = append(cs, paragraph("appointments.admin.services.timing_hint"), form(ActSaveService, "appointments.admin.save", fields...))
	return newDoc(kTitleServices, cs...), nil
}

// people are the active resources who serve, in list order.
func people(rs []store.ResourceRecord) []store.ResourceRecord {
	var out []store.ResourceRecord
	for _, r := range rs {
		if r.Active && engine.IsPerson(r.Kind) {
			out = append(out, r)
		}
	}
	return out
}

// servers are the resources a service can be "done by": people only. A
// room, chair or piece of equipment is what a service needs (the Needs
// field), never who does it; the engine books such a place as a
// requirement. Only a shop with no person at all (the 0.4 chair-only shop,
// calendar env.isWho) is served by its chairs.
func servers(rs []store.ResourceRecord) []store.ResourceRecord {
	var ppl, chairs []store.ResourceRecord
	for _, r := range rs {
		switch {
		case engine.IsPerson(r.Kind):
			ppl = append(ppl, r)
		case r.Kind == engine.ResourceChair:
			chairs = append(chairs, r)
		}
	}
	if len(ppl) > 0 {
		return ppl
	}
	return chairs
}

// does reports whether person id does the service.
func does(s engine.Service, id string) bool { return engine.DoneBy(s, id) }

// syncPerson copies who does the service (All / ResourceIDs) onto an
// engine-v2 service's person requirement, which is what the engine reads
// for such a service (engine.DoneBy).
func syncPerson(s *engine.Service) {
	for i, q := range s.Requires {
		if engine.IsPerson(q.Kind) {
			s.Requires[i].ResourceIDs = nil
			if !s.All {
				s.Requires[i].ResourceIDs = append([]string{}, s.ResourceIDs...)
			}
			return
		}
	}
}

// svcToggle is the toggle name of a service on a person's form.
func svcToggle(i int) string { return fmt.Sprintf("svc_%d", i) }

// whoDoesDoc: a grid of people (rows) by services (columns) with a tick
// where the person does the service, a warning for a service no one does,
// then one form per person: a toggle per service (on a phone, a list).
func (h *Handler) whoDoesDoc(ctx context.Context, locale string) (Document, error) {
	svcs, err := h.Repo.Services(ctx)
	if err != nil {
		return Document{}, err
	}
	rs, err := h.Repo.Resources(ctx)
	if err != nil {
		return Document{}, err
	}
	ps := people(rs)
	cs := []Component{paragraph("appointments.admin.whodoes.intro")}
	var active []engine.Service
	for _, s := range svcs {
		if s.Active {
			active = append(active, s)
		}
	}
	for _, s := range active {
		n := 0
		for _, p := range ps {
			if does(s, p.ID) {
				n++
			}
		}
		if n == 0 {
			cs = append(cs, Notice{Type: "notice", Level: "warn",
				Text: L(fmt.Sprintf(cell(locale, "appointments.admin.whodoes.warn_no_one"), h.serviceName(s.SKU)))})
		}
	}
	if len(ps) == 0 || len(active) == 0 {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.whodoes.empty")})
		return newDoc(kTitleWhoDoes, cs...), nil
	}
	cols := []Column{{K("appointments.admin.whodoes.col.person"), "text"}}
	shown := active
	if len(shown) > 19 { // a table has at most 20 columns
		shown = shown[:19]
	}
	for _, s := range shown {
		cols = append(cols, Column{L(h.serviceName(s.SKU)), "text"})
	}
	rows := make([][]any, len(ps))
	for i, p := range ps {
		row := []any{p.DisplayName}
		for _, s := range shown {
			mark := "—"
			if does(s, p.ID) {
				mark = "✓"
			}
			row = append(row, mark)
		}
		rows[i] = row
	}
	cs = append(cs, table(cols, rows), paragraph("appointments.admin.whodoes.new_person"))
	if len(active) > 45 {
		active = active[:45] // a form has at most 50 fields
	}
	for _, p := range ps {
		var fields []Field
		for i, s := range active {
			fields = append(fields, Field{Name: svcToggle(i), Label: L(h.serviceName(s.SKU)), Kind: "toggle", Value: does(s, p.ID)})
		}
		cs = append(cs, Heading{Type: "heading", Text: L(fmt.Sprintf(cell(locale, "appointments.admin.whodoes.does"), p.DisplayName))},
			Form{Type: "form", Action: ActSaveDoes + "_" + resourceToken(p.ID), Submit: K("appointments.admin.save"), Fields: fields})
	}
	return newDoc(kTitleWhoDoes, cs...), nil
}

// resourceToken is a resource id inside an action name (ids hold
// [A-Za-z0-9.-]; an action name is [a-z0-9_]): lower-case hex.
func resourceToken(id string) string { return fmt.Sprintf("%x", id) }

// saveDoes sets which active services one person does: a service the person
// is ticked for includes them, one they are not ticked for leaves them out
// (an "everyone" service becomes a list of everyone else who serves). It
// changes no booking: a booking made before keeps its person.
func (h *Handler) saveDoes(ctx context.Context, tok string, f formValues) error {
	rs, err := h.Repo.Resources(ctx)
	if err != nil {
		return err
	}
	var me *store.ResourceRecord
	for i := range rs {
		if resourceToken(rs[i].ID) == tok {
			me = &rs[i]
		}
	}
	if me == nil || !engine.IsPerson(me.Kind) {
		return store.ErrNotFound
	}
	svcs, err := h.Repo.Services(ctx)
	if err != nil {
		return err
	}
	ps := people(rs)
	i := -1
	for _, s := range svcs {
		if !s.Active {
			continue
		}
		i++
		if i >= 45 {
			break
		}
		v, posted := f.m[svcToggle(i)]
		if !posted {
			continue // the page did not offer it (a service added since)
		}
		want, _ := v.(bool)
		if want == does(s, me.ID) {
			continue
		}
		s.All = everyone(s) // an engine-v2 service with no list: everyone
		if want {
			s.ResourceIDs = append(s.ResourceIDs, me.ID)
		} else {
			if s.All {
				s.All, s.ResourceIDs = false, nil
				for _, p := range ps {
					s.ResourceIDs = append(s.ResourceIDs, p.ID)
				}
			}
			var keep []string
			for _, id := range s.ResourceIDs {
				if id != me.ID {
					keep = append(keep, id)
				}
			}
			s.ResourceIDs = keep
		}
		syncPerson(&s)
		if err := h.Repo.SaveService(ctx, s); err != nil {
			return err
		}
	}
	return nil
}
