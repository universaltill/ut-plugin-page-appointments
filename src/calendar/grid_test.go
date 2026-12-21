package calendar

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// The pure grid builder of the calendar's Day and Week views (booking
// calendar 2026-12-17): rows on the shop's slot grid, one column per person,
// bookings as blocks, working hours, breaks, time off and closed time.

func gridStaff(id, name string, from, to int) Staff {
	hours := map[time.Weekday][]engine.Window{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		hours[d] = []engine.Window{{StartMin: from, EndMin: to}}
	}
	return Staff{Resource: engine.Resource{ID: id, Kind: "staff", Active: true, WorkingHours: hours}, Name: name}
}

func gbook(t testing.TB, id, res string, start time.Time, dur int, name string) Booking {
	return Booking{FirstName: name, Appointment: engine.Appointment{ID: id, ResourceID: res, State: engine.Booked,
		Source: "own", Start: start, End: start.Add(time.Duration(dur) * time.Minute),
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, DurationMin: dur}}}}
}

var wed14 = engine.Date{Y: 2026, M: time.January, D: 14}

func dayCols(people ...Staff) []gridCol {
	var out []gridCol
	for _, p := range people {
		out = append(out, gridCol{date: wed14, people: []Staff{p}, label: p.Name, perPerson: true})
	}
	return out
}

func marks(m gridModel) []string {
	var out []string
	for _, mk := range m.Marks {
		out = append(out, mk.label)
	}
	return out
}

func shadesOf(c gridCol, kind string) [][2]int {
	var out [][2]int
	for _, s := range c.shades {
		if s.kind == kind {
			out = append(out, [2]int{s.from, s.to})
		}
	}
	return out
}

func TestGrid_AxisIsTheWidestWorkingHoursOnWholeHours(t *testing.T) {
	m := buildGridModel(london(t), dayCols(gridStaff("a", "Ana", 9*60, 17*60), gridStaff("b", "Bo", 10*60, 18*60+30)), nil, nil, 15, jan14(t, 7, 0))
	if m.Minutes != 10*60 || m.Step != 15 {
		t.Fatalf("axis %d min step %d", m.Minutes, m.Step)
	}
	if ls := marks(m); len(ls) != 11 || ls[0] != "09:00" || ls[10] != "19:00" {
		t.Fatalf("marks %v", ls)
	}
	// Bo is closed 09:00-10:00 and 18:30-19:00; Ana 17:00-19:00
	if got := shadesOf(m.Cols[1], shadeClosed); len(got) != 2 || got[0] != [2]int{0, 60} || got[1] != [2]int{570, 600} {
		t.Fatalf("Bo closed %v", got)
	}
	if got := shadesOf(m.Cols[0], shadeClosed); len(got) != 1 || got[0] != [2]int{480, 600} {
		t.Fatalf("Ana closed %v", got)
	}
}

func TestGrid_DayOffSaysSoAndKeepsADefaultAxis(t *testing.T) {
	off := Staff{Resource: engine.Resource{ID: "a", Kind: "staff", Active: true}, Name: "Ana"}
	m := buildGridModel(london(t), dayCols(off), nil, nil, 15, jan14(t, 7, 0))
	if m.Minutes != 8*60 || len(m.Cols[0].notes) != 1 || m.Cols[0].notes[0] != noteOff {
		t.Fatalf("%d min, notes %v", m.Minutes, m.Cols[0].notes)
	}
	if got := shadesOf(m.Cols[0], shadeClosed); len(got) != 1 || got[0] != [2]int{0, 480} {
		t.Fatalf("closed %v", got)
	}
}

func TestGrid_BookingOutsideHoursWidensTheAxis(t *testing.T) {
	bs := []Booking{gbook(t, "early", "a", jan14(t, 8, 45), 30, "Cy")}
	m := buildGridModel(london(t), dayCols(gridStaff("a", "Ana", 9*60+10, 16*60+50)), bs, nil, 30, jan14(t, 7, 0))
	if ls := marks(m); ls[0] != "08:00" || ls[len(ls)-1] != "17:00" {
		t.Fatalf("marks %v", ls)
	}
	b := m.Cols[0].blocks
	if len(b) != 1 || b[0].from != 45 || b[0].to != 75 || m.FirstAt != 45 {
		t.Fatalf("blocks %+v first %d", b, m.FirstAt)
	}
}

