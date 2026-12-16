package admin

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/contract"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Engine v2 setup (ut-docs#8341, #8342).

// resourceKinds are the kinds a shop can pick, in form order. "staff" stays
// for 0.4/0.5 data (it books like "practitioner").
var resourceKinds = []string{engine.ResourceStaff, engine.ResourcePractitioner, engine.ResourceChair,
	engine.ResourceRoom, engine.ResourceEquipment, contract.KindOther}

// needKinds are what a service may need besides the person serving.
var needKinds = []string{engine.ResourceRoom, engine.ResourceChair, engine.ResourceEquipment}

// kindKey is the locale key that names a resource kind: a person who serves
// (practitioner) in the shop's label pack words (Barber, Stylist,
// Practitioner...; hand test round 3), the older 0.4 kind "staff" as an
// older-setup person, any other kind by its neutral name.
func kindKey(pack labels.Pack, kind string) string {
	if kind == engine.ResourcePractitioner {
		return pack.Key(labels.Practitioner)
	}
	return "appointments.admin.resources.kind." + kind
}

// kindOptions lists the kinds a resource can have. The 0.4 kind "staff" is
// offered only to a resource that already has it (new people are
// practitioners; both serve the same way).
func kindOptions(pack labels.Pack, current string) []Option {
	var out []Option
	for _, k := range resourceKinds {
		if k == engine.ResourceStaff && current != k {
			continue
		}
		out = append(out, Option{Value: k, Label: K(kindKey(pack, k))})
	}
	return out
}

func needOptions(pack labels.Pack) []Option {
	out := []Option{{Value: "", Label: K("appointments.admin.services.needs.none")}}
	for _, k := range needKinds {
		out = append(out, Option{Value: k, Label: K(kindKey(pack, k))})
	}
	return out
}

// optInt reads an optional number field: absent or empty is 0.
func (f formValues) optInt(k string) (int, error) {
	if f.str(k) == "" {
		return 0, nil
	}
	return f.intv(k)
}

// serviceTiming reads the processing gap, the finish and the extra need. A
// service with none of them stays a 0.4 service (duration + buffer, no
// segments, no requirements), so old services book exactly as before. With
// any of them the service gets segments (active, processing, active finish,
// buffer) and needs the person serving plus, optionally, a room, chair or
// equipment; DurationMin becomes the service time without the buffer.
func serviceTiming(f formValues, svc *engine.Service) error {
	proc, err := f.optInt("processing_min")
	if err != nil {
		return err
	}
	fin, err := f.optInt("finish_min")
	if err != nil {
		return err
	}
	need := f.str("needs")
	if proc < 0 || fin < 0 {
		return store.ErrInvalidInput
	}
	if need != "" {
		ok := false
		for _, k := range needKinds {
			ok = ok || k == need
		}
		if !ok {
			return store.ErrInvalidInput
		}
	}
	if proc == 0 && fin == 0 && need == "" {
		return nil
	}
	segs := []engine.Segment{{Kind: engine.SegmentActive, Min: svc.DurationMin}}
	if proc > 0 {
		segs = append(segs, engine.Segment{Kind: engine.SegmentProcessing, Min: proc})
	}
	if fin > 0 {
		segs = append(segs, engine.Segment{Kind: engine.SegmentActive, Min: fin})
	}
	if svc.BufferMin > 0 {
		segs = append(segs, engine.Segment{Kind: engine.SegmentBuffer, Min: svc.BufferMin})
	}
	svc.Segments = segs
	svc.DurationMin += proc + fin
	svc.Requires = []engine.Requirement{{Kind: engine.ResourcePractitioner}}
	if need != "" {
		svc.Requires = append(svc.Requires, engine.Requirement{Kind: need})
	}
	return nil
}

// timingText is "30+30+15" for a service with segments (buffer left out:
// it has its own column), else the duration.
func timingText(s engine.Service) string {
	if len(s.Segments) == 0 {
		return ""
	}
	var parts []string
	for _, g := range s.Segments {
		if g.Kind != engine.SegmentBuffer {
			parts = append(parts, strconv.Itoa(g.Min))
		}
	}
	return strings.Join(parts, "+")
}

