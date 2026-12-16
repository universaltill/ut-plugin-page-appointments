// Package board builds the read-only queue board (ut-docs#8344): who is being
// called, to which practitioner or place, and the next walk-ins with their
// estimated wait. The same bounded snapshot feeds the till's own board page
// (route A, offline) and, in a later slice, the cloud screen link (route B).
//
// Privacy (card 8344, ADR-0221 section 7): a board shows a ticket number and,
// per shop setting, nothing more, a first initial (default) or a first name.
// Never a surname, phone, email or service. Pure: no host calls, no clock.
package board

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Mode is how a person is named on the board.
type Mode string

// The name modes.
const (
	Number  Mode = "number"  // ticket number only
	Initial Mode = "initial" // ticket number and first initial (default)
	First   Mode = "first"   // ticket number and first name (first word only)
)

// Modes lists the modes in settings order.
func Modes() []Mode { return []Mode{Number, Initial, First} }

// ValidMode reports whether s names a mode.
func ValidMode(s string) bool {
	for _, m := range Modes() {
		if string(m) == s {
			return true
		}
	}
	return false
}

// ParseMode returns the mode s names, or Initial.
func ParseMode(s string) Mode {
	if ValidMode(s) {
		return Mode(s)
	}
	return Initial
}

// Bounds of the snapshot (card 8344: at most 8 KiB, numbers and initials).
const (
	MaxNext          = 5
	MaxNameRunes     = 20
	MaxResourceRunes = 40
	MaxBytes         = 8 << 10
	// CallCard is how long a new call is the board's full call card.
	CallCard = 10 * time.Second
	// ShowCallFor is how long the last call stays on the board as "now calling".
	ShowCallFor = 15 * time.Minute
)

// DisplayName reduces a stored first name to what the board may show.
func DisplayName(m Mode, firstName string) string {
	f := strings.Fields(firstName)
	if len(f) == 0 {
		return ""
	}
	switch m {
	case Initial:
		r, _ := utf8.DecodeRuneInString(f[0])
		return string(unicode.ToUpper(r)) + "."
	case First:
		return cut(f[0], MaxNameRunes)
	}
	return ""
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// WaitMinutes is the whole minutes from now until start, rounded up; 0 when
// start is now or past.
func WaitMinutes(now, start time.Time) int {
	d := start.Sub(now)
	if d <= 0 {
		return 0
	}
	return int((d + time.Minute - 1) / time.Minute)
}

// Call is the last call staff made.
type Call struct {
	No        int64
	FirstName string
	Resource  string // the practitioner's or place's display name; "" when none was free
	At        time.Time
}

// Entry is one waiting walk-in, in queue order.
type Entry struct {
	No        int64
	FirstName string
	Start     time.Time // estimated start
	Known     bool      // false: no estimate (nobody free in the horizon)
}

// Input is everything a board needs.
type Input struct {
	Now     time.Time
	Mode    Mode
	Calling *Call
	Next    []Entry
}

// Calling is the "now calling" part of a snapshot.
type Calling struct {
	No       int64  `json:"no"`
	Name     string `json:"name,omitempty"`
	Resource string `json:"resource,omitempty"`
	// Fresh is true for CallCard after the call: the board shows the call card.
	Fresh bool `json:"fresh"`
}

// Row is one waiting walk-in on the board.
type Row struct {
	No      int64  `json:"no"`
	Name    string `json:"name,omitempty"`
	WaitMin *int   `json:"wait_min"` // null: no estimate
}

// Snapshot is the board's closed, bounded data.
type Snapshot struct {
	AsOf    string   `json:"as_of"`
	Calling *Calling `json:"calling,omitempty"`
	Next    []Row    `json:"next"`
}

// Build makes the snapshot. A call older than ShowCallFor is not shown; at
// most MaxNext waiting walk-ins are listed.
func Build(in Input) Snapshot {
	s := Snapshot{AsOf: in.Now.UTC().Format(time.RFC3339), Next: []Row{}}
	if c := in.Calling; c != nil && in.Now.Sub(c.At) <= ShowCallFor {
		s.Calling = &Calling{No: c.No, Name: DisplayName(in.Mode, c.FirstName),
			Resource: cut(strings.TrimSpace(c.Resource), MaxResourceRunes), Fresh: in.Now.Sub(c.At) <= CallCard}
	}
	for i, e := range in.Next {
		if i == MaxNext {
			break
		}
		r := Row{No: e.No, Name: DisplayName(in.Mode, e.FirstName)}
		if e.Known {
			w := WaitMinutes(in.Now, e.Start)
			r.WaitMin = &w
		}
		s.Next = append(s.Next, r)
	}
	return s
}