func TestGrid_BreaksTimeOffAndKeptTimeWhileKept(t *testing.T) {
	a := gridStaff("a", "Ana", 9*60, 17*60)
	a.Breaks = map[time.Weekday][]engine.Window{time.Wednesday: {{StartMin: 12 * 60, EndMin: 12*60 + 30}}}
	a.TimeOff = []engine.TimeOff{{From: jan14(t, 15, 0), To: jan14(t, 16, 0), Reason: "holiday"}}
	blocks := []engine.ProtectedBlock{{ID: "pb", ResourceID: "a", Type: "consult", Start: jan14(t, 16, 0), End: jan14(t, 17, 0), UnlockBeforeMin: 120}}
	m := buildGridModel(london(t), dayCols(a), nil, blocks, 30, jan14(t, 7, 0))
	c := m.Cols[0]
	if got := shadesOf(c, shadeBreak); len(got) != 1 || got[0] != [2]int{180, 210} {
		t.Errorf("break %v", got)
	}
	if got := shadesOf(c, shadeAway); len(got) != 1 || got[0] != [2]int{360, 420} {
		t.Errorf("away %v", got)
	}
	if got := shadesOf(c, shadeKept); len(got) != 1 || got[0] != [2]int{420, 480} {
		t.Errorf("kept %v", got)
	}
	// tester (b) 2026-12-17: once the block has unlocked (2 h before), it is
	// open to every service and no longer drawn as kept
	m = buildGridModel(london(t), dayCols(a), nil, blocks, 30, jan14(t, 14, 0))
	if got := shadesOf(m.Cols[0], shadeKept); len(got) != 0 {
		t.Errorf("kept after unlock %v", got)
	}
}

// A visit that waits in a processing gap is one block whose gap is light;
// its buffer is light too.
func TestGrid_ProcessingGapAndBufferAreLight(t *testing.T) {
	b := gbook(t, "v", "a", jan14(t, 10, 0), 90, "Cy")
	b.Holds = []engine.Hold{
		{ResourceID: "a", Segment: engine.SegmentActive, Start: jan14(t, 10, 0), End: jan14(t, 10, 30)},
		{ResourceID: "a", Segment: engine.SegmentActive, Start: jan14(t, 11, 0), End: jan14(t, 11, 30)},
		{ResourceID: "a", Segment: engine.SegmentBuffer, Start: jan14(t, 11, 30), End: jan14(t, 11, 45)},
	}
	m := buildGridModel(london(t), dayCols(gridStaff("a", "Ana", 9*60, 17*60)), []Booking{b}, nil, 15, jan14(t, 7, 0))
	bl := m.Cols[0].blocks
	if len(bl) != 1 || bl[0].from != 60 || bl[0].to != 165 {
		t.Fatalf("block %+v", bl)
	}
	if len(bl[0].light) != 2 || bl[0].light[0] != [2]int{150, 165} || bl[0].light[1] != [2]int{90, 120} {
		t.Fatalf("light %v", bl[0].light)
	}
}

func TestGrid_CancelledIsNotDrawn(t *testing.T) {
	bs := []Booking{gbook(t, "b1", "a", jan14(t, 10, 0), 60, "Cy"), gbook(t, "b2", "a", jan14(t, 10, 30), 30, "Dee")}
	bs[1].State = engine.CancelledByClient
	m := buildGridModel(london(t), dayCols(gridStaff("a", "Ana", 9*60, 17*60)), bs, nil, 15, jan14(t, 7, 0))
	if n := len(m.Cols[0].blocks); n != 1 {
		t.Fatalf("%d blocks", n)
	}
}

