package engine

import (
	"fmt"
	"sort"
	"time"
)

// Public availability (online booking readiness, hand test round 3): a
// read-only snapshot of when each service can be booked online and when each
// resource is busy, per civil day, with no personal data. It is the input
// the cloud booking host needs for its free/busy feed (feed P in the online
// booking ADR draft, section 4): the same engine answers the till and the
// cloud. Pure and deterministic: the same input gives the same JSON whatever
// the order of resources, services and bookings.

// PublicVersion is the snapshot format version.
const PublicVersion = 1

// MaxPublicDays bounds the days of one snapshot (the ADR's horizon maximum).
const MaxPublicDays = 180

// PublicInput is what PublicAvailability reads: the days [From, From+Days),
// the shop's resources and services (the caller passes only what may be
// offered online), the current appointments and the slot rules (always
// answered for the online channel: lead time, horizon and locked protected
// blocks apply) and the policy.
type PublicInput struct {
	From      Date          `json:"from"`
	Days      int           `json:"days"`
	Resources []Resource    `json:"resources"`
	Services  []Service     `json:"services"`
	Existing  []Appointment `json:"existing,omitempty"`
	Rules     SlotRules     `json:"rules"`
	Policy    Policy        `json:"policy"`
}

// PublicSnapshot is the answer. Skipped lists (sorted) the active services
// that can never be booked as configured: no person leads them, or their
// requirements are invalid; the till's Services page warns about the same.
type PublicSnapshot struct {
	V       int         `json:"v"`
	Zone    string      `json:"zone"`
	AsOf    time.Time   `json:"as_of"`
	Days    []PublicDay `json:"days"`
	Skipped []string    `json:"skipped"`
}

// PublicDay is one civil date: the free starts per service (sorted by SKU)
// and the busy time per resource (sorted by resource, then start).
type PublicDay struct {
	Date     string          `json:"date"` // YYYY-MM-DD, shop-local
	Services []PublicService `json:"services"`
	Busy     []PublicBusy    `json:"busy"`
}

// PublicService is one service's bookable starts on a day.
type PublicService struct {
	SKU   string       `json:"sku"`
	Slots []PublicSlot `json:"slots"`
}

// PublicSlot is one bookable start: the service end (buffer excluded) and
// the resource id of the person who would serve (opaque; no name).
type PublicSlot struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Lead  string    `json:"lead"`
}

