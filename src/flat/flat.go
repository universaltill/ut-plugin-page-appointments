// Package flat reads flat JSON objects fast: the rows the till's database
// answers and the locale bundles, whose values are only strings, numbers,
// true, false or null. encoding/json, which reads any shape by reflection,
// took most of a calendar view's time in the wasm guest (ut-docs#8351).
//
// It reads a subset and never guesses: anything else (a nested value, broken
// JSON, text that is not UTF-8, a repeated key) is reported as not read, and
// the caller uses encoding/json, whose answer or error then stands.
package flat

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Kind is the JSON type of a value.
type Kind uint8

// The kinds of a flat value.
const (
	Null Kind = iota
	String
	Number
	Bool
)

// Value is one value: the decoded text of a string, the literal of a number
// or bool, "" for null. It shares the memory of the text that was read.
type Value struct {
	Kind Kind
	Text string
}

type reader struct {
	s string
	i int
}

func (r *reader) space() {
	for r.i < len(r.s) && (r.s[r.i] == ' ' || r.s[r.i] == '\n' || r.s[r.i] == '\t' || r.s[r.i] == '\r') {
		r.i++
	}
}

// eat skips c, with the space before it.
func (r *reader) eat(c byte) bool {
	r.space()
	if r.i < len(r.s) && r.s[r.i] == c {
		r.i++
		return true
	}
	return false
}

func (r *reader) str() (string, bool) {
	if !r.eat('"') {
		return "", false
	}
	start, escaped := r.i, false
	i, high := r.i, byte(0)
	for ; i < len(r.s); i++ {
		c := r.s[i]
		high |= c
		if c >= 0x20 && c != '"' && c != '\\' {
			continue
		}
		switch c {
		case '"':
			t := r.s[start:i]
			r.i = i + 1
			if high >= utf8.RuneSelf && !utf8.ValidString(t) {
				return "", false
			}
			if escaped {
				if u, ok := unescape(t); ok {
					return u, true
				}
				var out string
				if json.Unmarshal([]byte(r.s[start-1:r.i]), &out) != nil {
					return "", false
				}
				return out, true
			}
			return t, true
		case '\\':
			escaped = true
			i++
			if i < len(r.s) {
				high |= r.s[i]
			}
		default:
			return "", false
		}
	}
	return "", false
}

// unescape resolves the escapes of one character; false leaves \u and
// anything wrong to encoding/json.
func unescape(t string) (string, bool) {
	var out strings.Builder
	for {
		i := strings.IndexByte(t, '\\')
		if i < 0 {
			out.WriteString(t)
			return out.String(), true
		}
		if i+1 >= len(t) {
			return "", false
		}
		at := strings.IndexByte(`"\/bfnrt`, t[i+1])
		if at < 0 {
			return "", false
		}
		out.WriteString(t[:i])
		out.WriteByte("\"\\/\b\f\n\r\t"[at])
		t = t[i+2:]
	}
}

func (r *reader) value() (Value, bool) {
	r.space()
	rest := r.s[r.i:]
	switch {
	case rest == "":
		return Value{}, false
	case rest[0] == '"':
		t, ok := r.str()
		return Value{String, t}, ok
	case strings.HasPrefix(rest, "null"):
		r.i += 4
		return Value{}, true
	case strings.HasPrefix(rest, "true"):
		r.i += 4
		return Value{Bool, "true"}, true
	case strings.HasPrefix(rest, "false"):
		r.i += 5
		return Value{Bool, "false"}, true
	}
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	for n < len(rest) && strings.IndexByte("0123456789+-.eE", rest[n]) >= 0 {
		n++
	}
	if !number(rest[:n]) {
		return Value{}, false
	}
	r.i += n
	return Value{Number, rest[:n]}, true
}

// number reports whether t is a JSON number. A whole number is checked here;
// a fraction or exponent (rare in the plugin's data) by encoding/json.
func number(t string) bool {
	d := strings.TrimPrefix(t, "-")
	if d == "" || len(d) > 1 && d[0] == '0' && d[1] >= '0' && d[1] <= '9' {
		return false
	}
	for i := 0; i < len(d); i++ {
		if d[i] < '0' || d[i] > '9' {
			return json.Valid([]byte(t))
		}
	}
	return true
}

func (r *reader) object(cols []string, vals []Value) ([]string, []Value, bool) {
	if !r.eat('{') {
		return nil, nil, false
	}
	if r.eat('}') {
		return cols, vals, true
	}
	for {
		k, ok := r.str()
		if !ok || !r.eat(':') {
			return nil, nil, false
		}
		v, ok := r.value()
		if !ok {
			return nil, nil, false
		}
		cols, vals = append(cols, k), append(vals, v)
		if r.eat('}') {
			return cols, vals, true
		}
		if !r.eat(',') {
			return nil, nil, false
		}
	}
}

func (r *reader) end() bool { r.space(); return r.i == len(r.s) }

// Text reads one string.
func Text(s string) (string, bool) {
	r := &reader{s: s}
	t, ok := r.str()
	return t, ok && r.i == len(s)
}

// Object reads one flat object with distinct keys.
func Object(s string) (map[string]Value, bool) {
	r := &reader{s: s}
	cols, vals, ok := r.object(nil, nil)
	if !ok || !r.end() {
		return nil, false
	}
	out := make(map[string]Value, len(cols))
	for i, k := range cols {
		out[k] = vals[i]
	}
	return out, len(out) == len(cols)
}

// Rows are the objects of an array that all have the same distinct keys in
// the same order, as a database answers them.
type Rows struct {
	Cols []string
	Vals [][]Value // Vals[row][column of Cols]
}

// Table reads such an array ("[]" is no rows).
func Table(s string) (Rows, bool) {
	r := &reader{s: s}
	var out Rows
	if !r.eat('[') {
		return out, false
	}
	if r.eat(']') {
		return out, r.end()
	}
	cols, vals, ok := r.object(nil, nil)
	if !ok {
		return out, false
	}
	for i, c := range cols {
		for _, o := range cols[:i] {
			if o == c {
				return out, false
			}
		}
	}
	heads := make([]string, len(cols))
	for i, c := range cols {
		heads[i] = `"` + c + `":`
		if strings.ContainsAny(c, `"\\`) {
			heads[i] = "\x00" // written with escapes: no text begins so
		}
	}
	all := [][]Value{vals}
	for {
		if r.eat(']') {
			return Rows{cols, all}, r.end()
		}
		if !r.eat(',') {
			return out, false
		}
		if vals, ok = r.like(cols, heads); !ok {
			return out, false
		}
		all = append(all, vals)
	}
}

// like reads an object with exactly the keys cols, in that order; heads are
// the keys as the host writes them, compared in one go.
func (r *reader) like(cols, heads []string) ([]Value, bool) {
	if !r.eat('{') {
		return nil, false
	}
	vals := make([]Value, len(cols))
	for i, c := range cols {
		if i > 0 && !r.eat(',') {
			return nil, false
		}
		if strings.HasPrefix(r.s[r.i:], heads[i]) {
			r.i += len(heads[i])
		} else if k, ok := r.str(); !ok || k != c || !r.eat(':') {
			return nil, false
		}
		var ok bool
		if vals[i], ok = r.value(); !ok {
			return nil, false
		}
	}
	return vals, r.eat('}')
}