func TestGrid_NowOnlyOnItsDay(t *testing.T) {
	cols := dayCols(gridStaff("a", "Ana", 9*60, 17*60), gridStaff("b", "Bo", 9*60, 17*60))
	m := buildGridModel(london(t), cols, nil, nil, 15, jan14(t, 10, 20))
	if m.NowAt != 80 || m.NowCol != -1 {
		t.Fatalf("now %d col %d", m.NowAt, m.NowCol)
	}
	m = buildGridModel(london(t), cols, nil, nil, 15, jan14(t, 10, 20).Add(24*time.Hour))
	if m.NowAt != -1 {
		t.Fatalf("now on another day: %d", m.NowAt)
	}
	// a week: the now line is in today's column only
	var week []gridCol
	for _, d := range weekDays(wed14) {
		week = append(week, gridCol{date: d, people: []Staff{gridStaff("a", "Ana", 9*60, 17*60)}})
	}
	m = buildGridModel(london(t), week, nil, nil, 15, jan14(t, 10, 20))
	if m.NowCol != 2 || m.NowAt != 80 {
		t.Fatalf("week now %d col %d", m.NowAt, m.NowCol)
	}
}

func TestGrid_ClockChangeDays(t *testing.T) {
	night := gridStaff("a", "Ana", 0, 4*60)
	spring := engine.Date{Y: 2026, M: time.March, D: 29}
	m := buildGridModel(london(t), []gridCol{{date: spring, people: []Staff{night}, perPerson: true}}, nil, nil, 60, jan14(t, 7, 0))
	if ls := marks(m); m.Minutes != 180 || len(ls) != 4 || ls[1] != "02:00" {
		t.Fatalf("spring %d min marks %v", m.Minutes, ls)
	}
	autumn := engine.Date{Y: 2026, M: time.October, D: 25}
	m = buildGridModel(london(t), []gridCol{{date: autumn, people: []Staff{night}, perPerson: true}}, nil, nil, 60, jan14(t, 7, 0))
	if ls := marks(m); m.Minutes != 300 || len(ls) != 6 || ls[1] != "01:00 BST" || ls[2] != "01:00 GMT" {
		t.Fatalf("autumn %d min marks %v", m.Minutes, ls)
	}
	// the next year's UK changes (review 2026-12-20 nit)
	m = buildGridModel(london(t), []gridCol{{date: engine.Date{Y: 2027, M: time.March, D: 28}, people: []Staff{night}, perPerson: true}}, nil, nil, 60, jan14(t, 7, 0))
	if ls := marks(m); m.Minutes != 180 || len(ls) != 4 || ls[1] != "02:00" {
		t.Fatalf("spring 2027 %d min marks %v", m.Minutes, ls)
	}
	m = buildGridModel(london(t), []gridCol{{date: engine.Date{Y: 2027, M: time.October, D: 31}, people: []Staff{night}, perPerson: true}}, nil, nil, 60, jan14(t, 7, 0))
	if ls := marks(m); m.Minutes != 300 || len(ls) != 6 || ls[1] != "01:00 BST" || ls[2] != "01:00 GMT" {
		t.Fatalf("autumn 2027 %d min marks %v", m.Minutes, ls)
	}
}

func TestWeek_StartsMondayAndCountsDays(t *testing.T) {
	days := weekDays(wed14)
	if len(days) != 7 || isoDate(days[0]) != "2026-01-12" || isoDate(days[6]) != "2026-01-18" {
		t.Fatalf("%v", days)
	}
	// a Sunday belongs to the week that started the Monday before
	if d := weekDays(engine.Date{Y: 2026, M: time.January, D: 18}); isoDate(d[0]) != "2026-01-12" {
		t.Fatalf("sunday week %v", d)
	}
	// the clock-change week still has seven days
	if d := weekDays(engine.Date{Y: 2026, M: time.March, D: 29}); len(d) != 7 || isoDate(d[0]) != "2026-03-23" {
		t.Fatalf("dst week %v", d)
	}
}
