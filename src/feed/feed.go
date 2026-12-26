// Package feed builds feed P (ADR-0267 section 4, ut-docs#8637): the one JSON
// snapshot the cloud booking host needs to offer times online. It is exactly
// ut-cloud internal/bookinghost.Projection (shared contract of 2026-12-23,
// section A); the cloud decodes it strictly, so no field is added here
// without the cloud knowing it first.
//
// What it carries: the people who serve (id, label, kind), their weekly
// hours, the services (name, price, lengths, who does them), the online
// policy, every interval a person cannot be booked and, since ut-docs#8692,
// the cloud's own ids of online bookings the till no longer holds
// (released). What it never carries: a client's name, an id of the till's
// own (a desk booking, a moved row), a reason for time off, a note.
//
// Pure: no clock, no I/O; the same input gives the same bytes whatever the
// order of resources, services and bookings.
package feed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
)

// Name is the snapshot name in the manifest's cloud_records block.
const Name = "availability"

// Bounds of the contract (ut-cloud bookinghost.Normalize holds the same).
const (
	MaxBytes       = 256 << 10
	MaxResources   = 50
	MaxServices    = 200
	MaxBusy        = 4000
	MaxHours       = 400
	MaxLabelBytes  = 64
	MaxNameBytes   = 80
	MaxKindBytes   = 24
	MaxVisitMin    = 12 * 60
	MaxPriceMinor  = 100000000
	MinStepMin     = 5
	MaxStepMin     = 120
	MaxLeadMin     = 20160
	MaxCutoffMin   = 20160
	DefaultHorizon = 60
	MaxHorizon     = 180
	// MaxReleased bounds the released list (ut-cloud bookinghost.MaxReleased).
	MaxReleased = 500
	// maxBusyLen keeps one interval under the cloud's 31-day limit.
	maxBusyLen = 30 * 24 * time.Hour
)

// Online modes (ADR-0267 section 5).
const (
	ModeRequest = "request"
	ModeInstant = "instant"
	ModePause   = "pause"
)

// Policy defaults sent explicitly (the cloud reads 0 as the same values).
const (
	RequestTTLMin      = 120
	InstantMaxAgeHours = 24
	InstantMinLeadMin  = 180
)

// ErrNothingToOffer: the shop has no one who serves with an id the cloud
// accepts, so there is no snapshot to send (the cloud wants 1 to 50).
var ErrNothingToOffer = errors.New("feed: no resource that serves")

// ErrTooLarge: the snapshot is over MaxBytes even at a one-day horizon.
var ErrTooLarge = errors.New("feed: snapshot over 256 KiB")

var idRe = lazyre.New(`^[A-Za-z0-9._:-]{1,64}$`)

// cloudIDRe is the cloud's booking id: 32 lowercase hex (ut-cloud
// bookinghost.ValidKey). The cloud refuses a whole snapshot for one id of
// another shape, so nothing else is ever listed.
var cloudIDRe = lazyre.New(`^[0-9a-f]{32}$`)

// released keeps the ids of the cloud's shape, each once, in the given
// order, at most MaxReleased. nil when there is none.
func released(ids []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		if len(out) == MaxReleased {
			break
		}
		if cloudIDRe.Get().MatchString(id) && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// Policy is the shop's online booking policy.
type Policy struct {
	Mode               string `json:"mode"`
	StepMin            int    `json:"step_min"`
	LeadMin            int    `json:"lead_min"`
	HorizonDays        int    `json:"horizon_days"`
	RequestTTLMin      int    `json:"request_ttl_min"`
	InstantMaxAgeHours int    `json:"instant_max_age_hours"`
	InstantMinLeadMin  int    `json:"instant_min_lead_min"`
	// SelfCutoffMin: how long before the visit a client may still cancel or
	// move it online; -1 = never (ut-docs#8351). Absent while the shop set
	// none: the cloud then uses its own default, and one that does not know
	// the field would refuse the whole snapshot.
	SelfCutoffMin *int `json:"self_cutoff_min,omitempty"`
	// SpecialCategory: the shop's clients' details may reveal health data
	// (the clinic pack). The cloud then gives no client link and imports no
	// client list. Absent otherwise: a cloud that does not know the field
	// refuses the whole snapshot, which closes such a shop, not others.
	SpecialCategory bool `json:"special_category,omitempty"`
}

// ResourceRow is one person who serves. Only the label is ever shown.
type ResourceRow struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Kind   string `json:"kind"`
	Active bool   `json:"active"`
}

