package engine

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// Slot rules (ut-docs#8342): appointment types, protected blocks, online
// rules. Day: Wednesday 2026-01-14 (GMT, so local == UTC).

func protectedSetup(t *testing.T) ([]Resource, Request, ProtectedBlock) {
	p1 := person("p1")
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner)
	blk := ProtectedBlock{ID: "blk1", ResourceID: "p1", Type: "emergency",
		Start: jan14(t, 15, 0), End: jan14(t, 16, 0)} // UnlockBeforeMin 0 = 24 h
	return []Resource{p1}, rq, blk
}

// AC #8342: a protected slot is invisible online until 24 h before (fake
// clock) and visible to staff, marked.
func TestProtected_OnlineHiddenUntil24hStaffSeesItMarked(t *testing.T) {
	rs, rq, blk := protectedSetup(t)
	at := func(now time.Time, rules SlotRules) []VisitSlot {
		t.Helper()
		rules.Blocks = []ProtectedBlock{blk}
		ss, err := VisitAvailability(london(t), jan14Date, rs, rq, nil, "", rules, DefaultPolicy(), now)
		if err != nil {
			t.Fatal(err)
		}
		return ss
	}
	find := func(ss []VisitSlot, hm string) (VisitSlot, bool) {
		for _, s := range ss {
			if s.Start.Format("15:04") == hm {
				return s, true
			}
		}
		return VisitSlot{}, false
	}
	online := SlotRules{Channel: ChannelOnline}
	before := jan14(t, 14, 59).Add(-24 * time.Hour) // 24 h 1 min before
	exactly := jan14(t, 15, 0).Add(-24 * time.Hour)

	if _, ok := find(at(before, online), "15:00"); ok {
		t.Error("online: protected 15:00 visible 24 h 1 min before")
	}
	if _, ok := find(at(before, online), "14:30"); !ok {
		t.Error("online: 14:30 (outside the block) missing")
	}
	if _, ok := find(at(before, online), "14:45"); ok {
		t.Error("online: 14:45 runs into the block")
	}
	if s, ok := find(at(exactly, online), "15:00"); !ok || s.Protected {
		t.Errorf("online: 15:00 at exactly 24 h before: %v %+v", ok, s)
	}
	s, ok := find(at(before, SlotRules{}), "15:00")
	if !ok || !s.Protected || s.ProtectedType != "emergency" {
		t.Errorf("staff: %v %+v", ok, s)
	}
	if s, ok := find(at(before, SlotRules{Channel: ChannelOnline, Type: "emergency"}), "15:00"); !ok || s.Protected {
		t.Errorf("online emergency type: %v %+v", ok, s)
	}
	// A block on another resource changes nothing.
	other := blk
	other.ResourceID = "p2"
	ss, _ := VisitAvailability(london(t), jan14Date, rs, rq, nil, "", SlotRules{Channel: ChannelOnline, Blocks: []ProtectedBlock{other}}, DefaultPolicy(), before)
	if _, ok := find(ss, "15:00"); !ok {
		t.Error("block of another resource hid the slot")
	}
	// A custom unlock time: 2 hours.
	two := blk
	two.UnlockBeforeMin = 120
	ss, _ = VisitAvailability(london(t), jan14Date, rs, rq, nil, "", SlotRules{Channel: ChannelOnline, Blocks: []ProtectedBlock{two}}, DefaultPolicy(), jan14(t, 12, 59))
	if _, ok := find(ss, "15:00"); ok {
		t.Error("2 h unlock: visible at 2 h 1 min before")
	}
	ss, _ = VisitAvailability(london(t), jan14Date, rs, rq, nil, "", SlotRules{Channel: ChannelOnline, Blocks: []ProtectedBlock{two}}, DefaultPolicy(), jan14(t, 13, 0))
	if _, ok := find(ss, "15:00"); !ok {
		t.Error("2 h unlock: hidden at 2 h before")
	}
}

