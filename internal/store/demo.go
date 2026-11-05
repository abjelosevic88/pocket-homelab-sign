package store

import (
	"context"
	"fmt"
	"time"
)

// Made-up data (DEMO_DATA) is created now and then moved back in time, so
// the lists look like months of use.

var demoTimeCols = map[string][]string{
	"documents":  {"created_at", "updated_at", "sent_at", "completed_at", "expires_at"},
	"recipients": {"created_at", "sent_at", "opened_at", "done_at", "declined_at", "reminded_at", "email_code_at"},
	"fields":     {"created_at", "filled_at"},
	"audit":      {"at"},
}

func demoWhere(table string) string {
	if table == "documents" {
		return "user_id = ? AND id = ?"
	}
	return "user_id = ? AND document_id = ?"
}

// DemoShift moves every time of one document (its people, boxes and
// history too) by d (negative = into the past).
func (s *Store) DemoShift(ctx context.Context, uid, docID int64, d time.Duration) error {
	mod := fmt.Sprintf("%+d seconds", int64(d.Seconds()))
	for table, cols := range demoTimeCols {
		for _, c := range cols {
			q := fmt.Sprintf(`UPDATE %s SET %s = strftime('%%Y-%%m-%%dT%%H:%%M:%%fZ', %s, ?) WHERE %s AND %s != ''`, table, c, c, demoWhere(table), c)
			if _, err := s.DB.ExecContext(ctx, q, mod, uid, docID); err != nil {
				return fmt.Errorf("demo shift %s.%s: %w", table, c, err)
			}
		}
	}
	return nil
}

// DemoRetime moves every time of one document written since `since` (real
// time, while making it) to `to` — what a step "did now" happened then.
func (s *Store) DemoRetime(ctx context.Context, uid, docID int64, since, to time.Time) error {
	from := since.UTC().Format("2006-01-02T15:04:05.000Z")
	v := to.UTC().Format("2006-01-02T15:04:05.000Z")
	for table, cols := range demoTimeCols {
		for _, c := range cols {
			if c == "expires_at" {
				continue
			}
			q := fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s AND %s != '' AND julianday(%s) >= julianday(?)`, table, c, demoWhere(table), c, c)
			if _, err := s.DB.ExecContext(ctx, q, v, uid, docID, from); err != nil {
				return fmt.Errorf("demo retime %s.%s: %w", table, c, err)
			}
		}
	}
	return nil
}

// DemoDropSealed forgets a document's "sealed" history line (it is sealed again).
func (s *Store) DemoDropSealed(ctx context.Context, uid, docID int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM audit WHERE user_id = ? AND document_id = ? AND action = 'sealed'`, uid, docID)
	return err
}

// DemoSetExpiry sets a pending document's deadline (to let one run out).
func (s *Store) DemoSetExpiry(ctx context.Context, uid, docID int64, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE documents SET expires_at = ? WHERE user_id = ? AND id = ?`, at.UTC().Format(time.RFC3339), uid, docID)
	return err
}

// DemoReminded records that a person was reminded (count and time).
func (s *Store) DemoReminded(ctx context.Context, uid, rid int64, n int, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE recipients SET reminders = ?, reminded_at = ? WHERE user_id = ? AND id = ?`, n, at.UTC().Format(time.RFC3339Nano), uid, rid)
	return err
}

// DemoSeeded reports whether this person already has documents (demo data is seeded once).
func (s *Store) DemoSeeded(ctx context.Context, uid int64) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM documents WHERE user_id = ?`, uid).Scan(&n)
	return n > 0
}
