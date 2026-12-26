package engine

import (
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"testing"
	"time"
	_ "time/tzdata"
)

// StartSearch finds the starts VisitAvailability finds, on random days with
// everything that matters: clock changes, breaks, time off, visits of every
// state (moved ones too) with and without own holds, services in parts, with
// rooms, for named people, broken ones, and a clock in the middle of the day.
func TestStartSearch_IsVisitAvailability(t *testing.T) {
	r := rand.New(rand.NewSource(8351))
	found, refused := 0, 0
	days := []Date{{2026, 3, 10}, {2026, 3, 29}, {2026, 10, 25}, {2026, 12, 25}}
	for round := 0; round < 4000; round++ {
		loc, _ := time.LoadLocation([]string{"Europe/London", "America/New_York", "Asia/Kathmandu"}[r.Intn(3)])
		day := days[r.Intn(len(days))]
		at := func(m int) time.Time { return time.Date(day.Y, day.M, day.D, 0, m, 0, 0, loc).UTC() }
		pick := func(xs ...int) int { return xs[r.Intn(len(xs))] }
		var rs []Resource
		for i, k := range []string{ResourceStaff, ResourcePractitioner, ResourceChair, ResourceRoom, ResourceRoom} {
			res := Resource{ID: fmt.Sprintf("r%d", i), Kind: k, Active: r.Intn(8) > 0, WorkingHours: map[time.Weekday][]Window{}, Breaks: map[time.Weekday][]Window{}}
			for wd := time.Sunday; wd <= time.Saturday; wd++ {
				a := pick(0, 60, 480, 547)
				res.WorkingHours[wd] = []Window{{a, a + pick(60, 300, 600)}}
				if r.Intn(2) == 0 {
					res.Breaks[wd] = []Window{{a + 45, a + 45 + pick(10, 30)}}
				}
			}
			if r.Intn(4) == 0 {
				m := r.Intn(1200)
				res.TimeOff = []TimeOff{{From: at(m), To: at(m + pick(20, 200))}}
			}
			rs = append(rs, res)
		}
		var as []Appointment
		for i := 0; i < r.Intn(12); i++ {
			m := r.Intn(1400) // any minute: an overlap can be one minute long
			a := Appointment{ID: fmt.Sprintf("a%d", i), ResourceID: rs[r.Intn(len(rs))].ID, Start: at(m), End: at(m + pick(15, 40, 90, 17, 41)), BufferMin: pick(0, 10),
				State: []State{Booked, Confirmed, CheckedIn, InService, Completed, CancelledByShop, NoShow}[r.Intn(7)]}
			if r.Intn(3) == 0 {
				a.Holds = PlanHolds(a.Start, []Segment{{SegmentActive, 20}, {SegmentProcessing, 30}, {SegmentActive, 10}}, []Resource{rs[0], rs[3]})
			}
			if i > 0 && r.Intn(5) == 0 {
				a.SupersedesID = fmt.Sprintf("a%d", r.Intn(i))
			}
			as = append(as, a)
		}
		p := DefaultPolicy()
		p.SlotStepMin = pick(5, 10, 15, 30, 7)
		if p.SlotStepMin == 7 && r.Intn(10) > 0 {
			p.SlotStepMin = 20
		}
		now := at(r.Intn(900) - 400).Add(time.Duration(r.Intn(3)) * 700 * time.Millisecond)
		search := NewStartSearch(loc, day, LayVisits(as), at(-9000), at(9000), p, now)
		for _, lead := range []string{"r0", "r1", "r2"} {
			got, want := map[int64]bool{}, map[int64]bool{}
			for i := 0; i < 5; i++ {
				dur, buf := pick(15, 30, 30, 95, 0), pick(0, 0, 10)
				s := Service{SKU: "s", DurationMin: dur, BufferMin: buf, All: r.Intn(3) > 0, ResourceIDs: []string{"r1", "r2"}, Active: r.Intn(10) > 0}
				l := Line{SKU: "s", Qty: 1, DurationMin: dur, BufferMin: buf}
				switch r.Intn(4) {
				case 0:
					l.Segments = []Segment{{SegmentActive, 20}, {SegmentProcessing, 35}, {SegmentActive, 10}, {SegmentBuffer, 5}}
				case 1:
					s.Requires = []Requirement{{Kind: ResourcePractitioner}, {Kind: ResourceRoom}}
				case 2:
					s.Requires = []Requirement{{Kind: ResourceRoom}, {Kind: []string{ResourceChair, ResourceRoom, ""}[r.Intn(3)]}}
				}
				rq := Request{Services: []Service{s}, Lines: []Line{l}}
				vs, werr := VisitAvailability(loc, day, rs, rq, as, "", SlotRules{Channel: ChannelStaff}, p, now)
				for _, v := range vs {
					if v.Holds[0].ResourceID == lead {
						want[v.Start.Unix()] = true
					}
				}
				gerr := search.Add(got, lead, rs, NewStartRequest(rq))
				if !errors.Is(gerr, werr) || (gerr == nil) != (werr == nil) {
					t.Fatalf("round %d: error %v, want %v", round, gerr, werr)
				}
				if werr != nil {
					refused++
				}
				if !maps.Equal(got, want) {
					t.Fatalf("round %d, lead %s, service %d: %d starts, want %d", round, lead, i, len(got), len(want))
				}
			}
			found += len(want)
		}
	}
	t.Logf("%d starts, %d refusals", found, refused)
	if found < 50000 || refused < 1000 {
		t.Fatal("the random days prove too little")
	}
}