func TestCheckSlotRules_ProtectedNeedsStaffOverrideWithReason(t *testing.T) {
	rs, _, blk := protectedSetup(t)
	cand := booked(t, "a", jan14(t, 15, 0), []Segment{seg(SegmentActive, 30)}, rs[0])
	before := jan14(t, 9, 0).Add(-24 * time.Hour)
	clk, ids := fakeClock{before}, counterIDs("ev")
	staff := SlotRules{Blocks: []ProtectedBlock{blk}}
	cases := []struct {
		name  string
		rules SlotRules
		ov    *Override
		now   time.Time
		err   error
	}{
		{"staff, no override", staff, nil, before, ErrProtectedSlot},
		{"staff, empty reason", staff, &Override{ByManager: false, Reason: " ", ActorUserID: "u1"}, before, ErrReasonRequired},
		{"staff, no actor", staff, &Override{Reason: "pain", ActorUserID: ""}, before, ErrInvalid},
		{"staff, too long reason", staff, &Override{Reason: string(make([]rune, 501)), ActorUserID: "u1"}, before, ErrInvalid},
		{"online never overrides", SlotRules{Channel: ChannelOnline, Blocks: []ProtectedBlock{blk}}, &Override{Reason: "x", ActorUserID: "u1"}, before, ErrProtectedSlot},
		{"matching type", SlotRules{Type: "emergency", Blocks: []ProtectedBlock{blk}}, nil, before, nil},
		{"unlocked", staff, nil, jan14(t, 15, 0).Add(-24 * time.Hour), nil},
		{"buffer only touches the block", SlotRules{Blocks: []ProtectedBlock{{ID: "b", ResourceID: "p1", Type: "x", Start: jan14(t, 15, 30), End: jan14(t, 16, 0)}}}, nil, before, nil},
	}
	for _, c := range cases {
		_, err := CheckSlotRules(cand, c.rules, c.now, c.ov, clk, ids)
		if !errors.Is(err, c.err) {
			t.Errorf("%s: %v want %v", c.name, err, c.err)
		}
	}
	ev, err := CheckSlotRules(cand, staff, before, &Override{Reason: " toothache ", ActorUserID: "u1"}, clk, ids)
	if err != nil || len(ev) != 1 || ev[0].Kind != KindConflictOverride || ev[0].Reason != "toothache" ||
		!reflect.DeepEqual(ev[0].ConflictingIDs, []string{"blk1"}) || ev[0].ActorUserID != "u1" || !ev[0].At.Equal(before) {
		t.Fatalf("%+v %v", ev, err)
	}
}

func TestOnlineRules(t *testing.T) {
	rs, rq, _ := protectedSetup(t)
	now := jan14(t, 9, 0)
	rules := SlotRules{Channel: ChannelOnline, Online: OnlineRules{LeadMin: 120, HorizonDays: 1}}
	ss, err := VisitAvailability(london(t), jan14Date, rs, rq, nil, "", rules, DefaultPolicy(), now)
	if err != nil {
		t.Fatal(err)
	}
	got := starts(ss, "p1")
	if contains(got, "10:45") || !contains(got, "11:00") {
		t.Fatalf("lead time 2 h: %v", got)
	}
	// Horizon 1 day: tomorrow 08:59 local is inside, 09:15 is outside.
	ss, _ = VisitAvailability(london(t), Date{2026, time.January, 15}, rs, rq, nil, "", rules, DefaultPolicy(), jan14(t, 9, 5))
	if g := starts(ss, "p1"); !contains(g, "09:00") || contains(g, "09:15") {
		t.Fatalf("horizon: %v", g)
	}
	// Staff ignore the online window.
	ss, _ = VisitAvailability(london(t), jan14Date, rs, rq, nil, "", SlotRules{Online: rules.Online}, DefaultPolicy(), now)
	if !contains(starts(ss, "p1"), "09:00") {
		t.Fatal("staff limited by the online lead time")
	}
	cand := booked(t, "a", jan14(t, 10, 0), []Segment{seg(SegmentActive, 30)}, rs[0])
	if _, err := CheckSlotRules(cand, rules, now, nil, fakeClock{now}, counterIDs("e")); !errors.Is(err, ErrOutsideOnlineWindow) {
		t.Fatalf("write inside lead time: %v", err)
	}
	if _, err := CheckSlotRules(cand, SlotRules{Online: rules.Online}, now, nil, fakeClock{now}, counterIDs("e")); err != nil {
		t.Fatalf("staff write: %v", err)
	}

	emergency := AppointmentType{Code: "emergency", Online: false}
	repeat := AppointmentType{Code: "repeat", Online: true}
	cases := []struct {
		name      string
		r         OnlineRules
		typ       *AppointmentType
		newPerson bool
		err       error
	}{
		{"type not online", OnlineRules{NewPersonsOnline: true}, &emergency, false, ErrTypeNotOnline},
		{"online type", OnlineRules{}, &repeat, false, nil},
		{"no type", OnlineRules{}, nil, false, nil},
		{"new person refused", OnlineRules{}, &repeat, true, ErrNewPersonNotOnline},
		{"new person allowed", OnlineRules{NewPersonsOnline: true}, &repeat, true, nil},
		{"bad numbers", OnlineRules{LeadMin: -1}, nil, false, ErrInvalidPolicy},
	}
	for _, c := range cases {
		if err := CheckOnlineRequest(c.r, c.typ, c.newPerson); !errors.Is(err, c.err) {
			t.Errorf("%s: %v want %v", c.name, err, c.err)
		}
	}
	if st, approve := OnlineInitialState(OnlineRules{AutoConfirm: true}); st != Confirmed || approve {
		t.Errorf("auto-confirm: %v %v", st, approve)
	}
	if st, approve := OnlineInitialState(OnlineRules{}); st != Booked || !approve {
		t.Errorf("approve mode: %v %v", st, approve)
	}
}
