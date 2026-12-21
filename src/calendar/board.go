package calendar

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/universaltill/ut-plugin-page-appointments/src/board"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// ViewBoard is the read-only queue board for a screen customers see
// (ut-docs#8344, route A: the till's own second screen, offline).
const ViewBoard = "appointments.board"

// Call is a stored call to a queued walk-in, or a skip (Count 0 when the
// entry was skipped without being called).
type Call struct {
	QueueID    string
	Seq        int64
	ResourceID string
	At         time.Time
	Count      int
	Skipped    bool
}

// QueueCaller is implemented by a Store that keeps queue calls and the daily
// ticket counter (ut-docs#8344). A Store without it keeps the 0.4.0 queue:
// no call buttons, tickets numbered from the queue.
type QueueCaller interface {
	// Calls lists today's calls and skips, newest first.
	Calls() ([]Call, error)
	// RecordCall stores a call or a recall (counts up, clears a skip).
	RecordCall(Call) error
	// Skip marks an entry as passed over; it stays in the queue.
	Skip(queueID string, seq int64, at time.Time) error
	// NextTicket hands out today's next ticket number, above floor.
	NextTicket(floor int64) (int64, error)
}

// Prefs are the shop's display settings: the label pack (ut-docs#8354) and
// how the board names a person (ut-docs#8344).
type Prefs struct {
	LabelPack  string
	BoardNames string
	// BoardRefreshS is the board's redraw timer (0 = off).
	BoardRefreshS int
}

// DisplayPrefs is implemented by a Store that reads the display settings. A
// Store without it gets the defaults (generic pack, initials).
type DisplayPrefs interface {
	Display() (Prefs, error)
}

// maxCallRows bounds the per-row call buttons: only the head of the queue is
// called, and the page stays under the component limit.
const maxCallRows = 5

func (e *env) caller() (QueueCaller, bool) {
	c, ok := e.deps.Store.(QueueCaller)
	return c, ok
}

// word is a label-pack word in the operator's language.
func (e *env) word(n labels.Noun) Component { return Key(e.pack.Key(n)) }

// wordS is the pack's word for a noun as text (for a literal or a sentence).
func (e *env) wordS(n labels.Noun) string { return e.t.s(e.pack.Key(n)) }

// noun is the pack's word inside an English sentence ("Add a staff member
// ..."): the first letter lowered. Other languages keep the word as their
// pack writes it (a German noun stays capitalised).
func (e *env) noun(n labels.Noun) string {
	w := e.wordS(n)
	if !strings.HasPrefix(e.t.locale, "en") || w == "" {
		return w
	}
	r, size := utf8.DecodeRuneInString(w)
	return string(unicode.ToLower(r)) + w[size:]
}

func ticketLabel(w Queued, name string) string {
	if name == "" {
		return fmt.Sprintf("%d", w.Seq)
	}
	return fmt.Sprintf("%d %s", w.Seq, name)
}

// callsByID indexes today's calls by queue id. latest is the newest row when
// it is a call; when the newest row is a skip there is no current call (the
// board never falls back to an older call someone may have answered).
func callsByID(cs []Call) (map[string]Call, *Call) {
	by := map[string]Call{}
	var newest *Call
	for i, c := range cs {
		by[c.QueueID] = c
		if newest == nil || c.At.After(newest.At) {
			newest = &cs[i]
		}
	}
	if newest == nil || newest.Skipped || newest.Count == 0 {
		return by, nil
	}
	return by, newest
}

// called reports whether an entry has been called and not skipped since.
func called(by map[string]Call, id string) bool {
	c, ok := by[id]
	return ok && !c.Skipped && c.Count > 0
}

// queueCalls is the staff side of the board in the queue panel: who is being
// called, "Call next", and Call / Call again / Skip on the head of the queue.
func (e *env) queueCalls(q []Queued) ([]Component, map[string]Call, error) {
	qc, ok := e.caller()
	if !ok {
		return nil, nil, nil
	}
	cs, err := qc.Calls()
	if err != nil {
		return nil, nil, err
	}
	by, latest := callsByID(cs)
	var out []Component
	if latest != nil && e.now.Sub(latest.At) <= board.ShowCallFor {
		if name, ok := e.callName(q, *latest); ok {
			out = append(out, notice("info", e.t.lit("appt.cal.q_now_calling", ticketLabel(Queued{Walkin: engine.Walkin{Seq: latest.Seq}}, name))))
		}
	}
	waiting := false
	for _, w := range q {
		if _, ok := by[w.ID]; !ok {
			waiting = true
			break
		}
	}
	if waiting {
		out = append(out, button("call_next", Key("appt.cal.q_call_next"), "primary"))
	}
	for _, w := range callRows(q, by) {
		tk := token(w.ID)
		if tk == "" {
			continue
		}
		lbl := ticketLabel(w, w.FirstName)
		if called(by, w.ID) {
			out = append(out,
				button("recall_"+tk, e.t.lit("appt.cal.q_recall", lbl), "secondary"),
				button("skip_"+tk, e.t.lit("appt.cal.q_skip", lbl), "secondary"))
		} else {
			out = append(out, button("call_"+tk, e.t.lit("appt.cal.q_call", lbl), "secondary"))
		}
	}
	return out, by, nil
}

