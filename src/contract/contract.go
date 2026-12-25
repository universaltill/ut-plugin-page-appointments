// Package contract is the plugin's side of the appointment contract
// (ut-docs reference/contracts/appointment-v1.md, and the appointment-v2
// draft of ut-docs#8354): the wire shapes, version negotiation between v1
// and v2, the neutral resource kinds, and extension-field declarations with
// their sensitivity level. It is pure: no I/O, no clock, no host call.
//
// v2 is the vertical-neutral shape: person / service / practitioner / room,
// holds (every resource a visit occupies, per segment) and segments. v1 stays
// frozen as what plugin 0.4 published; ToV1 downgrades a v2 record for a v1
// reader (lead resource only, kinds staff|chair, buffer of the last line).
package contract

import (
	"errors"
	"sort"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
)

// Versions are the contract versions this plugin speaks, lowest first.
var Versions = []int{1, 2}

// Wire errors (stable codes).
var (
	ErrNoCommonVersion  = errors.New("no_common_version")
	ErrInvalidDecl      = errors.New("invalid_field_declaration")
	ErrSensitiveRefused = errors.New("sensitive_refused")
	ErrInvalidValue     = errors.New("invalid_field_value")
)

// Negotiate picks the highest version both sides speak. A reader that names
// no version is a v1 reader (everything published before v2 existed).
func Negotiate(accept []int) (int, error) {
	if len(accept) == 0 {
		return 1, nil
	}
	best := 0
	for _, a := range accept {
		for _, v := range Versions {
			if a == v && v > best {
				best = v
			}
		}
	}
	if best == 0 {
		return 0, ErrNoCommonVersion
	}
	return best, nil
}

// Neutral resource kinds of v2.
const (
	KindPractitioner = "practitioner"
	KindRoom         = "room"
	KindChair        = "chair"
	KindEquipment    = "equipment"
	KindOther        = "other"
)

// NeutralKind maps a stored kind to its v2 name: the 0.4 "staff" is a
// practitioner; an unknown or empty kind is "other".
func NeutralKind(k string) string {
	switch k {
	case engine.ResourceStaff, KindPractitioner:
		return KindPractitioner
	case KindRoom, KindChair, KindEquipment:
		return k
	}
	return KindOther
}

