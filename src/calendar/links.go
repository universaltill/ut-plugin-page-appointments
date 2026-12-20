package calendar

import (
	"errors"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// --- the signed-in person's own calendar -------------------------------

// StaffLink ties a till sign-in (the host's opaque user id) to one person
// of the calendar. A manager makes it; it only narrows what that sign-in
// sees here (a non-manager linked to a person sees that person's bookings
// only). It never creates, changes or reads a till user.
type StaffLink struct {
	ResourceID string
	UserID     string
	LinkedBy   string
	At         time.Time
}

// ErrLinked: the person or the sign-in already has a link (one to one).
var ErrLinked = errors.New("linked")

// StaffLinker is implemented by a Store that keeps staff links (migration
// 0007). Without it the calendar has no "my calendar" and no link page.
type StaffLinker interface {
	StaffLinks() ([]StaffLink, error)
	LinkStaff(StaffLink) error
	UnlinkStaff(resourceID string) error
}

// TillUser is one row of the till's users.list.v1 view: id, display name,
// active; never a username, role or PIN.
type TillUser struct {
	ID     string
	Name   string
	Active bool
}

func (e *env) linker() (StaffLinker, bool) {
	l, ok := e.deps.Store.(StaffLinker)
	return l, ok
}

// loadMe finds the person linked to the signed-in operator.
func (e *env) loadMe() error {
	l, ok := e.linker()
	if !ok || e.op == nil || e.op.UserID == "" {
		return nil
	}
	ls, err := l.StaffLinks()
	if err != nil {
		return err
	}
	for _, k := range ls {
		if k.UserID != e.op.UserID {
			continue
		}
		if s, ok := e.staffByID(k.ResourceID); ok {
			e.me = &s
			e.mineOnly = !e.op.IsManager()
		}
	}
	return nil
}

// mineOK reports whether the operator may see a booking: always, unless the
// sign-in is scoped to one person and the booking is not on them.
func (e *env) mineOK(b Booking) bool {
	return !e.mineOnly || engine.HoldsResource(b.Appointment, e.me.ID)
}

var errNotYours = errors.New("not_yours")

// --- manager: link people to sign-ins ----------------------------------

func (e *env) linksDocument(lead ...Component) (*Document, error) {
	doc := &Document{Version: 1, Title: Key("appt.cal.links.title")}
	doc.Components = append(doc.Components, lead...)
	doc.Components = append(doc.Components, heading(Key("appt.cal.links.title")), para(Key("appt.cal.links.intro")))
	back := button("cal_d_"+compactDate(e.today())+"_all", Key("appt.cal.back"), "secondary")
	if !e.op.IsManager() {
		doc.Components = append(doc.Components, e.errNotice(errManagerRequired), back)
		return doc, nil
	}
	l, ok := e.linker()
	if !ok {
		doc.Components = append(doc.Components, back)
		return doc, nil
	}
	ls, err := l.StaffLinks()
	if err != nil {
		return nil, err
	}
	var users []TillUser
	usersOK := false
	if e.deps.Users != nil {
		if us, err := e.deps.Users(); err == nil {
			users, usersOK = us, true
		}
	}
	userName := func(id string) string {
		for _, u := range users {
			if u.ID == id {
				return u.Name
			}
		}
		return e.t.s("appt.cal.links.unknown_user")
	}
	linkedRes, linkedUser := map[string]bool{}, map[string]bool{}
	var rows [][]any
	for _, k := range ls {
		linkedRes[k.ResourceID], linkedUser[k.UserID] = true, true
		rows = append(rows, []any{e.staffName(k.ResourceID), userName(k.UserID)})
	}
	if len(rows) > 0 {
		doc.Components = append(doc.Components, table(
			[]Component{e.word(labels.Practitioner), Key("appt.cal.links.col_user")}, []string{"text", "text"}, rows))
		for _, k := range ls {
			if tk := token(k.ResourceID); tk != "" {
				doc.Components = append(doc.Components, button("unlink_"+tk, e.t.lit("appt.cal.links.unlink", e.staffName(k.ResourceID)), "secondary"))
			}
		}
	} else {
		doc.Components = append(doc.Components, emptyState(Key("appt.cal.links.none"), Key("appt.cal.links.none_body")))
	}
	if !usersOK {
		doc.Components = append(doc.Components, notice("warn", Key("appt.cal.links.no_users")), back)
		return doc, nil
	}
	var people, signins []Component
	for _, s := range e.leadStaff() {
		if !linkedRes[s.ID] {
			people = append(people, option(s.ID, Lit(s.Name)))
		}
	}
	for _, u := range users {
		if linkable(u) && !linkedUser[u.ID] {
			signins = append(signins, option(u.ID, Lit(u.Name)))
		}
	}
	if len(people) > maxOptions {
		people = people[:maxOptions]
	}
	if len(signins) > maxOptions {
		signins = signins[:maxOptions]
	}
	if len(people) > 0 && len(signins) > 0 {
		doc.Components = append(doc.Components, form("link", Key("appt.cal.links.link"),
			field("person", e.word(labels.Practitioner), "select", true, nil, people),
			field("user", Key("appt.cal.links.col_user"), "select", true, nil, signins)))
	} else {
		doc.Components = append(doc.Components, para(Key("appt.cal.links.nothing_to_link")))
	}
	doc.Components = append(doc.Components, para(Key("appt.cal.links.no_login")), back)
	return doc, nil
}

// kioskUserID is the till's self-order kiosk sign-in: a screen for
// customers, never a person to link (tester (g) 2026-12-17; users.list.v1
// lists it like any sign-in).
const kioskUserID = "kiosk"

func linkable(u TillUser) bool { return u.Active && u.ID != "" && u.ID != kioskUserID }

func (e *env) linkAct(a Ask) (*Document, error) {
	if !e.op.IsManager() {
		return e.linksDocument(e.errNotice(errManagerRequired))
	}
	l, ok := e.linker()
	if !ok {
		return e.linksDocument()
	}
	if a.Action == "link" {
		s, ok := e.staffByID(formStr(a.Form, "person"))
		uid := formStr(a.Form, "user")
		if !ok || !e.isWho(s) || uid == "" || e.deps.Users == nil {
			return e.linksDocument(e.errNotice(engine.ErrInvalid))
		}
		us, err := e.deps.Users()
		if err != nil {
			return e.linksDocument(notice("warn", Key("appt.cal.links.no_users")))
		}
		name := ""
		for _, u := range us {
			if u.ID == uid && linkable(u) {
				name = u.Name
			}
		}
		if name == "" {
			return e.linksDocument(e.errNotice(engine.ErrInvalid))
		}
		err = l.LinkStaff(StaffLink{ResourceID: s.ID, UserID: uid, LinkedBy: e.op.ActorID(), At: e.now})
		if errors.Is(err, ErrLinked) {
			return e.linksDocument(notice("error", Key("appt.cal.links.already")))
		}
		if err != nil {
			return nil, err
		}
		return e.linksDocument(notice("info", e.t.lit("appt.cal.links.done", s.Name, name)))
	}
	id := untoken(strings.TrimPrefix(a.Action, "unlink_"))
	if _, ok := e.staffByID(id); !ok {
		return e.linksDocument(e.errNotice(engine.ErrInvalid))
	}
	if err := l.UnlinkStaff(id); err != nil {
		return nil, err
	}
	return e.linksDocument(notice("info", e.t.lit("appt.cal.links.undone", e.staffName(id))))
}

// LinkedOnly reports whether the operator is a non-manager linked to one
// person: such a sign-in has the calendar only (no other sections).
func (d Deps) LinkedOnly(op *Operator) (bool, error) {
	if op == nil || op.UserID == "" || op.IsManager() {
		return false, nil
	}
	l, ok := d.Store.(StaffLinker)
	if !ok {
		return false, nil
	}
	ls, err := l.StaffLinks()
	if err != nil {
		return false, err
	}
	for _, k := range ls {
		if k.UserID == op.UserID {
			return true, nil
		}
	}
	return false, nil
}
