package admin

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/locales"
	"github.com/universaltill/ut-plugin-page-appointments/src/board"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

func (h *Handler) build(ctx context.Context, view, locale, resource string, n *Notice) (Document, error) {
	var (
		doc Document
		err error
	)
	switch view {
	case ViewResources:
		doc, err = h.resourcesDoc(ctx, locale, resource)
	case ViewServices:
		doc, err = h.servicesDoc(ctx, locale)
	case ViewHours:
		doc, err = h.hoursDoc(ctx, locale, resource)
	case ViewTimeOff:
		doc, err = h.timeOffDoc(ctx, locale)
	case ViewSettings:
		doc, err = h.settingsDoc(ctx)
	case ViewTypes:
		doc, err = h.typesDoc(ctx, locale)
	default:
		return errDoc("appointments.admin.error.unknown"), nil
	}
	if err != nil {
		return Document{}, err
	}
	if n != nil {
		doc.Components = append([]Component{*n}, doc.Components...)
	}
	return doc, nil
}

func newDoc(titleKey string, cs ...Component) Document {
	t := K(titleKey)
	return Document{Version: 1, Title: &t, Components: cs}
}

// cell resolves a table cell, which carries plain text, through the bundle
// (the host only translates keys, not cells).
func cell(locale, key string) string { return locales.Lookup(locale, key) }

