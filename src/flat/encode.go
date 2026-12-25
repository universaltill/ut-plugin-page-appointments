package flat

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"unicode/utf8"
)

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
	case json.Marshaler:
		return appendStd(b, v)
	case map[string]any:
		return appendMap(b, x)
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
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	b = append(b, '{')
	var err error
	for i, k := range keys {
		if i > 0 {
			b = append(b, ',')
		}
		if b, err = appendString(b, k); err != nil {
			return b, err
		}
		if b, err = Append(append(b, ':'), m[k]); err != nil {
			return b, err
		}
	}
	return append(b, '}'), nil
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
