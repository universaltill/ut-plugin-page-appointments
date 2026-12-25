package store

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// The rows of the host's answers, read fast, are the rows encoding/json reads.
func TestFlatRows_AsEncodingJSON(t *testing.T) {
	for _, s := range []string{
		`[]`,
		`[{"id":"a","n":9007199254740993,"f":1.5,"x":null,"b":true},{"id":"Zoë \"q\"","n":-1,"f":0.25,"x":"y","b":false}]`,
	} {
		d := json.NewDecoder(bytes.NewReader([]byte(s)))
		d.UseNumber()
		var want []row
		if err := d.Decode(&want); err != nil {
			t.Fatal(err)
		}
		if got, ok := flatRows(s); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s\n got %v (read: %v)\nwant %v", s, got, ok, want)
		}
	}
	if _, ok := flatRows(`[{"a":[1]}]`); ok {
		t.Error("a nested value was read as a row")
	}
}
