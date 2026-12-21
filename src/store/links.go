package store

import (
	"context"
	"errors"
	"time"
)

// ErrLinked: the person or the sign-in is already linked (one to one).
var ErrLinked = errors.New("store: already linked")

// StaffLink ties a till sign-in (the host's opaque user id, never a name or a
// PIN) to one bookable person. A manager makes it; it only scopes what the
// calendar shows that sign-in (booking calendar 2026-12-17).
type StaffLink struct {
	ResourceID string
	UserID     string
	LinkedBy   string
	At         time.Time
}

// StaffLinks lists every link, by resource id.
func (r *Repository) StaffLinks(ctx context.Context) ([]StaffLink, error) {
	rows, err := query(ctx, r.db, SQLListStaffLinks)
	if err != nil {
		return nil, err
	}
	out := make([]StaffLink, len(rows))
	for i, w := range rows {
		out[i] = StaffLink{ResourceID: w.str("resource_id"), UserID: w.str("user_id"), LinkedBy: w.str("linked_by"),
			At: time.Unix(w.i64("linked_at"), 0).UTC()}
	}
	return out, nil
}

// LinkStaff stores a link. A person or a sign-in that is already linked is
// ErrLinked: unlink first (never moved silently).
func (r *Repository) LinkStaff(ctx context.Context, l StaffLink) error {
	if l.ResourceID == "" || l.UserID == "" || len(l.ResourceID) > 128 || len(l.UserID) > 128 {
		return ErrInvalidInput
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ls, err := r.StaffLinks(ctx)
	if err != nil {
		return err
	}
	for _, o := range ls {
		if o.ResourceID == l.ResourceID || o.UserID == l.UserID {
			return ErrLinked
		}
	}
	_, err = r.db.Exec(ctx, SQLInsertStaffLink, l.ResourceID, l.UserID, l.LinkedBy, l.At.Unix())
	return err
}

// UnlinkStaff removes the link of a person (none: nothing happens).
func (r *Repository) UnlinkStaff(ctx context.Context, resourceID string) error {
	_, err := r.db.Exec(ctx, SQLDeleteStaffLink, resourceID)
	return err
}