// HoursRow is one working window on a weekday (0 = Sunday, shop zone),
// "15:04" local clock times.
type HoursRow struct {
	ResourceID string `json:"resource_id"`
	Weekday    int    `json:"weekday"`
	Start      string `json:"start"`
	End        string `json:"end"`
}

// ServiceRow is one service offered online.
type ServiceRow struct {
	SKU           string   `json:"sku"`
	Name          string   `json:"name"`
	PriceMinor    int64    `json:"price_minor"`
	Currency      string   `json:"currency"`
	ActiveMin     int      `json:"active_min"`
	ProcessingMin int      `json:"processing_min"`
	BufferMin     int      `json:"buffer_min"`
	ResourceIDs   []string `json:"resource_ids"`
	Online        bool     `json:"online"`
}

// BusyRow is an interval a resource cannot be booked: no name, no id, no
// reason.
type BusyRow struct {
	ResourceID string    `json:"resource_id"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
}

// MovedRow is a released booking's last time on the till.
type MovedRow struct {
	ID    string    `json:"id"`
	Start time.Time `json:"start"`
}

// Projection is feed P.
type Projection struct {
	Rev           int64         `json:"rev"`
	AsOf          time.Time     `json:"as_of"`
	EngineVersion string        `json:"engine_version"`
	Timezone      string        `json:"timezone"`
	Policy        Policy        `json:"policy"`
	Resources     []ResourceRow `json:"resources"`
	Hours         []HoursRow    `json:"hours"`
	Services      []ServiceRow  `json:"services"`
	Busy          []BusyRow     `json:"busy"`
	// Released lists the cloud's own booking ids whose visit the till no
	// longer holds (cancelled or no-show): the cloud cancels them and offers
	// the time again (ut-docs#8692). Absent when there is none, so the
	// bytes are then what they were before the field existed.
	Released []string `json:"released,omitempty"`
	// ReleasedMoved names, for the released visits staff had moved, the time
	// each stood at when it ended (ut-docs#8696): the cloud knows only the
	// booked time, and its message to the client must name the right one.
	ReleasedMoved []MovedRow `json:"released_moved,omitempty"`
}

// Resource is a shop resource with the label its column shows.
type Resource struct {
	engine.Resource
	Label string
}

// Service is a service with its catalogue name and price (minor units). The
// caller passes only services that can be sold (in the catalogue, active
// there); Active on the engine service is the shop's own switch.
type Service struct {
	engine.Service
	Name       string
	PriceMinor int64
}

// Input is everything Build reads.
type Input struct {
	Now      time.Time
	Zone     *time.Location
	ZoneName string
	Version  string // the plugin version, sent as engine_version
	Mode     string // request (default) | instant | pause
	// StepMin, LeadMin and HorizonDays are the shop's slot step and online
	// rules; out-of-range values are clamped to the contract's bounds.
	StepMin, LeadMin, HorizonDays int
	SelfCutoffMin                 *int // nil: the shop set none
	SpecialCategory               bool // the shop's pack is a health or care service's
	Currency                      string
	Resources                     []Resource
	Services                      []Service
	// Existing are the stored appointments that meet the horizon; Blocks
	// the protected times in it.
	Existing []engine.Appointment
	Blocks   []engine.ProtectedBlock
	// Released are the cloud's booking ids (online_bookings.booking_id)
	// whose visit no longer holds its time on the till, newest visit first
	// (ut-docs#8692). Never a local id: Build drops anything that is not
	// the cloud's own id shape.
	Released []string
	// Moved: the start of those among Released whose visit had been moved.
	Moved map[string]time.Time
}

// clean strips control and format characters, trims and clips to max bytes
// on a rune boundary (the cloud does the same before it shows a label).
func clean(s string, max int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s))
	for len(s) > max {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return strings.TrimSpace(s)
}

func clamp(n, lo, hi int) int { return max(lo, min(n, hi)) }

type span struct{ start, end time.Time }

// merged sorts spans and joins the ones that touch or overlap.
func merged(sp []span) []span {
	sort.Slice(sp, func(i, j int) bool {
		if !sp[i].start.Equal(sp[j].start) {
			return sp[i].start.Before(sp[j].start)
		}
		return sp[i].end.Before(sp[j].end)
	})
	var out []span
	for _, x := range sp {
		if n := len(out); n > 0 && !x.start.After(out[n-1].end) {
			if x.end.After(out[n-1].end) {
				out[n-1].end = x.end
			}
			continue
		}
		out = append(out, x)
	}
	return out
}

// weekly is the widest set of windows a resource may work on a weekday,
// breaks cut out: its weekly hours, or with a rota the union of every rota
// week. A concrete day that works less (a rota's off week) is made up for
// with busy time, so the cloud never offers a time the till would refuse.
func weekly(r engine.Resource, wd time.Weekday) []engine.Window {
	// 2026-01-04 is a Sunday: a date of the asked weekday
	day := engine.Date{Y: 2026, M: 1, D: 4 + int(wd)}
	if r.Rota == nil || len(r.Rota.Weeks) == 0 {
		return engine.WindowsFor(r, day)
	}
	var all []engine.Window
	for _, wk := range r.Rota.Weeks {
		all = append(all, engine.WindowsFor(engine.Resource{WorkingHours: wk, Breaks: r.Breaks}, day)...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].StartMin < all[j].StartMin })
	var out []engine.Window
	for _, w := range all {
		if n := len(out); n > 0 && w.StartMin <= out[n-1].EndMin {
			out[n-1].EndMin = max(out[n-1].EndMin, w.EndMin)
			continue
		}
		out = append(out, w)
	}
	return out
}

func clock(min int) string {
	min = clamp(min, 0, 23*60+59) // the cloud's clock has no 24:00
	return fmt.Sprintf("%02d:%02d", min/60, min%60)
}

func local(loc *time.Location, d engine.Date, min int) time.Time {
	return time.Date(d.Y, d.M, d.D, min/60, min%60, 0, 0, loc).UTC()
}

func civil(loc *time.Location, t time.Time) engine.Date {
	y, m, d := t.In(loc).Date()
	return engine.Date{Y: y, M: m, D: d}
}

// serves picks who is listed: people; chairs only in a shop with no person
// at all (a 0.4 shop), as the till's own calendar does.
func serves(rs []Resource) []Resource {
	person := false
	for _, r := range rs {
		if engine.IsPerson(r.Kind) {
			person = true
		}
	}
	var out []Resource
	for _, r := range rs {
		if !idRe.Get().MatchString(r.ID) {
			continue
		}
		if engine.IsPerson(r.Kind) || (!person && r.Kind == engine.ResourceChair) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active // an inactive one is cut first
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > MaxResources {
		out = out[:MaxResources]
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Build makes the snapshot. A horizon whose busy rows or bytes do not fit
// the contract is shortened until they do, and the shortened horizon is what
// the policy says, so every day the cloud may offer is fully described.
func Build(in Input) (Projection, error) {
	if in.Zone == nil || in.ZoneName == "" || in.Now.IsZero() {
		return Projection{}, engine.ErrInvalid
	}
	who := serves(in.Resources)
	if len(who) == 0 {
		return Projection{}, ErrNothingToOffer
	}
	mode := in.Mode
	if mode != ModeInstant && mode != ModePause {
		mode = ModeRequest
	}
	horizon := in.HorizonDays
	if horizon <= 0 {
		horizon = DefaultHorizon
	}
	horizon = clamp(horizon, 1, MaxHorizon)
	step := in.StepMin
	if step <= 0 {
		step = 15
	}
	now := in.Now.UTC().Truncate(time.Second)
	p := Projection{
		Rev: now.Unix(), AsOf: now, EngineVersion: clean(in.Version, 32), Timezone: in.ZoneName,
		Policy: Policy{Mode: mode, StepMin: clamp(step, MinStepMin, MaxStepMin), LeadMin: clamp(in.LeadMin, 0, MaxLeadMin),
			RequestTTLMin: RequestTTLMin, InstantMaxAgeHours: InstantMaxAgeHours, InstantMinLeadMin: InstantMinLeadMin},
		Resources: []ResourceRow{}, Hours: []HoursRow{}, Services: []ServiceRow{}, Busy: []BusyRow{},
	}
	listed := map[string]bool{}
	for _, r := range who {
		label := clean(r.Label, MaxLabelBytes)
		if label == "" {
			label = r.ID
		}
		p.Resources = append(p.Resources, ResourceRow{ID: r.ID, Label: label, Kind: clean(r.Kind, MaxKindBytes), Active: r.Active})
		listed[r.ID] = true
		for wd := time.Sunday; wd <= time.Saturday; wd++ {
			for _, w := range weekly(r.Resource, wd) {
				if len(p.Hours) < MaxHours && clock(w.StartMin) < clock(w.EndMin) {
					p.Hours = append(p.Hours, HoursRow{ResourceID: r.ID, Weekday: int(wd), Start: clock(w.StartMin), End: clock(w.EndMin)})
				}
			}
		}
	}
	p.Services = services(in, who)
	p.Released = released(in.Released)
	for _, id := range p.Released {
		if at, ok := in.Moved[id]; ok {
			p.ReleasedMoved = append(p.ReleasedMoved, MovedRow{ID: id, Start: at.UTC()})
		}
	}
	p.Policy.SpecialCategory = in.SpecialCategory
	if in.SelfCutoffMin != nil {
		c := clamp(*in.SelfCutoffMin, -1, MaxCutoffMin)
		p.Policy.SelfCutoffMin = &c
	}
	for {
		p.Policy.HorizonDays = horizon
		p.Busy = busy(in, who, listed, horizon)
		if len(p.Busy) <= MaxBusy {
			if b, err := json.Marshal(p); err != nil {
				return Projection{}, err
			} else if len(b) <= MaxBytes {
				return p, nil
			}
		}
		if horizon == 1 {
			return Projection{}, ErrTooLarge
		}
		horizon = max(1, horizon*3/4)
	}
}

// services lists the shop's active services a listed person can lead.
func services(in Input, who []Resource) []ServiceRow {
	svcs := append([]Service(nil), in.Services...)
	sort.SliceStable(svcs, func(i, j int) bool { return svcs[i].SKU < svcs[j].SKU })
	out := []ServiceRow{}
	seen := map[string]bool{}
	for _, s := range svcs {
		name := clean(s.Name, MaxNameBytes)
		if !s.Active || seen[s.SKU] || !idRe.Get().MatchString(s.SKU) || name == "" || !engine.LedByPerson(s.Service) ||
			s.PriceMinor < 0 || s.PriceMinor > MaxPriceMinor || len(out) == MaxServices {
			continue
		}
		segs, err := engine.ServiceSegments(s.Service)
		if err != nil {
			continue
		}
		row := ServiceRow{SKU: s.SKU, Name: name, PriceMinor: s.PriceMinor, Currency: currency(in.Currency),
			ResourceIDs: []string{}, Online: true}
		for _, g := range segs {
			switch g.Kind {
			case engine.SegmentProcessing:
				row.ProcessingMin += g.Min
			case engine.SegmentBuffer:
				row.BufferMin += g.Min
			default:
				row.ActiveMin += g.Min
			}
		}
		if row.ActiveMin < 1 || row.ActiveMin+row.ProcessingMin+row.BufferMin > MaxVisitMin {
			continue
		}
		for _, r := range who {
			if r.Active && engine.DoneBy(s.Service, r.ID) {
				row.ResourceIDs = append(row.ResourceIDs, r.ID)
			}
		}
		seen[s.SKU] = true
		out = append(out, row)
	}
	return out
}

func currency(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	if len(c) != 3 {
		return ""
	}
	for _, r := range c {
		if r < 'A' || r > 'Z' {
			return ""
		}
	}
	return c
}

// busy is every interval a listed resource cannot be booked from the start
// of today (shop zone) to the end of the last day of the horizon: live
// bookings with their buffers, time off, locked protected times, and the
// part of the weekly hours a concrete day does not work (a rota's off
// week). It starts at the day, never at the minute, so the content only
// changes when something real changes.
func busy(in Input, who []Resource, listed map[string]bool, horizon int) []BusyRow {
	today := civil(in.Zone, in.Now)
	from := local(in.Zone, today, 0)
	to := local(in.Zone, engine.Date{Y: today.Y, M: today.M, D: today.D + horizon + 1}, 0)
	by := map[string][]span{}
	add := func(id string, s, e time.Time) {
		if !listed[id] {
			return
		}
		if s.Before(from) {
			s = from
		}
		if e.After(to) {
			e = to
		}
		if e.After(s) {
			by[id] = append(by[id], span{s.UTC(), e.UTC()})
		}
	}
	for _, a := range engine.Current(in.Existing) {
		if !a.State.Holds() {
			continue
		}
		for _, h := range engine.HoldsOf(a) {
			add(h.ResourceID, h.Start, h.End)
		}
	}
	for _, b := range in.Blocks {
		unlock := b.UnlockBeforeMin
		if unlock <= 0 {
			unlock = engine.DefaultUnlockBeforeMin
		}
		if in.Now.Before(b.Start.Add(-time.Duration(unlock) * time.Minute)) {
			add(b.ResourceID, b.Start, b.End)
		}
	}
	for _, r := range who {
		for _, t := range r.TimeOff {
			add(r.ID, t.From, t.To)
		}
		if r.Rota == nil || len(r.Rota.Weeks) == 0 {
			continue // the weekly hours are the real hours of every day
		}
		for d := 0; d <= horizon; d++ {
			day := civil(in.Zone, local(in.Zone, engine.Date{Y: today.Y, M: today.M, D: today.D + d}, 12*60))
			wd := time.Date(day.Y, day.M, day.D, 12, 0, 0, 0, time.UTC).Weekday()
			real := engine.WindowsFor(r.Resource, day)
			for _, w := range weekly(r.Resource, wd) {
				at := w.StartMin
				for _, x := range real {
					if x.EndMin <= at || x.StartMin >= w.EndMin {
						continue
					}
					if x.StartMin > at {
						add(r.ID, local(in.Zone, day, at), local(in.Zone, day, x.StartMin))
					}
					at = max(at, x.EndMin)
				}
				if at < w.EndMin {
					add(r.ID, local(in.Zone, day, at), local(in.Zone, day, w.EndMin))
				}
			}
		}
	}
	ids := make([]string, 0, len(by))
	for id := range by {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := []BusyRow{}
	for _, id := range ids {
		for _, s := range merged(by[id]) {
			for s.end.Sub(s.start) > maxBusyLen { // the cloud refuses over 31 days
				out = append(out, BusyRow{ResourceID: id, Start: s.start, End: s.start.Add(maxBusyLen)})
				s.start = s.start.Add(maxBusyLen)
			}
			out = append(out, BusyRow{ResourceID: id, Start: s.start, End: s.end})
		}
	}
	return out
}

// Encode is the snapshot's bytes; ErrTooLarge over the cap.
func Encode(p Projection) ([]byte, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBytes {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Hash identifies the content: everything but rev and as_of. Two snapshots
// with the same hash say the same thing, built at different moments.
func Hash(p Projection) string {
	p.Rev, p.AsOf = 0, time.Time{}
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
