// Package store is the plugin's persistence layer: SQL migrations, a
// repository over a small DB interface, retention purge and input validation.
//
// The repository is written against DB, which has the shape of the host's
// plugindb Store (Exec returns rows affected, Query returns a JSON array of
// row objects). On a till it runs over the host functions db_exec / db_query
// (ABI 2, ut-docs#3157; package hostdb). Tests use memdb (a statement-level
// double) and, where the sqlite3 command is installed, real SQLite; the
// packaged artifact is also run against the real host (scripts/realhost.sh).
//
// The host runs one statement per call and refuses BEGIN/COMMIT, so no write
// is atomic across statements. Writes are ordered so that a crash leaves
// either nothing visible or a state Reconcile repairs, and a retry is
// idempotent (see Repository). Two writes are not repaired automatically: the
// delete-then-insert of working hours and of a service's resources; a crash
// between the two leaves partial hours until the form is saved again.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/universaltill/ut-plugin-page-appointments/src/flat"
)

// DB is the subset of the host database the repository needs. Placeholders
// are numbered (?1, ?2, ...). Times are Unix seconds (UTC), booleans 0/1.
type DB interface {
	// Exec runs one write statement and returns the rows affected.
	Exec(ctx context.Context, q string, args ...any) (int64, error)
	// Query runs one statement and returns the rows as a JSON array of
	// objects keyed by column name (or alias).
	Query(ctx context.Context, q string, args ...any) ([]byte, error)
}

// row is one row of an answer: its columns, which all rows of the answer
// share, and its values.
type row struct {
	*columns
	vals []flat.Value
}

// columns are the names of an answer's columns. They are mostly read in the
// order they were asked for, so the search for one starts after the last one
// found: cheaper than a map in an interpreted guest (ut-docs#8351).
type columns struct {
	names []string
	next  int
}

func (r row) val(k string) flat.Value {
	n := len(r.names)
	for j := range n {
		i := r.next + j
		if i >= n {
			i -= n
		}
		if r.names[i] == k {
			r.next = i + 1
			return r.vals[i]
		}
	}
	return flat.Value{}
}

func (r row) str(k string) string {
	if v := r.val(k); v.Kind == flat.String {
		return v.Text
	}
	return ""
}

func (r row) i64(k string) int64 {
	switch v := r.val(k); v.Kind {
	case flat.Number:
		if t := v.Text; len(t) < 19 {
			n := int64(0)
			for i := 0; i < len(t); i++ {
				if t[i] < '0' || t[i] > '9' {
					n = -1
					break
				}
				n = n*10 + int64(t[i]-'0')
			}
			if n >= 0 {
				return n
			}
		}
		n, err := strconv.ParseInt(v.Text, 10, 64)
		if err != nil {
			f, _ := strconv.ParseFloat(v.Text, 64)
			return int64(f)
		}
		return n
	case flat.Bool:
		if v.Text == "true" {
			return 1
		}
	}
	return 0
}

func (r row) flag(k string) bool { return r.i64(k) != 0 }

// query runs q and reads the rows, keeping integers exact.
func query(ctx context.Context, db DB, q string, args ...any) ([]row, error) {
	b, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, nil
	}
	if rows, ok := flatRows(string(b)); ok {
		return rows, nil
	}
	return jsonRows(b)
}

// flatRows reads the answer the host gives, rows of plain values, with the
// fast reader. Anything else is left to jsonRows.
func flatRows(b string) ([]row, bool) {
	t, ok := flat.Table(b)
	if !ok {
		return nil, false
	}
	cols := &columns{names: t.Cols}
	rows := make([]row, len(t.Vals))
	for i, vals := range t.Vals {
		rows[i] = row{cols, vals}
	}
	return rows, true
}

// jsonRows reads rows of any shape with encoding/json. A nested value reads
// as null: no column is read as one.
func jsonRows(b []byte) ([]row, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var ms []map[string]any
	if err := dec.Decode(&ms); err != nil {
		return nil, fmt.Errorf("store: decode rows: %w", err)
	}
	var rows []row
	if ms != nil {
		rows = make([]row, len(ms))
	}
	for i, m := range ms {
		r := row{columns: &columns{}}
		for k, v := range m {
			var x flat.Value
			switch v := v.(type) {
			case string:
				x = flat.Value{Kind: flat.String, Text: v}
			case json.Number:
				x = flat.Value{Kind: flat.Number, Text: v.String()}
			case bool:
				x = flat.Value{Kind: flat.Bool, Text: strconv.FormatBool(v)}
			}
			r.names = append(r.names, k)
			r.vals = append(r.vals, x)
		}
		rows[i] = r
	}
	return rows, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
