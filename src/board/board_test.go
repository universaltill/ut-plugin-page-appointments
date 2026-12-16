package board

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 14, 10, 0, 0, 0, time.UTC)

func TestParseMode_DefaultIsInitial(t *testing.T) {
	for in, want := range map[string]Mode{"": Initial, "x": Initial, "number": Number, "initial": Initial, "first": First} {
		if got := ParseMode(in); got != want {
			t.Errorf("ParseMode(%q) = %q, want %q", in, got, want)
		}
	}
	if !ValidMode("first") || ValidMode("surname") {
		t.Fatal("ValidMode")
	}
}

func TestDisplayName(t *testing.T) {
	cases := []struct {
		m        Mode
		in, want string
	}{
		{Number, "Sam", ""},
		{Initial, "Sam", "S."},
		{Initial, " émile ", "É."},
		{Initial, "", ""},
		{First, "Sam", "Sam"},
		{First, "Mary Ann", "Mary"}, // only the first word: never a second name or surname
		{First, "", ""},
		{First, strings.Repeat("a", 60), strings.Repeat("a", MaxNameRunes)},
	}
	for _, c := range cases {
		if got := DisplayName(c.m, c.in); got != c.want {
			t.Errorf("DisplayName(%s, %q) = %q, want %q", c.m, c.in, got, c.want)
		}
	}
}

func TestWaitMinutes(t *testing.T) {
	if w := WaitMinutes(t0, t0.Add(-time.Minute)); w != 0 {
		t.Fatal(w)
	}
	if w := WaitMinutes(t0, t0.Add(90*time.Second)); w != 2 { // rounded up
		t.Fatal(w)
	}
	if w := WaitMinutes(t0, t0.Add(25*time.Minute)); w != 25 {
		t.Fatal(w)
	}
}

func in(n int) Input {
	var next []Entry
	for i := 0; i < n; i++ {
		next = append(next, Entry{No: int64(i + 2), FirstName: "Alex", Start: t0.Add(time.Duration(i*10) * time.Minute), Known: true})
	}
	return Input{Now: t0, Mode: Initial, Calling: &Call{No: 1, FirstName: "Sam", Resource: "Chair 2", At: t0.Add(-5 * time.Second)}, Next: next}
}

func TestBuild_ShapeAndPrivacy(t *testing.T) {
	s := Build(in(2))
	b, _ := json.Marshal(s)
	got := string(b)
	want := `{"as_of":"2026-01-14T10:00:00Z","calling":{"no":1,"name":"S.","resource":"Chair 2","fresh":true},"next":[{"no":2,"name":"A.","wait_min":0},{"no":3,"name":"A.","wait_min":10}]}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if strings.Contains(got, "Sam") || strings.Contains(got, "Alex") {
		t.Fatal("a first name leaked in initial mode")
	}
}

func TestBuild_NumberModeHasNoNames(t *testing.T) {
	i := in(3)
	i.Mode = Number
	b, _ := json.Marshal(Build(i))
	if strings.Contains(string(b), `"name"`) {
		t.Fatalf("names in number mode: %s", b)
	}
}

func TestBuild_NextCappedAtFive(t *testing.T) {
	if n := len(Build(in(9)).Next); n != MaxNext {
		t.Fatalf("next = %d, want %d", n, MaxNext)
	}
}

func TestBuild_UnknownWaitIsNull(t *testing.T) {
	i := in(1)
	i.Next[0].Known = false
	s := Build(i)
	if s.Next[0].WaitMin != nil {
		t.Fatal("an unknown estimate must not show a wait")
	}
}

func TestBuild_CallFreshAndExpiry(t *testing.T) {
	i := in(0)
	i.Calling.At = t0.Add(-CallCard - time.Second)
	if s := Build(i); s.Calling == nil || s.Calling.Fresh {
		t.Fatal("an older call stays shown but is no longer the call card")
	}
	i.Calling.At = t0.Add(-ShowCallFor - time.Second)
	if s := Build(i); s.Calling != nil {
		t.Fatal("a call older than ShowCallFor is not shown")
	}
}

func TestBuild_EmptyNextIsArray(t *testing.T) {
	b, _ := json.Marshal(Build(Input{Now: t0}))
	if string(b) != `{"as_of":"2026-01-14T10:00:00Z","next":[]}` {
		t.Fatal(string(b))
	}
}

// The snapshot stays within 8 KiB whatever the input (card 8344).
func TestBuild_BoundedSize(t *testing.T) {
	i := in(50)
	i.Mode = First
	i.Calling.Resource = strings.Repeat("R", 5000)
	for k := range i.Next {
		i.Next[k].FirstName = strings.Repeat("N", 500)
		i.Next[k].No = 1 << 60
	}
	b, err := json.Marshal(Build(i))
	if err != nil || len(b) > MaxBytes {
		t.Fatalf("%d bytes (max %d), %v", len(b), MaxBytes, err)
	}
	if got := []rune(Build(i).Calling.Resource); len(got) != MaxResourceRunes {
		t.Fatalf("resource label not cut: %d", len(got))
	}
}
