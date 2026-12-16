package engine

import (
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/money"
)

// State is an appointment lifecycle state.
type State string

// Appointment states.
const (
	Booked            State = "booked"
	Confirmed         State = "confirmed"
	CheckedIn         State = "checked_in"
	InService         State = "in_service"
	Completed         State = "completed"
	CancelledByClient State = "cancelled_by_client"
	CancelledByShop   State = "cancelled_by_shop"
	NoShow            State = "no_show"
)

// Holds reports whether an appointment in this state occupies its resource.
func (s State) Holds() bool {
	return s == Booked || s == Confirmed || s == CheckedIn || s == InService
}

// Terminal reports whether no transition leaves this state.
func (s State) Terminal() bool {
	return s == Completed || s == CancelledByClient || s == CancelledByShop || s == NoShow
}

// Date is a civil date in the shop's time zone.
type Date struct {
	Y int
	M time.Month
	D int
}

// Window is a working-hours window in minutes since local midnight,
// 0 <= StartMin < EndMin <= 1440.
type Window struct{ StartMin, EndMin int }

// TimeOff is a half-open UTC interval [From, To) in which a resource is away.
type TimeOff struct {
	From, To time.Time
	Reason   string
}

// Resource is a bookable practitioner, room, chair or piece of equipment
// (Kind, see ResourcePractitioner and friends; "staff" is the 0.4 name of a
// practitioner).
//
// Hours: Rota, when set, replaces WorkingHours (rotating weeks); Breaks are
// cut out of whichever applies (ut-docs#8341).
type Resource struct {
	ID, Kind     string
	Active       bool
	WorkingHours map[time.Weekday][]Window
	TimeOff      []TimeOff
	Breaks       map[time.Weekday][]Window `json:",omitempty"`
	Rota         *Rota                     `json:",omitempty"`
}

// Service is a bookable service.
type Service struct {
	SKU                    string
	DurationMin, BufferMin int
	ResourceIDs            []string // eligible resources; ignored when All
	All                    bool     // every active resource is eligible
	Active                 bool
	// Engine v2 (ut-docs#8341), all optional; a 0.4 service sets none.
	// Segments is the shop's own timing (active / processing / buffer).
	// CatalogueDurationMin is the catalogue item's duration field (#8298),
	// passed in by the caller from the catalogue contract; 0 = not set.
	// Requires lists the resource kinds the service needs at once; empty
	// means the 0.4 rule: one resource from ResourceIDs (or All).
	// ServiceSegments says which timing wins.
	Segments             []Segment     `json:",omitempty"`
	CatalogueDurationMin int           `json:",omitempty"`
	Requires             []Requirement `json:",omitempty"`
}

// Line is one service line of an appointment. Amount is the line total (the
// quantity is already applied).
type Line struct {
	SKU, Name              string
	Qty                    int
	Amount                 money.Money
	DurationMin, BufferMin int
	// Segments is the timing snapshot taken at booking (engine v2). Empty on
	// a 0.4 line: DurationMin active, plus BufferMin when it is the last line.
	Segments []Segment `json:",omitempty"`
}

// Appointment is one booking. Start and End are UTC; End is Start plus the
// summed line durations (buffer excluded). It holds [Start, End+BufferMin).
type Appointment struct {
	ID, OriginTillID, Source, ResourceID string // Source: "own" | "provider"
	Start, End                           time.Time
	BufferMin                            int // buffer of the last line
	State                                State
	Lines                                []Line
	WalkIn                               bool
	Deposit                              money.Money
	SaleRef                              string
	LateCancel                           bool
	SupersedesID                         string
	CreatedAt                            time.Time
	// Holds is what the visit occupies, per resource and segment (engine v2).
	// Empty on a 0.4 row: ResourceID is held over [Start, End+BufferMin).
	// Read it through HoldsOf, never directly.
	Holds []Hold `json:",omitempty"`
}

// holdEnd is the end of the interval the appointment occupies.
func (a Appointment) holdEnd() time.Time {
	return a.End.Add(time.Duration(a.BufferMin) * time.Minute)
}

// Event is an audit event returned by the engine as a value.
type Event struct {
	ID, AppointmentID, ActorUserID string
	At                             time.Time
	Kind                           string // "state_change" | "conflict_override"
	FromState, ToState             State
	Reason                         string
	ConflictingIDs                 []string // sorted ascending
}

// Event kinds.
const (
	KindStateChange      = "state_change"
	KindConflictOverride = "conflict_override"
)

// Clock supplies the current time; the engine never reads the system clock.
type Clock interface{ Now() time.Time }

// IDGen produces unique ids.
type IDGen func() string

// Override asks to write a conflicting appointment anyway. The host asserts
// ByManager from its permission layer; the engine only records the reason.
type Override struct {
	ByManager   bool
	Reason      string
	ActorUserID string
}

// Policy holds the shop's scheduling settings.
type Policy struct {
	SlotStepMin        int  // default 15; one of 5,10,15,20,30,60
	NoShowGraceMin     int  // default 15; < 0 invalid
	LateCancelHours    int  // default 24; 0 disables; < 0 invalid
	AllowDoubleBooking bool // default false
	OverrunMin         int  // default 5; < 0 invalid
}

// DefaultPolicy returns the documented defaults.
func DefaultPolicy() Policy {
	return Policy{SlotStepMin: 15, NoShowGraceMin: 15, LateCancelHours: 24, OverrunMin: 5}
}

// Validate checks the policy ranges.
func (p Policy) Validate() error {
	switch p.SlotStepMin {
	case 5, 10, 15, 20, 30, 60:
	default:
		return ErrInvalidPolicy
	}
	if p.NoShowGraceMin < 0 || p.LateCancelHours < 0 || p.OverrunMin < 0 {
		return ErrInvalidPolicy
	}
	return nil
}