// callRows picks the entries that get call buttons, at most maxCallRows, in
// queue order: the most recently called (still waiting) first, and always
// the next entry not yet called or skipped, so Call again / Skip stay
// reachable however many people were called and not yet seated.
func callRows(q []Queued, by map[string]Call) []Queued {
	pick := map[string]bool{}
	for _, w := range q {
		if _, ok := by[w.ID]; !ok {
			pick[w.ID] = true // the next one to call
			break
		}
	}
	var cs []Call
	for _, w := range q {
		if called(by, w.ID) {
			cs = append(cs, by[w.ID])
		}
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].At.After(cs[j].At) })
	for _, c := range cs {
		if len(pick) >= maxCallRows {
			break
		}
		pick[c.QueueID] = true
	}
	for _, w := range q { // then skipped and later entries, in order
		if len(pick) >= maxCallRows {
			break
		}
		pick[w.ID] = true
	}
	var out []Queued
	for _, w := range q {
		if pick[w.ID] {
			out = append(out, w)
		}
	}
	return out
}

// callName finds the first name of a called entry: the queue, or the seated
// row (a seated walk-in keeps the queue id) while it is still only checked
// in. ok is false when the entry is gone (removed from the queue and never
// seated) or already being served.
func (e *env) callName(q []Queued, c Call) (string, bool) {
	for _, w := range q {
		if w.ID == c.QueueID {
			return w.FirstName, true
		}
	}
	b, ok, err := e.deps.Store.Booking(c.QueueID)
	if err != nil || !ok || b.State != engine.CheckedIn {
		return "", false
	}
	return b.FirstName, true
}

// queueCall handles call_next, call_<tk>, recall_<tk> and skip_<tk>.
func (e *env) queueCall(name string) (*Document, error) {
	qc, ok := e.caller()
	if !ok {
		return e.walkinsDocument(e.errNotice(engine.ErrInvalid))
	}
	q, err := e.orderedQueue()
	if err != nil {
		return nil, err
	}
	cs, err := qc.Calls()
	if err != nil {
		return nil, err
	}
	by, _ := callsByID(cs)
	idx := -1
	switch {
	case name == "call_next":
		for i, w := range q {
			if _, ok := by[w.ID]; !ok {
				idx = i
				break
			}
		}
		if idx < 0 {
			return e.walkinsDocument(notice("info", Key("appt.cal.q_nobody_to_call")))
		}
	default:
		tk := name[strings.IndexByte(name, '_')+1:]
		for i, w := range q {
			if token(w.ID) == tk {
				idx = i
			}
		}
		if idx < 0 {
			return e.walkinsDocument(e.errNotice(errGone))
		}
	}
	w := q[idx]
	lbl := ticketLabel(w, w.FirstName)
	if strings.HasPrefix(name, "skip_") {
		if err := qc.Skip(w.ID, w.Seq, e.now); err != nil {
			return nil, err
		}
		return e.walkinsDocument(notice("info", e.t.lit("appt.cal.q_skipped", lbl)))
	}
	ests, err := e.estimates(q)
	if err != nil {
		return nil, err
	}
	res := ""
	if est := ests[idx]; est.OK && !est.Start.After(ceilMinute(e.now)) {
		res = est.ResourceID
	}
	if err := qc.RecordCall(Call{QueueID: w.ID, Seq: w.Seq, ResourceID: res, At: e.now}); err != nil {
		return nil, err
	}
	if res == "" {
		return e.walkinsDocument(notice("info", e.t.lit("appt.cal.q_called", lbl)))
	}
	return e.walkinsDocument(notice("info", e.t.lit("appt.cal.q_called_to", lbl, e.staffName(res))))
}

