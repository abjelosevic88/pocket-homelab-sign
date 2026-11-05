package store

import "context"

// Due is a candidate for the background work: a person who may need a
// reminder, or a document whose deadline may have passed. The time checks
// happen in Go (timestamps carry nanoseconds).
type Due struct {
	UserID      int64
	DocumentID  int64
	RecipientID int64
	RemindEvery int
	Last        string // the last email: reminded_at, else sent_at
	ExpiresAt   string
}

// ReminderCandidates are the people whose turn it is on pending documents
// with reminders on, who have not had all their reminders yet.
func (s *Store) ReminderCandidates(ctx context.Context) ([]Due, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT r.user_id, r.document_id, r.id, d.remind_every,
		       CASE WHEN r.reminded_at != '' THEN r.reminded_at ELSE r.sent_at END
		FROM recipients r JOIN documents d ON d.id = r.document_id AND d.user_id = r.user_id
		WHERE d.kind = 'document' AND d.status = 'pending' AND d.self_sign = 0 AND d.remind_every > 0
		  AND r.status IN ('sent', 'opened') AND r.role != 'cc' AND r.email != '' AND r.sent_at != ''
		  AND r.reminders < d.remind_max
		ORDER BY r.document_id, r.position, r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Due
	for rows.Next() {
		var d Due
		if err := rows.Scan(&d.UserID, &d.DocumentID, &d.RecipientID, &d.RemindEvery, &d.Last); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ExpiryCandidates are pending documents that have a deadline.
func (s *Store) ExpiryCandidates(ctx context.Context) ([]Due, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT user_id, id, expires_at FROM documents
		WHERE kind = 'document' AND status = 'pending' AND expires_at != '' ORDER BY expires_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Due
	for rows.Next() {
		var d Due
		if err := rows.Scan(&d.UserID, &d.DocumentID, &d.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