// V1Kind is the v1 name of a kind, or "" when v1 cannot express it (v1 knows
// staff and chair only).
func V1Kind(k string) string {
	switch NeutralKind(k) {
	case KindPractitioner:
		return "staff"
	case KindChair:
		return "chair"
	}
	return ""
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Person is who the visit is for: a first name only, and an opaque link to a
// customer record. No contact, no note (appointment-v1 section 7 stands).
type Person struct {
	FirstName   string `json:"first_name"`
	CustomerRef string `json:"customer_ref,omitempty"`
}

// Hold is one resource held for one segment, [start_utc, end_utc).
type Hold struct {
	ResourceID string `json:"resource_id"`
	Kind       string `json:"kind"`
	Segment    string `json:"segment"`
	StartUTC   string `json:"start_utc"`
	EndUTC     string `json:"end_utc"`
}

// Line is one service line with its timing snapshot.
type Line struct {
	SKU          string           `json:"sku"`
	NameSnapshot string           `json:"name_snapshot"`
	Qty          int              `json:"qty"`
	AmountMinor  int64            `json:"amount_minor"`
	DurationMin  int              `json:"duration_min"`
	BufferMin    int              `json:"buffer_min"`
	Segments     []engine.Segment `json:"segments"`
}

// Appointment is the v2 record. ResourceID is the lead resource (kept so a
// v1 reader has one); Holds is the truth for what is occupied.
type Appointment struct {
	V            int               `json:"v"`
	ID           string            `json:"id"`
	OriginTillID string            `json:"origin_till_id"`
	Source       string            `json:"source"`
	ResourceID   string            `json:"resource_id"`
	StartUTC     string            `json:"start_utc"`
	EndUTC       string            `json:"end_utc"`
	BufferMin    int               `json:"buffer_min"`
	WalkIn       bool              `json:"walk_in"`
	State        string            `json:"state"`
	Type         string            `json:"type,omitempty"`
	Person       Person            `json:"person"`
	Currency     string            `json:"currency"`
	Holds        []Hold            `json:"holds"`
	Lines        []Line            `json:"lines"`
	SupersedesID string            `json:"supersedes_id,omitempty"`
	CreatedAt    string            `json:"created_at"`
	Ext          map[string]string `json:"ext,omitempty"`
}

// FromEngine builds the v2 record of a stored appointment. A 0.4 row (no
// holds) gets its single implied hold, so a v2 reader never needs v1 rules.
// kinds maps a resource id to its stored kind; it names the kind of a hold
// that carries none (the implied hold of a 0.4 row). Unknown is "other".
func FromEngine(a engine.Appointment, firstName, currency, apptType string, kinds map[string]string) Appointment {
	out := Appointment{V: 2, ID: a.ID, OriginTillID: a.OriginTillID, Source: a.Source, ResourceID: a.ResourceID,
		StartUTC: ts(a.Start), EndUTC: ts(a.End), BufferMin: a.BufferMin, WalkIn: a.WalkIn, State: string(a.State),
		Type: apptType, Person: Person{FirstName: firstName}, Currency: currency, SupersedesID: a.SupersedesID,
		CreatedAt: ts(a.CreatedAt)}
	for _, h := range engine.HoldsOf(a) {
		k := h.Kind
		if k == "" {
			k = kinds[h.ResourceID]
		}
		out.Holds = append(out.Holds, Hold{ResourceID: h.ResourceID, Kind: NeutralKind(k), Segment: string(h.Segment),
			StartUTC: ts(h.Start), EndUTC: ts(h.End)})
	}
	for i, l := range a.Lines {
		segs := l.Segments
		if len(segs) == 0 {
			segs = []engine.Segment{{Kind: engine.SegmentActive, Min: l.DurationMin}}
			if i == len(a.Lines)-1 && l.BufferMin > 0 {
				segs = append(segs, engine.Segment{Kind: engine.SegmentBuffer, Min: l.BufferMin})
			}
		}
		out.Lines = append(out.Lines, Line{SKU: l.SKU, NameSnapshot: l.Name, Qty: l.Qty, AmountMinor: l.Amount.Minor(),
			DurationMin: l.DurationMin, BufferMin: l.BufferMin, Segments: append([]engine.Segment(nil), segs...)})
	}
	return out
}

// AppointmentV1 is the frozen v1 record (appointment-v1 section 1).
type AppointmentV1 struct {
	ID              string   `json:"id"`
	OriginTillID    string   `json:"origin_till_id"`
	Source          string   `json:"source"`
	ResourceID      string   `json:"resource_id"`
	StartUTC        string   `json:"start_utc"`
	EndUTC          string   `json:"end_utc"`
	BufferMin       int      `json:"buffer_min"`
	WalkIn          bool     `json:"walk_in"`
	State           string   `json:"state"`
	ClientFirstName string   `json:"client_first_name"`
	HasNote         bool     `json:"has_note"`
	Currency        string   `json:"currency"`
	SupersedesID    string   `json:"supersedes_id,omitempty"`
	CreatedAt       string   `json:"created_at"`
	Lines           []LineV1 `json:"lines"`
}

// LineV1 is a v1 line (no segments).
type LineV1 struct {
	SKU          string `json:"sku"`
	NameSnapshot string `json:"name_snapshot"`
	Qty          int    `json:"qty"`
	AmountMinor  int64  `json:"amount_minor"`
	DurationMin  int    `json:"duration_min"`
	BufferMin    int    `json:"buffer_min"`
}

// ToV1 downgrades a v2 record for a v1 reader: the lead resource, the first
// name as client_first_name, no holds, no segments, no type, no ext.
func ToV1(a Appointment) AppointmentV1 {
	out := AppointmentV1{ID: a.ID, OriginTillID: a.OriginTillID, Source: a.Source, ResourceID: a.ResourceID,
		StartUTC: a.StartUTC, EndUTC: a.EndUTC, BufferMin: a.BufferMin, WalkIn: a.WalkIn, State: a.State,
		ClientFirstName: a.Person.FirstName, Currency: a.Currency, SupersedesID: a.SupersedesID, CreatedAt: a.CreatedAt}
	for _, l := range a.Lines {
		out.Lines = append(out.Lines, LineV1{SKU: l.SKU, NameSnapshot: l.NameSnapshot, Qty: l.Qty, AmountMinor: l.AmountMinor,
			DurationMin: l.DurationMin, BufferMin: l.BufferMin})
	}
	return out
}

// Resource is the v2 resource.
type Resource struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Active bool   `json:"active"`
}

