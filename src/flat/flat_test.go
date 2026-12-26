package flat

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// std reads one object as encoding/json does.
func std(m map[string]any) (map[string]Value, bool) {
	out := map[string]Value{}
	for k, v := range m {
		switch x := v.(type) {
		case nil:
			out[k] = Value{}
		case string:
			out[k] = Value{String, x}
		case json.Number:
			out[k] = Value{Number, x.String()}
		case bool:
			out[k] = Value{Bool, map[bool]string{true: "true", false: "false"}[x]}
		default:
			return nil, false
		}
	}
	return out, true
}

func unmarshal(s string, v any) error {
	if !json.Valid([]byte(s)) {
		return errInvalid
	}
	d := json.NewDecoder(bytes.NewReader([]byte(s)))
	d.UseNumber()
	return d.Decode(v)
}

var errInvalid = json.Unmarshal([]byte("{"), new(any))

// check: what the fast reader reads is what encoding/json reads; it may
// decline, never differ or accept what encoding/json refuses.
func check(t *testing.T, s string) (object, table bool) {
	t.Helper()
	if got, ok := Object(s); ok {
		object = true
		var m map[string]any
		if err := unmarshal(s, &m); err != nil {
			t.Fatalf("Object read %q, encoding/json says %v", s, err)
		}
		if want, ok := std(m); !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("Object %q\n got %v\nwant %v", s, got, want)
		}
	}
	if got, ok := Table(s); ok {
		table = true
		var ms []map[string]any
		if err := unmarshal(s, &ms); err != nil {
			t.Fatalf("Table read %q, encoding/json says %v", s, err)
		}
		if len(ms) != len(got.Vals) {
			t.Fatalf("Table %q: %d rows, want %d", s, len(got.Vals), len(ms))
		}
		for i, m := range ms {
			row := map[string]Value{}
			for j, c := range got.Cols {
				row[c] = got.Vals[i][j]
			}
			if want, ok := std(m); !ok || !reflect.DeepEqual(row, want) {
				t.Fatalf("Table %q row %d\n got %v\nwant %v", s, i, row, want)
			}
		}
	}
	return object, table
}

var seeds = []string{
	`[]`, ` [ ] `, `{}`, `[{}]`, `[{},{}]`,
	`[{"id":"a","n":1,"x":null,"t":true,"f":false},{"id":"b","n":-20,"x":"y","t":false,"f":null}]`,
	"[{\"id\" : \"a\" ,\n\t\"n\": 1.5e3 }\r]", `{"a":"Zoë 田中 \"q\" \\ \/ \u003cb\u003e \ud83d\ude00 \n"}`,
	`{"a":"\ud800"}`, `{"a":0,"b":-0,"c":10,"d":0.1}`,
	// declined or refused
	``, `null`, `[`, `[{]`, `{"a"}`, `{"a":}`, `{"a":1,}`, `[{"a":1},]`, `[{"a":1}] x`, `{"a":01}`, `{"a":-}`, `{"a":+1}`, `{"a":1.}`, `{"a":.5}`,
	`{"a":1e}`, `{"a":nul}`, `{"a":nulls}`, `{"a":truefalse}`, `{"a":[1]}`, `{"a":{"b":1}}`, `{"a":1,"a":2}`, `[{"a":1,"a":2}]`, `[{"a":1},{"b":1}]`,
	`[{"a":1},{"a":1,"b":2}]`, `[1]`, `{"a":"x`, `{"a":"\`, `{"a":"\x"}`, `{"a":"\u12"}`, "{\"a\":\"\x01\"}", "{\"a\":\"\xff\"}", `{'a':1}`,
}

func TestReadsLikeEncodingJSON(t *testing.T) {
	read := 0
	for i, s := range seeds {
		o, tb := check(t, s)
		if o || tb {
			read++
		} else if i < 10 {
			t.Errorf("%q was not read", s)
		}
	}
	if read != 10 {
		t.Errorf("%d of the texts were read, want the first 10", read)
	}
}

func FuzzReadsLikeEncodingJSON(f *testing.F) {
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) { check(t, s) })
}
