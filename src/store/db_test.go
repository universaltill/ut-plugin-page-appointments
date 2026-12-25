package store

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/flat"
)

// The rows of the host's answers, read fast or by jsonRows, are the rows
// encoding/json reads, whatever order the columns are asked for in.
func TestFlatRows_AsEncodingJSON(t *testing.T) {
	for _, s := range []string{
		`[]`,
		`[{"id":"a","n":9007199254740993,"f":1.5,"x":null,"b":true},{"id":"Zoë \"q\"","n":-1,"f":0.25,"x":"y","b":false}]`,
		`[{"n":0,"id":"9","f":-2.75,"b":true,"x":""},{"n":9223372036854775807,"id":"","f":1e3,"b":false,"x":"x"},{"n":-9223372036854775808,"id":"5","f":123456789012345678,"b":true,"x":null}]`,
	} {
		d := json.NewDecoder(bytes.NewReader([]byte(s)))
		d.UseNumber()
		var want []map[string]any
		if err := d.Decode(&want); err != nil {
			t.Fatal(err)
		}
		fast, ok := flatRows(s)
		if !ok {
			t.Fatalf("%s: not read", s)
		}
		std, err := jsonRows([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		for how, got := range map[string][]row{"fast": fast, "encoding/json": std} {
			if len(got) != len(want) {
				t.Fatalf("%s: %s: %d rows, want %d", s, how, len(got), len(want))
			}
			for i, w := range want {
				for _, k := range []string{"id", "n", "f", "x", "b", "none", "f", "id", "b", "n"} {
					str, _ := w[k].(string)
					var n int64
					switch v := w[k].(type) {
					case json.Number:
						var err error
						if n, err = v.Int64(); err != nil {
							f, _ := v.Float64()
							n = int64(f)
						}
					case bool:
						if v {
							n = 1
						}
					}
					r := got[i]
					if r.str(k) != str || r.i64(k) != n || r.flag(k) != (n != 0) || (r.val(k).Kind == flat.Null) != (w[k] == nil) {
						t.Errorf("%s: %s: row %d, %s: %q, %d, %v, want %q, %d", s, how, i, k, r.str(k), r.i64(k), r.flag(k), str, n)
					}
				}
			}
		}
	}
	if _, ok := flatRows(`[{"a":[1]}]`); ok {
		t.Error("a nested value was read as a row")
	}
	if _, err := jsonRows([]byte(`{`)); err == nil {
		t.Error("broken JSON was read")
	}
}