// PublicBusy is a merged busy interval of one resource, clipped to the day:
// no appointment id, no name, no segment, no reason.
type PublicBusy struct {
	ResourceID string    `json:"resource_id"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
}

// PublicLine is the request line of a service on its own: its timing
// snapshot (engine.ServiceSegments for an engine-v2 service, else the 0.4
// duration and buffer). No name or amount.
func PublicLine(s Service) (Line, error) {
	l := Line{SKU: s.SKU, Qty: 1, DurationMin: s.DurationMin, BufferMin: s.BufferMin}
	if len(s.Segments) > 0 || len(s.Requires) > 0 || s.CatalogueDurationMin > 0 {
		segs, err := ServiceSegments(s)
		if err != nil {
			return Line{}, err
		}
		end, buf := VisitShape(time.Time{}, segs)
		l.Segments, l.DurationMin, l.BufferMin = segs, int(end.Sub(time.Time{})/time.Minute), buf
	}
	return l, nil
}

// PublicAvailability builds the snapshot. Errors: a nil zone or Days outside
// 1..MaxPublicDays is ErrInvalid; an invalid policy is ErrInvalidPolicy. A
// service that cannot be planned is skipped (named in Skipped), never an
// error, so one bad service does not empty the page.
func PublicAvailability(loc *time.Location, in PublicInput, now time.Time) (PublicSnapshot, error) {
	if loc == nil || in.Days < 1 || in.Days > MaxPublicDays {
		return PublicSnapshot{}, ErrInvalid
	}
	if err := in.Policy.Validate(); err != nil {
		return PublicSnapshot{}, err
	}
	rules := in.Rules
	rules.Channel = ChannelOnline
	rs := append([]Resource(nil), in.Resources...)
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].ID < rs[j].ID })
	known := map[string]bool{}
	for _, r := range rs {
		known[r.ID] = true
	}
	svcs := append([]Service(nil), in.Services...)
	sort.SliceStable(svcs, func(i, j int) bool { return svcs[i].SKU < svcs[j].SKU })

	type plan struct {
		sku string
		rq  Request
	}
	var plans []plan
	skipped := []string{}
	for _, s := range svcs {
		if !s.Active {
			continue
		}
		l, err := PublicLine(s)
		if err != nil || !LedByPerson(s) {
			skipped = append(skipped, s.SKU)
			continue
		}
		plans = append(plans, plan{s.SKU, Request{Services: []Service{s}, Lines: []Line{l}}})
	}

	out := PublicSnapshot{V: PublicVersion, Zone: loc.String(), AsOf: now.UTC(), Days: []PublicDay{}}
	bad := map[string]bool{}
	for d := 0; d < in.Days; d++ {
		noon := time.Date(in.From.Y, in.From.M, in.From.D+d, 12, 0, 0, 0, loc)
		day := civilDate(loc, noon)
		pd := PublicDay{Date: fmt.Sprintf("%04d-%02d-%02d", day.Y, int(day.M), day.D),
			Services: []PublicService{}, Busy: []PublicBusy{}}
		for _, p := range plans {
			if bad[p.sku] {
				continue
			}
			ss, err := VisitAvailability(loc, day, rs, p.rq, in.Existing, "", rules, in.Policy, now)
			if err != nil {
				bad[p.sku] = true
				continue
			}
			ps := PublicService{SKU: p.sku, Slots: make([]PublicSlot, 0, len(ss))}
			for _, s := range ss {
				ps.Slots = append(ps.Slots, PublicSlot{Start: s.Start.UTC(), End: s.End.UTC(), Lead: s.Holds[0].ResourceID})
			}
			pd.Services = append(pd.Services, ps)
		}
		from := time.Date(day.Y, day.M, day.D, 0, 0, 0, 0, loc).UTC()
		to := time.Date(day.Y, day.M, day.D+1, 0, 0, 0, 0, loc).UTC()
		pd.Busy = busyOn(in.Existing, known, from, to)
		out.Days = append(out.Days, pd)
	}
	if len(bad) > 0 {
		// a service that failed on any day is skipped on every day
		for i := range out.Days {
			kept := out.Days[i].Services[:0]
			for _, s := range out.Days[i].Services {
				if !bad[s.SKU] {
					kept = append(kept, s)
				}
			}
			out.Days[i].Services = kept
		}
		for sku := range bad {
			skipped = append(skipped, sku)
		}
	}
	sort.Strings(skipped)
	out.Skipped = skipped
	return out, nil
}

// busyOn merges the holds of the current, holding appointments per known
// resource over [from, to), clipped to it.
func busyOn(existing []Appointment, known map[string]bool, from, to time.Time) []PublicBusy {
	by := map[string][]span{}
	for _, a := range Current(existing) {
		if !a.State.Holds() {
			continue
		}
		for _, h := range HoldsOf(a) {
			if !known[h.ResourceID] || !overlaps(h.Start, h.End, from, to) {
				continue
			}
			s, e := h.Start, h.End
			if s.Before(from) {
				s = from
			}
			if e.After(to) {
				e = to
			}
			by[h.ResourceID] = append(by[h.ResourceID], span{s.UTC(), e.UTC()})
		}
	}
	ids := make([]string, 0, len(by))
	for id := range by {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := []PublicBusy{}
	for _, id := range ids {
		sp := by[id]
		sort.Slice(sp, func(i, j int) bool { return sp[i].start.Before(sp[j].start) })
		cur := sp[0]
		for _, x := range sp[1:] {
			if !x.start.After(cur.end) {
				if x.end.After(cur.end) {
					cur.end = x.end
				}
				continue
			}
			out = append(out, PublicBusy{ResourceID: id, Start: cur.start, End: cur.end})
			cur = x
		}
		out = append(out, PublicBusy{ResourceID: id, Start: cur.start, End: cur.end})
	}
	return out
}