func yesNo(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

func resourceOptions(rs []store.ResourceRecord, withNew bool) []Option {
	var out []Option
	if withNew {
		out = append(out, Option{Value: newResource, Label: K("appointments.admin.resources.new")})
	}
	for _, r := range rs {
		out = append(out, Option{Value: r.ID, Label: L(r.DisplayName)})
	}
	return out
}

// pack is the shop's label pack (the words for who serves); the default
// pack when the settings cannot be read.
func (h *Handler) pack(ctx context.Context) labels.Pack {
	s, err := h.Repo.Settings(ctx)
	if err != nil {
		return labels.Get(labels.Default)
	}
	return labels.Get(s.LabelPack)
}

func (h *Handler) resourcesDoc(ctx context.Context, locale, selected string) (Document, error) {
	rs, err := h.Repo.Resources(ctx)
	if err != nil {
		return Document{}, err
	}
	pack := h.pack(ctx)
	cs := []Component{paragraph("appointments.admin.resources.intro")}
	if len(rs) == 0 {
		b := K("appointments.admin.resources.empty.body")
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.resources.empty.title"), Body: &b})
	} else {
		rows := make([][]any, len(rs))
		for i, r := range rs {
			rows[i] = []any{r.DisplayName, cell(locale, kindKey(pack, r.Kind)), cell(locale, yesNo(r.Active, "appointments.admin.resources.status.active", "appointments.admin.resources.status.inactive")), r.LogbookStaffRef}
		}
		cs = append(cs, table([]Column{
			{K("appointments.admin.resources.col.name"), "text"}, {K("appointments.admin.resources.col.kind"), "text"},
			{K("appointments.admin.resources.col.status"), "text"}, {K("appointments.admin.resources.col.logbook"), "text"},
		}, rows))
	}
	cur := store.ResourceRecord{Resource: engine.Resource{ID: newResource, Kind: engine.ResourcePractitioner, Active: true}}
	for _, r := range rs {
		if r.ID == selected {
			cur = r
		}
	}
	status := "active"
	if !cur.Active {
		status = "inactive"
	}
	cs = append(cs, heading("appointments.admin.resources.form"), paragraph("appointments.admin.resources.logbook_hint"))
	if len(rs) > 0 {
		cs = append(cs, form(ActShowResource, "appointments.admin.resources.show",
			Field{Name: "resource", Label: K("appointments.admin.resources.field.resource"), Kind: "select", Options: resourceOptions(rs, true), Value: cur.ID}))
	}
	cs = append(cs,
		form(ActSaveResource, "appointments.admin.save",
			Field{Name: "resource", Label: K("appointments.admin.resources.field.resource"), Kind: "select", Options: resourceOptions(rs, true), Value: cur.ID},
			Field{Name: "name", Label: K("appointments.admin.resources.field.name"), Kind: "text", Required: true, Value: cur.DisplayName},
			Field{Name: "kind", Label: K("appointments.admin.resources.field.kind"), Kind: "select", Value: cur.Kind, Options: kindOptions(pack, cur.Kind)},
			Field{Name: "colour", Label: K("appointments.admin.resources.field.colour"), Kind: "text", Value: cur.Colour},
			Field{Name: "status", Label: K("appointments.admin.resources.field.status"), Kind: "select", Value: status, Options: []Option{
				{"active", K("appointments.admin.resources.status.active")}, {"inactive", K("appointments.admin.resources.status.inactive")}}},
			Field{Name: "logbook_staff_ref", Label: K("appointments.admin.resources.field.logbook"), Kind: "text", Value: cur.LogbookStaffRef},
		))
	return newDoc(kTitleResources, cs...), nil
}

func (h *Handler) servicesDoc(ctx context.Context, locale string) (Document, error) {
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
	names := map[string]string{}
	for _, r := range rs {
		names[r.ID] = r.DisplayName
	}
	cs := []Component{paragraph("appointments.admin.services.intro")}
	pack := labels.Get(set.LabelPack)
	cs = append(cs, serviceWarnings(locale, pack, svcs, rs)...)
	if len(svcs) == 0 {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.services.empty.title")})
	} else {
		rows := make([][]any, len(svcs))
		for i, s := range svcs {
			who := "*"
			if !s.All {
				var ns []string
				for _, id := range s.ResourceIDs {
					ns = append(ns, names[id])
				}
				who = strings.Join(ns, ", ")
			}
			var price any
			if h.Prices != nil {
				if p, ok := h.Prices(s.SKU); ok {
					price = Money(p, set.Currency)
				}
			}
			rows[i] = []any{s.SKU, s.DurationMin, timingText(s), s.BufferMin, who, needsText(locale, pack, s), cell(locale, yesNo(s.Active, "appointments.admin.resources.status.active", "appointments.admin.resources.status.inactive")), price}
		}
		cs = append(cs, table([]Column{
			{K("appointments.admin.services.col.sku"), "text"}, {K("appointments.admin.services.col.duration"), "number"},
			{K("appointments.admin.services.col.timing"), "text"},
			{K("appointments.admin.services.col.buffer"), "number"}, {K("appointments.admin.services.col.resources"), "text"},
			{K("appointments.admin.services.col.needs"), "text"},
			{K("appointments.admin.services.col.status"), "text"}, {K("appointments.admin.services.col.price"), "money"},
		}, rows))
	}
	fields := []Field{
		{Name: "sku", Label: K("appointments.admin.services.field.sku"), Kind: "text", Required: true},
		{Name: "duration_min", Label: K("appointments.admin.services.field.duration"), Kind: "number", Required: true, Value: "30"},
		{Name: "buffer_min", Label: K("appointments.admin.services.field.buffer"), Kind: "number", Required: true, Value: "0"},
		{Name: "processing_min", Label: K("appointments.admin.services.field.processing"), Kind: "number", Value: "0"},
		{Name: "finish_min", Label: K("appointments.admin.services.field.finish"), Kind: "number", Value: "0"},
		{Name: "needs", Label: K("appointments.admin.services.field.needs"), Kind: "select", Options: needOptions(pack), Value: ""},
		{Name: "active", Label: K("appointments.admin.services.field.active"), Kind: "toggle", Value: true},
		{Name: "all_resources", Label: K("appointments.admin.services.field.all"), Kind: "toggle", Value: true},
	}
	for _, t := range resourceToggles(rs) {
		fields = append(fields, Field{Name: t.field, Label: L(t.label), Kind: "toggle"})
	}
	cs = append(cs, heading("appointments.admin.services.form"), paragraph("appointments.admin.services.price_hint"),
		paragraph("appointments.admin.services.timing_hint"),
		form(ActSaveService, "appointments.admin.save", fields...))
	return newDoc(kTitleServices, cs...), nil
}

func weekdayKey(d time.Weekday) string { return "appointments.admin.weekday." + strconv.Itoa(int(d)) }

func clock(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

func (h *Handler) hoursDoc(ctx context.Context, locale, resourceID string) (Document, error) {
	rs, err := h.Repo.Resources(ctx)
	if err != nil {
		return Document{}, err
	}
	cs := []Component{paragraph("appointments.admin.hours.intro")}
	if len(rs) == 0 {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.hours.no_resources")})
		return newDoc(kTitleHours, cs...), nil
	}
	cur := rs[0]
	for _, r := range rs {
		if r.ID == resourceID {
			cur = r
		}
	}
	pick := form(ActShowHours, "appointments.admin.hours.show",
		Field{Name: "resource", Label: K("appointments.admin.hours.field.resource"), Kind: "select", Options: resourceOptions(rs, false), Value: cur.ID})
	cs = append(cs, pick, Paragraph{Type: "text", Text: L(cur.DisplayName)})
	have := false
	for d := time.Monday; d < time.Monday+7; d++ { // Monday first
		wd := d % 7
		ws := append([]engine.Window(nil), cur.WorkingHours[wd]...)
		if len(ws) == 0 {
			continue
		}
		have = true
		cs = append(cs, heading(weekdayKey(wd)))
		rows := make([][]any, len(ws))
		for i, w := range ws {
			rows[i] = []any{clock(w.StartMin), clock(w.EndMin)}
		}
		cs = append(cs, table([]Column{{K("appointments.admin.hours.col.from"), "text"}, {K("appointments.admin.hours.col.to"), "text"}}, rows))
	}
	if !have {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.hours.empty")})
	}
	wdOpts := make([]Option, 7)
	for i := range wdOpts {
		d := time.Weekday((i + 1) % 7) // Monday first
		wdOpts[i] = Option{Value: strconv.Itoa(int(d)), Label: K(weekdayKey(d))}
	}
	cs = append(cs, heading("appointments.admin.hours.add"), form(ActAddHours, "appointments.admin.hours.add_submit",
		Field{Name: "resource", Label: K("appointments.admin.hours.field.resource"), Kind: "select", Options: resourceOptions(rs, false), Value: cur.ID},
		Field{Name: "weekday", Label: K("appointments.admin.hours.field.weekday"), Kind: "select", Options: wdOpts, Value: "1"},
		Field{Name: "start", Label: K("appointments.admin.hours.field.start"), Kind: "text", Required: true, Value: "09:00"},
		Field{Name: "end", Label: K("appointments.admin.hours.field.end"), Kind: "text", Required: true, Value: "17:00"},
	), heading("appointments.admin.hours.clear"), form(ActClearHours, "appointments.admin.hours.clear_submit",
		Field{Name: "resource", Label: K("appointments.admin.hours.field.resource"), Kind: "select", Options: resourceOptions(rs, false), Value: cur.ID},
		Field{Name: "weekday", Label: K("appointments.admin.hours.field.weekday"), Kind: "select", Options: wdOpts, Value: "1"},
	))
	cs = append(cs, timingSection(locale, rs, cur, wdOpts)...)
	return newDoc(kTitleHours, cs...), nil
}

func (h *Handler) timeOffDoc(ctx context.Context, locale string) (Document, error) {
	rs, err := h.Repo.Resources(ctx)
	if err != nil {
		return Document{}, err
	}
	tos, err := h.Repo.TimeOff(ctx, "")
	if err != nil {
		return Document{}, err
	}
	set, err := h.Repo.Settings(ctx)
	if err != nil {
		return Document{}, err
	}
	loc, err := set.Location()
	if err != nil {
		return Document{}, err
	}
	names := map[string]string{}
	for _, r := range rs {
		names[r.ID] = r.DisplayName
	}
	cs := []Component{paragraph("appointments.admin.timeoff.intro")}
	if len(tos) == 0 {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.timeoff.empty")})
	} else {
		rows := make([][]any, len(tos))
		opts := make([]Option, len(tos))
		for i, t := range tos {
			rows[i] = []any{names[t.ResourceID], t.From.In(loc).Format(dtLayout), t.To.In(loc).Format(dtLayout), cell(locale, "appointments.admin.timeoff.reason."+t.Reason)}
			opts[i] = Option{Value: t.ID, Label: L(names[t.ResourceID] + " " + t.From.In(loc).Format(dtLayout))}
		}
		cs = append(cs, table([]Column{
			{K("appointments.admin.timeoff.col.resource"), "text"}, {K("appointments.admin.timeoff.col.from"), "text"},
			{K("appointments.admin.timeoff.col.to"), "text"}, {K("appointments.admin.timeoff.col.reason"), "text"},
		}, rows), heading("appointments.admin.timeoff.remove"), form(ActRemoveTimeOff, "appointments.admin.timeoff.remove_submit",
			Field{Name: "entry", Label: K("appointments.admin.timeoff.field.entry"), Kind: "select", Options: opts, Required: true}))
	}
	if len(rs) > 0 {
		reasons := make([]Option, len(store.TimeOffReasons))
		for i, r := range store.TimeOffReasons {
			reasons[i] = Option{Value: r, Label: K("appointments.admin.timeoff.reason." + r)}
		}
		cs = append(cs, heading("appointments.admin.timeoff.add"), paragraph("appointments.admin.timeoff.format_hint"),
			form(ActAddTimeOff, "appointments.admin.timeoff.add_submit",
				Field{Name: "resource", Label: K("appointments.admin.timeoff.field.resource"), Kind: "select", Options: resourceOptions(rs, false), Required: true},
				Field{Name: "from", Label: K("appointments.admin.timeoff.field.from"), Kind: "text", Required: true},
				Field{Name: "to", Label: K("appointments.admin.timeoff.field.to"), Kind: "text", Required: true},
				Field{Name: "reason", Label: K("appointments.admin.timeoff.field.reason"), Kind: "select", Options: reasons, Value: "other"},
			))
	}
	return newDoc(kTitleTimeOff, cs...), nil
}

func (h *Handler) settingsDoc(ctx context.Context) (Document, error) {
	s, err := h.Repo.Settings(ctx)
	if err != nil {
		return Document{}, err
	}
	steps := []int{5, 10, 15, 20, 30, 60}
	opts := make([]Option, len(steps))
	for i, v := range steps {
		opts[i] = Option{Value: strconv.Itoa(v), Label: L(strconv.Itoa(v))}
	}
	num := func(n int) string { return strconv.Itoa(n) }
	var packs, names []Option
	for _, id := range labels.IDs() {
		packs = append(packs, Option{Value: id, Label: K(labels.Get(id).NameKey())})
	}
	for _, m := range board.Modes() {
		names = append(names, Option{Value: string(m), Label: K("appointments.admin.settings.board_names." + string(m))})
	}
	return newDoc(kTitleSettings,
		paragraph("appointments.admin.settings.intro"),
		paragraph("appointments.admin.settings.privacy"),
		paragraph("appointments.admin.settings.checkout_handoff_help"),
		paragraph("appointments.admin.settings.display_help"),
		paragraph("appointments.admin.settings.v2_help"),
		form(ActSaveSettings, "appointments.admin.save",
			Field{Name: "slot_step_min", Label: K("appointments.admin.settings.field.slot_step"), Kind: "select", Options: opts, Value: num(s.SlotStepMin)},
			Field{Name: "no_show_grace_min", Label: K("appointments.admin.settings.field.no_show_grace"), Kind: "number", Required: true, Value: num(s.NoShowGraceMin)},
			Field{Name: "late_cancel_hours", Label: K("appointments.admin.settings.field.late_cancel"), Kind: "number", Required: true, Value: num(s.LateCancelHours)},
			Field{Name: "overrun_min", Label: K("appointments.admin.settings.field.overrun"), Kind: "number", Required: true, Value: num(s.OverrunMin)},
			Field{Name: "allow_double_booking", Label: K("appointments.admin.settings.field.double_booking"), Kind: "toggle", Value: s.AllowDoubleBooking},
			Field{Name: "checkout_handoff", Label: K("appointments.admin.settings.field.checkout_handoff"), Kind: "toggle", Value: s.CheckoutHandoff},
			Field{Name: "retention_days", Label: K("appointments.admin.settings.field.retention"), Kind: "number", Required: true, Value: num(s.RetentionDays)},
			Field{Name: "shop_zone", Label: K("appointments.admin.settings.field.zone"), Kind: "text", Required: true, Value: s.ShopZone},
			Field{Name: "currency", Label: K("appointments.admin.settings.field.currency"), Kind: "text", Required: true, Value: s.Currency},
			Field{Name: "label_pack", Label: K("appointments.admin.settings.field.label_pack"), Kind: "select", Options: packs, Value: s.LabelPack},
			Field{Name: "board_names", Label: K("appointments.admin.settings.field.board_names"), Kind: "select", Options: names, Value: s.BoardNames},
			Field{Name: "board_refresh_s", Label: K("appointments.admin.settings.field.board_refresh"), Kind: "number", Required: true, Value: num(s.BoardRefreshS)},
			Field{Name: "offer_ttl_min", Label: K("appointments.admin.settings.field.offer_ttl"), Kind: "number", Required: true, Value: num(s.OfferTTLMin)},
			Field{Name: "online_lead_min", Label: K("appointments.admin.settings.field.online_lead"), Kind: "number", Required: true, Value: num(s.Online.LeadMin)},
			Field{Name: "online_horizon_days", Label: K("appointments.admin.settings.field.online_horizon"), Kind: "number", Required: true, Value: num(s.Online.HorizonDays)},
			Field{Name: "online_auto_confirm", Label: K("appointments.admin.settings.field.online_auto_confirm"), Kind: "toggle", Value: s.Online.AutoConfirm},
			Field{Name: "online_new_persons", Label: K("appointments.admin.settings.field.online_new_persons"), Kind: "toggle", Value: s.Online.NewPersonsOnline},
		),
	), nil
}