// A visit that overlaps a booking by a single minute is a double booking.
// Bookings here start and end one minute off the grid of possible starts.
func TestStartSearch_OneMinuteOfOverlapIsTooMuch(t *testing.T) {
	day := Date{2026, 1, 14}
	person := res("c1", 9*60, 12*60)
	person.Kind = ResourcePractitioner
	starts := func(resources []Resource, as []Appointment, rq Request) []string {
		t.Helper()
		p := DefaultPolicy()
		p.SlotStepMin = 15
		got := map[int64]bool{}
		search := NewStartSearch(london(t), day, LayVisits(as), jan14(t, 0, 0), jan14(t, 24, 0), p, jan14(t, 0, 0))
		if err := search.Add(got, "c1", resources, NewStartRequest(rq)); err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for at := range got {
			out = append(out, time.Unix(at, 0).UTC().Format("15:04"))
		}
		slices.Sort(out)
		return out
	}
	withRoom := req(30, 0)
	withRoom.Services[0].Requires = []Requirement{{Kind: ResourcePractitioner}, {Kind: ResourceRoom}}
	room := Resource{ID: "room", Kind: ResourceRoom, Active: true, WorkingHours: hours(9*60, 12*60)}
	for _, c := range []struct {
		name     string
		who      string
		from     int // minutes after 09:00
		dur, buf int
		rq       Request
		want     []string
	}{
		{"exactly on the grid", "c1", 60, 30, 0, req(30, 0), []string{"09:00", "09:15", "09:30", "10:30", "10:45", "11:00", "11:15", "11:30"}},
		{"starts a minute early", "c1", 59, 31, 0, req(30, 0), []string{"09:00", "09:15", "10:30", "10:45", "11:00", "11:15", "11:30"}},
		{"ends a minute late", "c1", 60, 31, 0, req(30, 0), []string{"09:00", "09:15", "09:30", "10:45", "11:00", "11:15", "11:30"}},
		{"its buffer ends a minute late", "c1", 60, 25, 6, req(30, 0), []string{"09:00", "09:15", "09:30", "10:45", "11:00", "11:15", "11:30"}},
		{"the new visit's buffer is a minute too long", "c1", 60, 30, 0, req(25, 6), []string{"09:00", "09:15", "10:30", "10:45", "11:00", "11:15", "11:30"}},
		{"the room is taken a minute early and late", "room", 59, 32, 0, withRoom, []string{"09:00", "09:15", "10:45", "11:00", "11:15", "11:30"}},
	} {
		as := []Appointment{appt("a", c.who, Booked, jan14(t, 9, c.from), c.dur, c.buf)}
		if got := starts([]Resource{person, room}, as, c.rq); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %v\nwant %v", c.name, got, c.want)
		}
	}
}
