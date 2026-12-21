package store

import "context"

// tillFocusPrefix keys the visit a sign-in sent to the sale ("Go to sale"):
// the till popup opens on it once, then clears it (owner 2026-12-16).
const tillFocusPrefix = "tillfocus:"

// TillFocus is the visit id a sign-in sent to the sale ("" none).
func (r *Repository) TillFocus(ctx context.Context, userID string) (string, error) {
	rows, err := query(ctx, r.db, SQLListSettings)
	if err != nil {
		return "", err
	}
	for _, w := range rows {
		if w.str("key") == tillFocusPrefix+userID {
			return w.str("value"), nil
		}
	}
	return "", nil
}

// SaveTillFocus remembers (or with "" clears) the visit a sign-in sent to the
// sale. A user id and a visit id are at most 64 bytes.
func (r *Repository) SaveTillFocus(ctx context.Context, userID, appointmentID string) error {
	if userID == "" || len(userID) > 64 || len(appointmentID) > 64 {
		return ErrInvalidInput
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(ctx, SQLUpsertSetting, tillFocusPrefix+userID, appointmentID)
	return err
}
