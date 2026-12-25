package calendar

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"time"
)

// token carries exactly the ids its pattern described before it was written
// out (ut-docs#8351).
func TestToken_IsItsPattern(t *testing.T) {
	re := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	r := rand.New(rand.NewSource(1))
	ids := []string{"", "-", "a-", "-a", "a--b", "a_b", "A", "é", "a\n", strings.Repeat("a", 40), strings.Repeat("a", 41), "0f8fad5b-d9cb-469f-a165-70867728950e"}
	for range 20000 {
		b := make([]byte, r.Intn(9))
		for i := range b {
			b[i] = "ab9z--_A"[r.Intn(8)]
		}
		ids = append(ids, string(b))
	}
	for _, id := range ids {
		want := ""
		if re.MatchString(id) && len(id) <= 40 {
			want = strings.ReplaceAll(id, "-", "_")
		}
		if got := token(id); got != want {
			t.Fatalf("token(%q) = %q, want %q", id, got, want)
		}
	}
}

// wallClock tells the time the zone tells, on both sides of clock changes and
// in zones without any.
func TestWallClock_IsTheZonesTime(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, name := range []string{"Europe/London", "Europe/Berlin", "America/New_York", "Asia/Kolkata", "Asia/Tehran", "Australia/Lord_Howe", "Africa/Casablanca", "Pacific/Apia", "UTC"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		var w wallClock
		for i := range 20000 {
			at := time.Unix(int64(r.Intn(3_000_000_000))-100_000_000, 0)
			if i%2 == 0 { // near the 2026 changes, minute by minute
				at = time.Date(2026, 3, 1, 0, i*7, 0, 0, time.UTC).AddDate(0, 7*(i%4/2), 0)
			}
			h, m, _ := at.In(loc).Clock()
			if got := w.minute(at, loc); got != h*60+m {
				t.Fatalf("%s %s: %d, want %02d:%02d", name, at.UTC(), got, h, m)
			}
		}
	}
}

// The offset a wallClock keeps ends with the second of the clock change, in
// both directions: a week view reads visits on both sides with one of them.
func TestWallClock_ChangesWithTheClock(t *testing.T) {
	changes := 0
	for _, name := range []string{"Europe/London", "America/New_York", "Australia/Lord_Howe", "Africa/Casablanca"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
		for {
			_, change := at.ZoneBounds()
			if change.IsZero() || change.Year() > 2026 {
				break
			}
			at = change
			changes++
			for _, first := range []time.Duration{-2 * time.Hour, 2 * time.Hour} {
				for _, d := range []time.Duration{-time.Hour, -time.Minute, -time.Second, 0, time.Minute, 59 * time.Minute, time.Hour} {
					var w wallClock
					w.minute(change.Add(first), loc) // the offset of one side is kept
					h, m, _ := change.Add(d).In(loc).Clock()
					if got := w.minute(change.Add(d), loc); got != h*60+m {
						t.Errorf("%s, %v from the change after a look at %v: %02d:%02d, want %02d:%02d", name, d, first, got/60, got%60, h, m)
					}
				}
			}
		}
	}
	if changes < 8 {
		t.Fatalf("%d clock changes, want 8 or more", changes)
	}
}