// boardSnapshot builds the bounded board data (numbers and, per setting,
// initials or first names only): the same snapshot a later cloud screen link
// gets (card 8344 route B).
func (e *env) boardSnapshot() (board.Snapshot, error) {
	q, err := e.orderedQueue()
	if err != nil {
		return board.Snapshot{}, err
	}
	ests, err := e.estimates(q)
	if err != nil {
		return board.Snapshot{}, err
	}
	in := board.Input{Now: e.now, Mode: e.mode}
	by := map[string]Call{}
	if qc, ok := e.caller(); ok {
		cs, err := qc.Calls()
		if err != nil {
			return board.Snapshot{}, err
		}
		var latest *Call
		by, latest = callsByID(cs)
		if latest != nil {
			if name, ok := e.callName(q, *latest); ok {
				res := ""
				if s, ok := e.staffByID(latest.ResourceID); ok {
					res = s.Name
				}
				in.Calling = &board.Call{No: latest.Seq, FirstName: name, Resource: res, At: latest.At}
			}
		}
	}
	for i, w := range q {
		if _, ok := by[w.ID]; ok { // called or skipped: not waiting on the board
			continue
		}
		in.Next = append(in.Next, board.Entry{No: w.Seq, FirstName: w.FirstName, Start: ests[i].Start, Known: ests[i].OK})
	}
	return board.Build(in), nil
}

func boardTicket(no int64, name string) string {
	if name == "" {
		return fmt.Sprintf("%d", no)
	}
	return fmt.Sprintf("%d %s", no, name)
}

// boardDocument is the TV board: large stat tiles for the call, the next
// walk-ins with their wait, when it was drawn, and a refresh button. It
// carries no action that changes anything.
func (e *env) boardDocument() (*Document, error) {
	s, err := e.boardSnapshot()
	if err != nil {
		return nil, err
	}
	title := Key("appointments.nav.board")
	if e.deps.ShopName != nil {
		if n := strings.TrimSpace(e.deps.ShopName()); n != "" {
			title = Lit(n)
		}
	}
	var cs []Component
	if c := s.Calling; c != nil {
		who := boardTicket(c.No, c.Name)
		if c.Fresh {
			if c.Resource != "" {
				cs = append(cs, notice("info", e.t.lit("appt.cal.board_call_card_to", who, c.Resource)))
			} else {
				cs = append(cs, notice("info", e.t.lit("appt.cal.board_call_card", who)))
			}
		}
		tiles := []Component{{"label": Key("appt.cal.board_now"), "value": who}}
		if c.Resource != "" {
			tiles = append(tiles, Component{"label": Key("appt.cal.board_go_to"), "value": c.Resource})
		}
		cs = append(cs, statTiles(tiles...))
	} else {
		cs = append(cs, statTiles(Component{"label": Key("appt.cal.board_now"), "value": e.t.s("appt.cal.board_none")}))
	}
	cs = append(cs, heading(Key("appt.cal.board_next")))
	if len(s.Next) == 0 {
		cs = append(cs, emptyState(Key("appt.cal.q_empty"), Key("appt.cal.board_empty_body")))
	} else {
		named := e.mode != board.Number
		cols := []Component{Key("appt.cal.board_col_ticket")}
		kinds := []string{"number"}
		if named {
			cols, kinds = append(cols, e.word(labels.Person)), append(kinds, "text")
		}
		cols, kinds = append(cols, Key("appt.cal.board_col_wait")), append(kinds, "text")
		rows := make([][]any, 0, len(s.Next))
		for _, r := range s.Next {
			row := []any{float64(r.No)}
			if named {
				row = append(row, r.Name)
			}
			row = append(row, e.waitText(r.WaitMin))
			rows = append(rows, row)
		}
		cs = append(cs, table(cols, kinds, rows))
	}
	cs = append(cs, para(e.t.lit("appt.cal.board_updated", e.hm(e.now))),
		button("board_refresh", Key("appt.cal.board_refresh"), "secondary"))
	doc := &Document{Version: 1, Title: title, Components: cs}
	if n := e.refreshS; n >= minRefreshS && n <= maxRefreshS {
		doc.Refresh = &Refresh{EverySeconds: n}
	}
	return doc, nil
}

func (e *env) waitText(w *int) string {
	switch {
	case w == nil:
		return e.t.s("appt.cal.board_wait_unknown")
	case *w == 0:
		return e.t.s("appt.cal.board_wait_now")
	}
	if *w > boardFromAfterMin {
		// before opening (or a long wait) a clock time reads better than
		// "about 420 min" (hand test 2026-12-16)
		return e.t.s("appt.cal.board_wait_from", e.whenText(e.now.Add(time.Duration(*w)*time.Minute)))
	}
	return e.t.s("appt.cal.board_wait_min", *w)
}

// boardFromAfterMin: a longer wait shows "from HH:MM" instead of minutes.
const boardFromAfterMin = 60

func statTiles(tiles ...Component) Component {
	return Component{"type": "stat_tiles", "tiles": tiles}
}
