package admin

import (
	"context"
	"fmt"
	"strconv"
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
		doc, err = h.servicesDoc(ctx, locale, resource)
	case ViewWhoDoes:
		doc, err = h.whoDoesDoc(ctx, locale)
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
		cs = append(cs, hoursRows(cur, wd, ws)...)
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

// selfCutoffs are the choices for how late a client may change an online
// booking, in minutes before the visit; -1 = clients must contact the shop.
var selfCutoffs = []struct {
	min int
	key string
}{{0, "start"}, {120, "h2"}, {240, "h4"}, {720, "h12"}, {1440, "h24"}, {2880, "h48"}, {-1, "never"}}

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
	cutoff := store.DefaultSelfCutoffMin
	if s.SelfCutoffMin != nil {
		cutoff = *s.SelfCutoffMin
	}
	cutoffs := []Option{}
	known := false
	for _, c := range selfCutoffs {
		cutoffs = append(cutoffs, Option{Value: num(c.min), Label: K("appointments.admin.settings.self_cutoff." + c.key)})
		known = known || c.min == cutoff
	}
	if !known {
		cutoffs = append(cutoffs, Option{Value: num(cutoff), Label: L(num(cutoff))})
	}
	cs := []Component{
		paragraph("appointments.admin.settings.intro"),
		paragraph("appointments.admin.settings.privacy"),
		paragraph("appointments.admin.settings.checkout_handoff_help"),
		paragraph("appointments.admin.settings.display_help"),
		paragraph("appointments.admin.settings.online_help"),
	}
	// The shop's public booking page, as text to copy (ut-docs#8637): the
	// cloud sends the link once it has the shop's first availability.
	if h.OnlinePage != nil {
		if link := h.OnlinePage(); link != "" {
			cs = append(cs, paragraph("appointments.admin.settings.online_page"), Paragraph{Type: "text", Text: L(link)})
		}
	}
	if h.UploadRefused != nil && h.UploadRefused() != "" {
		cs = append(cs, notice("warning", "appointments.admin.settings.online_refused"))
	}
	fields := []Field{
		{Name: "slot_step_min", Label: K("appointments.admin.settings.field.slot_step"), Kind: "select", Options: opts, Value: num(s.SlotStepMin)},
		{Name: "no_show_grace_min", Label: K("appointments.admin.settings.field.no_show_grace"), Kind: "number", Required: true, Value: num(s.NoShowGraceMin)},
		{Name: "late_cancel_hours", Label: K("appointments.admin.settings.field.late_cancel"), Kind: "number", Required: true, Value: num(s.LateCancelHours)},
		{Name: "overrun_min", Label: K("appointments.admin.settings.field.overrun"), Kind: "number", Required: true, Value: num(s.OverrunMin)},
		{Name: "allow_double_booking", Label: K("appointments.admin.settings.field.double_booking"), Kind: "toggle", Value: s.AllowDoubleBooking},
		{Name: "checkout_handoff", Label: K("appointments.admin.settings.field.checkout_handoff"), Kind: "toggle", Value: s.CheckoutHandoff},
		{Name: "retention_days", Label: K("appointments.admin.settings.field.retention"), Kind: "number", Required: true, Value: num(s.RetentionDays)},
		{Name: "shop_zone", Label: K("appointments.admin.settings.field.zone"), Kind: "text", Required: true, Value: s.ShopZone},
		{Name: "currency", Label: K("appointments.admin.settings.field.currency"), Kind: "text", Required: true, Value: s.Currency},
		{Name: "label_pack", Label: K("appointments.admin.settings.field.label_pack"), Kind: "select", Options: packs, Value: s.LabelPack},
		{Name: "board_names", Label: K("appointments.admin.settings.field.board_names"), Kind: "select", Options: names, Value: s.BoardNames},
		{Name: "board_refresh_s", Label: K("appointments.admin.settings.field.board_refresh"), Kind: "number", Required: true, Value: num(s.BoardRefreshS)},
		{Name: "offer_ttl_min", Label: K("appointments.admin.settings.field.offer_ttl"), Kind: "number", Required: true, Value: num(s.OfferTTLMin)},
		{Name: "online_lead_min", Label: K("appointments.admin.settings.field.online_lead"), Kind: "number", Required: true, Value: num(s.Online.LeadMin)},
		{Name: "online_horizon_days", Label: K("appointments.admin.settings.field.online_horizon"), Kind: "number", Required: true, Value: num(s.Online.HorizonDays)},
	}
	if h.CloudTakes != nil && h.CloudTakes("self_cutoff_min") {
		fields = append(fields, Field{Name: "online_self_cutoff", Label: K("appointments.admin.settings.field.self_cutoff"), Kind: "select", Options: cutoffs, Value: num(cutoff)})
	}
	cs = append(cs, form(ActSaveSettings, "appointments.admin.save", fields...))
	return newDoc(kTitleSettings, cs...), nil
}
