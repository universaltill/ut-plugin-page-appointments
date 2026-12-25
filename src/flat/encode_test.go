package flat

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

type part map[string]any

type own map[string]any

func (own) MarshalJSON() ([]byte, error) { return []byte(`"own"`), nil }

func TestAppend_AsEncodingJSON(t *testing.T) {
	for _, v := range []any{
		nil, "", "plain", "a \"b\" \\ <i>&</i> \n \x7f Zoë 田中 \u2028", "\xff", "\u2029x",
		// each character that is escaped, as the only one in its text
		"<", "a < b", ">", "&", "\"", "\\", "\n", "\x00", "\x1f", "\x7f", "\u2028",
		"a\u2027 \u202a – ·", "\xe2\x80", "é\xe2\x80", true, false, 0, -12, int64(math.MinInt64), 1.5, 1e21, uint8(3),
		map[string]any(nil), map[string]any{}, []any(nil), []any{}, []part(nil), []part{}, part(nil),
		part{"z": 1, "a": part{"literal": "x"}, "<k>": nil, "é": []part{{"b": true}, nil}, "m": []map[string]any{{"q": 1}}},
		map[string]string{"b": "1", "a": "2"}, map[int]int{2: 1}, []string{"a", "<"}, []int{1, 2}, [][]part{{{"a": 1}}},
		own{"a": 1}, part{"o": own{}}, []own{{}}, json.RawMessage(`{"a": 1}`), json.Number("12"), struct {
			A int `json:"a,omitempty"`
			B string
		}{B: "x"}, &struct{ P *int }{}, time.Date(2026, 1, 14, 0, 0, 0, 0, time.UTC),
	} {
		want, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := Append(nil, v); err != nil || string(got) != string(want) {
			t.Errorf("%#v\n got %s (%v)\nwant %s", v, got, err, want)
		}
	}
	for _, v := range []any{make(chan int), part{"a": math.NaN()}, []any{func() {}}, []part{{"f": math.Inf(1)}}} {
		if _, err := Append(nil, v); err == nil {
			t.Errorf("%T was written, encoding/json refuses it", v)
		}
	}
}

func FuzzAppendString(f *testing.F) {
	for _, s := range []string{"a", "Zoë – ·", "\u2028", "\xe2\x80", "<\x7f>"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		want, _ := json.Marshal(s)
		if got, err := Append(nil, s); err != nil || string(got) != string(want) {
			t.Fatalf("%q: got %s (%v), want %s", s, got, err, want)
		}
	})
}