// FromResource builds the v2 resource.
func FromResource(r engine.Resource, label string) Resource {
	return Resource{ID: r.ID, Kind: NeutralKind(r.Kind), Label: label, Active: r.Active}
}

// ResourceV1 is the v1 resource (hours and time off travel separately).
type ResourceV1 struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
}

// DowngradeResource downgrades a resource; false when v1 cannot express its kind (a
// room or equipment is left out for a v1 reader, never shown as staff).
func DowngradeResource(r Resource) (ResourceV1, bool) {
	k := V1Kind(r.Kind)
	if k == "" {
		return ResourceV1{}, false
	}
	st := "inactive"
	if r.Active {
		st = "active"
	}
	return ResourceV1{ID: r.ID, Kind: k, DisplayName: r.Label, Status: st}, true
}

// ---- extension fields ------------------------------------------------------

// Sensitivity levels of an extension field. Only none and personal are
// accepted: health (and its ADR name "special", UK GDPR Art. 9) is refused
// for every declarer until the clinical-plugin preconditions ADR
// (ut-docs#8355) names a plugin that meets them; none does today.
const (
	SensitivityNone     = "none"
	SensitivityPersonal = "personal"
	SensitivityHealth   = "health"
	SensitivitySpecial  = "special"
)

// Entities an extension field may attach to.
var entities = map[string]bool{"service": true, "appointment": true, "person": true}

// Field types.
var fieldTypes = map[string]bool{"text": true, "number": true, "bool": true, "date": true, "choice": true}

// MaxValueRunes bounds one extension value; MaxChoices bounds a choice list.
const (
	MaxValueRunes = 200
	MaxChoices    = 20
)

// keyRE is a namespaced key: at least two dot-separated lower-case parts
// (the declarer's namespace, then the name).
var keyRE = lazyre.New(`^[a-z0-9][a-z0-9_-]*(\.[a-z0-9][a-z0-9_-]*)+$`)

// FieldDecl declares an extra field on a service, appointment or person. It
// is stored by the plugin, never as a core column.
type FieldDecl struct {
	Key         string   `json:"key"`
	Entity      string   `json:"entity"`
	Type        string   `json:"type"`
	LabelKey    string   `json:"label_key"`
	Sensitivity string   `json:"sensitivity"`
	Choices     []string `json:"choices,omitempty"`
	DeclaredBy  string   `json:"declared_by,omitempty"`
}

// ValidateDecl checks a declaration. A health or special field is
// ErrSensitiveRefused; any other fault is ErrInvalidDecl.
func ValidateDecl(d FieldDecl) error {
	switch d.Sensitivity {
	case SensitivityHealth, SensitivitySpecial:
		return ErrSensitiveRefused
	case SensitivityNone, SensitivityPersonal:
	default:
		return ErrInvalidDecl
	}
	if len(d.Key) > 80 || !keyRE.Get().MatchString(d.Key) || !entities[d.Entity] || !fieldTypes[d.Type] ||
		d.LabelKey == "" || len(d.LabelKey) > 120 {
		return ErrInvalidDecl
	}
	if d.Type == "choice" {
		if len(d.Choices) == 0 || len(d.Choices) > MaxChoices {
			return ErrInvalidDecl
		}
		for _, c := range d.Choices {
			if c == "" || utf8.RuneCountInString(c) > 40 {
				return ErrInvalidDecl
			}
		}
	} else if len(d.Choices) > 0 {
		return ErrInvalidDecl
	}
	return nil
}

// ValidateValues checks the extension values of one entity against the
// declarations: every key declared for that entity, every value of its type.
func ValidateValues(entity string, decls []FieldDecl, values map[string]string) error {
	byKey := map[string]FieldDecl{}
	for _, d := range decls {
		if d.Entity == entity {
			byKey[d.Key] = d
		}
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := values[k]
		d, ok := byKey[k]
		if !ok || utf8.RuneCountInString(v) > MaxValueRunes || ValidateDecl(d) != nil {
			return ErrInvalidValue
		}
		switch d.Type {
		case "number":
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				return ErrInvalidValue
			}
		case "bool":
			if v != "true" && v != "false" {
				return ErrInvalidValue
			}
		case "date":
			if _, err := time.Parse("2006-01-02", v); err != nil {
				return ErrInvalidValue
			}
		case "choice":
			found := false
			for _, c := range d.Choices {
				found = found || c == v
			}
			if !found {
				return ErrInvalidValue
			}
		}
	}
	return nil
}
