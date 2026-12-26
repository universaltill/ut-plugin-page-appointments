package flat

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Map is a JSON object. View components are Maps, so that writing them needs
// no reflection.
type Map map[string]any

// Append appends v as JSON, byte for byte as json.Marshal writes it. It walks
// the shapes a view document is made of itself (maps by text key, slices,
// texts, whole numbers, bools) and asks encoding/json for everything else.
func Append(b []byte, v any) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return append(b, "null"...), nil
	case string:
		return appendString(b, x)
	case bool:
		return strconv.AppendBool(b, x), nil
	case int:
		return strconv.AppendInt(b, int64(x), 10), nil
	case int64:
		return strconv.AppendInt(b, x, 10), nil
	case Map:
		return appendMap(b, x)
	case []Map:
		return appendSlice(b, x == nil, len(x), func(i int) any { return x[i] })
	case map[string]string:
		return appendTexts(b, x)
	case map[string]any:
		return appendMap(b, x)
	case json.Marshaler:
		return appendStd(b, v)
	case []any:
		return appendSlice(b, x == nil, len(x), func(i int) any { return x[i] })
	}
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Map:
		// a named map[string]any, such as a view component
		if t := reflect.TypeFor[map[string]any](); r.Type().ConvertibleTo(t) {
			return appendMap(b, r.Convert(t).Interface().(map[string]any))
		}
	case reflect.Slice:
		if r.Type().Elem().Kind() == reflect.Map {
			return appendSlice(b, r.IsNil(), r.Len(), func(i int) any { return r.Index(i).Interface() })
		}
	}
	return appendStd(b, v)
}

func appendStd(b []byte, v any) ([]byte, error) {
	j, err := json.Marshal(v)
	return append(b, j...), err
}

func appendMap(b []byte, m map[string]any) ([]byte, error) {
	if m == nil {
		return append(b, "null"...), nil
	}
	var few [16]pair[any]
	b = append(b, '{')
	var err error
	for i, p := range sorted(few[:0], m) {
		if i > 0 {
			b = append(b, ',')
		}
		if b, err = appendString(b, p.key); err != nil {
			return b, err
		}
		if b, err = Append(append(b, ':'), p.val); err != nil {
			return b, err
		}
	}
	return append(b, '}'), nil
}

func appendTexts(b []byte, m map[string]string) ([]byte, error) {
	if m == nil {
		return append(b, "null"...), nil
	}
	var few [8]pair[string]
	b = append(b, '{')
	var err error
	for i, p := range sorted(few[:0], m) {
		if i > 0 {
			b = append(b, ',')
		}
		if b, err = appendString(b, p.key); err != nil {
			return b, err
		}
		if b, err = appendString(append(b, ':'), p.val); err != nil {
			return b, err
		}
	}
	return append(b, '}'), nil
}

type pair[V any] struct {
	key string
	val V
}

// sorted is m in the order of its keys, in ps where it fits.
func sorted[V any](ps []pair[V], m map[string]V) []pair[V] {
	for k, v := range m {
		ps = append(ps, pair[V]{k, v})
	}
	if len(ps) > 16 {
		slices.SortFunc(ps, func(a, b pair[V]) int { return strings.Compare(a.key, b.key) })
		return ps
	}
	for i := 1; i < len(ps); i++ {
		for j := i; j > 0 && ps[j].key < ps[j-1].key; j-- {
			ps[j], ps[j-1] = ps[j-1], ps[j]
		}
	}
	return ps
}

func appendSlice(b []byte, null bool, n int, at func(int) any) ([]byte, error) {
	if null {
		return append(b, "null"...), nil
	}
	b = append(b, '[')
	var err error
	for i := range n {
		if i > 0 {
			b = append(b, ',')
		}
		if b, err = Append(b, at(i)); err != nil {
			return b, err
		}
	}
	return append(b, ']'), nil
}

func appendString(b []byte, s string) ([]byte, error) {
	plain := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '?' && c < 0x7f && c != '\\' || c >= '\'' && c <= ';' || c == ' ' {
			continue
		}
		// 0xe2 begins the line separators encoding/json escapes (and others)
		if c == 0xe2 && i+2 < len(s) && s[i+1] == 0x80 && s[i+2]&^1 == 0xa8 {
			return appendStd(b, s)
		}
		plain = plain && c < utf8.RuneSelf
		if c < 0x20 || c == 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return appendStd(b, s)
		}
	}
	if !plain && !utf8.ValidString(s) {
		return appendStd(b, s)
	}
	return append(append(append(b, '"'), s...), '"'), nil
}