func needsText(locale string, pack labels.Pack, s engine.Service) string {
	var out []string
	for _, q := range s.Requires {
		if q.Kind != engine.ResourcePractitioner && q.Kind != engine.ResourceStaff {
			out = append(out, cell(locale, kindKey(pack, q.Kind)))
		}
	}
	return strings.Join(out, ", ")
}

// serviceWarnings names every active service that can never be booked
// (hand test 2026-12-16): one stored in an older shape that needs a place but
// no person (engine.LedByPerson; saving that shape is now refused), or one
// that needs a kind no active resource has. Without this the booking form
// only said "No free time".
func serviceWarnings(locale string, pack labels.Pack, svcs []engine.Service, rs []store.ResourceRecord) []Component {
	var out []Component
	for _, s := range svcs {
		if !s.Active {
			continue
		}
		if !engine.LedByPerson(s) {
			out = append(out, Notice{Type: "notice", Level: "warn",
				Text: L(fmt.Sprintf(cell(locale, "appointments.admin.services.warn_no_person"), s.SKU))})
			continue
		}
		for _, q := range s.Requires {
			found := false
			for _, r := range rs {
				kind := r.Kind == q.Kind || (engine.IsPerson(q.Kind) && engine.IsPerson(r.Kind))
				found = found || (r.Active && kind && (len(q.ResourceIDs) == 0 || contains(q.ResourceIDs, r.ID)))
			}
			if !found {
				out = append(out, Notice{Type: "notice", Level: "warn",
					Text: L(fmt.Sprintf(cell(locale, "appointments.admin.services.warn_no_kind"), s.SKU,
						cell(locale, kindKey(pack, q.Kind))))})
			}
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func (h *Handler) saveType(ctx context.Context, f formValues) error {
	dur, err := f.optInt("duration_min")
	if err != nil {
		return err
	}
	return h.Repo.SaveType(ctx, store.TypeRecord{AppointmentType: engine.AppointmentType{
		Code: f.str("code"), Name: f.str("name"), DurationMin: dur, Online: f.flag("online")}, Active: f.flag("active")})
}

func (h *Handler) addBlock(ctx context.Context, f formValues) error {
	set, err := h.Repo.Settings(ctx)
	if err != nil {
		return err
	}
	loc, err := set.Location()
	if err != nil {
		return err
	}
	from, err := parseLocal(loc, f.str("from"))
	if err != nil {
		return err
	}
	to, err := parseLocal(loc, f.str("to"))
	if err != nil {
		return err
	}
	hrs, err := f.optInt("unlock_hours")
	if err != nil || hrs < 0 || hrs > 720 {
		return store.ErrInvalidInput
	}
	if _, err := h.Repo.Resource(ctx, f.str("resource")); err != nil {
		return err
	}
	ts, err := h.Repo.Types(ctx)
	if err != nil {
		return err
	}
	known := false
	for _, t := range ts {
		known = known || (t.Code == f.str("type") && t.Active)
	}
	if !known {
		return store.ErrInvalidInput
	}
	unlock := hrs * 60
	if unlock == 0 {
		unlock = engine.DefaultUnlockBeforeMin
	}
	_, err = h.Repo.AddBlock(ctx, engine.ProtectedBlock{ResourceID: f.str("resource"), Type: f.str("type"),
		Start: from, End: to, UnlockBeforeMin: unlock})
	return err
}

// blockHorizon is how far ahead the page lists protected times;
// maxBlockRows bounds the list and its remove select.
const (
	blockHorizon = 30 * 24 * time.Hour
	maxBlockRows = 100
)

func (h *Handler) typesDoc(ctx context.Context, locale string) (Document, error) {
	ts, err := h.Repo.Types(ctx)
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
	loc, err := set.Location()
	if err != nil {
		return Document{}, err
	}
	now := h.Repo.Now()
	bs, err := h.Repo.Blocks(ctx, now.Add(-24*time.Hour), now.Add(blockHorizon))
	tooMany := errors.Is(err, store.ErrTooMany)
	if err != nil && !tooMany {
		return Document{}, err
	}
	if len(bs) > maxBlockRows { // a select holds at most 100 options
		bs, tooMany = bs[:maxBlockRows], true
	}
	names := map[string]string{}
	for _, r := range rs {
		names[r.ID] = r.DisplayName
	}
	typeName := map[string]string{}
	cs := []Component{paragraph("appointments.admin.types.intro")}
	if len(ts) == 0 {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.types.empty")})
	} else {
		rows := make([][]any, len(ts))
		for i, t := range ts {
			typeName[t.Code] = t.Name
			rows[i] = []any{t.Code, t.Name, t.DurationMin,
				cell(locale, yesNo(t.Online, "appointments.admin.types.yes", "appointments.admin.types.no")),
				cell(locale, yesNo(t.Active, "appointments.admin.resources.status.active", "appointments.admin.resources.status.inactive"))}
		}
		cs = append(cs, table([]Column{
			{K("appointments.admin.types.col.code"), "text"}, {K("appointments.admin.types.col.name"), "text"},
			{K("appointments.admin.types.col.duration"), "number"}, {K("appointments.admin.types.col.online"), "text"},
			{K("appointments.admin.types.col.status"), "text"},
		}, rows))
	}
	cs = append(cs, heading("appointments.admin.types.form"), form(ActSaveType, "appointments.admin.save",
		Field{Name: "code", Label: K("appointments.admin.types.field.code"), Kind: "text", Required: true},
		Field{Name: "name", Label: K("appointments.admin.types.field.name"), Kind: "text", Required: true},
		Field{Name: "duration_min", Label: K("appointments.admin.types.field.duration"), Kind: "number", Value: "0"},
		Field{Name: "online", Label: K("appointments.admin.types.field.online"), Kind: "toggle", Value: false},
		Field{Name: "active", Label: K("appointments.admin.types.field.active"), Kind: "toggle", Value: true},
	))
	cs = append(cs, heading("appointments.admin.blocks.title"), paragraph("appointments.admin.blocks.intro"))
	if tooMany {
		cs = append(cs, notice("info", "appointments.admin.blocks.too_many"))
	}
	if len(bs) == 0 && !tooMany {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.blocks.empty")})
	} else if len(bs) > 0 {
		rows := make([][]any, len(bs))
		opts := make([]Option, len(bs))
		for i, b := range bs {
			tn := typeName[b.Type]
			if tn == "" {
				tn = b.Type
			}
			rows[i] = []any{names[b.ResourceID], tn, b.Start.In(loc).Format(dtLayout), b.End.In(loc).Format(dtLayout), b.UnlockBeforeMin / 60}
			opts[i] = Option{Value: b.ID, Label: L(names[b.ResourceID] + " " + b.Start.In(loc).Format(dtLayout))}
		}
		cs = append(cs, table([]Column{
			{K("appointments.admin.blocks.col.resource"), "text"}, {K("appointments.admin.blocks.col.type"), "text"},
			{K("appointments.admin.blocks.col.from"), "text"}, {K("appointments.admin.blocks.col.to"), "text"},
			{K("appointments.admin.blocks.col.unlock"), "number"},
		}, rows), form(ActRemoveBlock, "appointments.admin.blocks.remove_submit",
			Field{Name: "entry", Label: K("appointments.admin.blocks.field.entry"), Kind: "select", Options: opts, Required: true}))
	}
	var typeOpts []Option
	for _, t := range ts {
		if t.Active {
			typeOpts = append(typeOpts, Option{Value: t.Code, Label: L(t.Name)})
		}
	}
	if len(rs) > 0 && len(typeOpts) > 0 {
		cs = append(cs, heading("appointments.admin.blocks.add"), paragraph("appointments.admin.timeoff.format_hint"),
			form(ActAddBlock, "appointments.admin.blocks.add_submit",
				Field{Name: "resource", Label: K("appointments.admin.blocks.col.resource"), Kind: "select", Options: resourceOptions(rs, false), Required: true},
				Field{Name: "type", Label: K("appointments.admin.blocks.col.type"), Kind: "select", Options: typeOpts, Required: true},
				Field{Name: "from", Label: K("appointments.admin.blocks.col.from"), Kind: "text", Required: true},
				Field{Name: "to", Label: K("appointments.admin.blocks.col.to"), Kind: "text", Required: true},
				Field{Name: "unlock_hours", Label: K("appointments.admin.blocks.field.unlock"), Kind: "number", Value: "24"},
			))
	}
	return newDoc(kTitleTypes, cs...), nil
}
