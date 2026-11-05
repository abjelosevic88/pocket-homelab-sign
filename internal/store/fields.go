package store

import (
	"context"
	"database/sql"
	"strings"
)

const fieldCols = `id, user_id, document_id, recipient_id, kind, page, x, y, w, h, required, label, value, filled_at, created_at`

func scanField(row interface{ Scan(...any) error }) (*Field, error) {
	var f Field
	var req int
	if err := row.Scan(&f.ID, &f.UserID, &f.DocumentID, &f.RecipientID, &f.Kind, &f.Page, &f.X, &f.Y, &f.W, &f.H, &req, &f.Label,
		&f.Value, &f.FilledAt, &f.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	f.Required = req == 1
	return &f, nil
}

// ListFields returns the boxes of one of a person's documents, page by page.
func (s *Store) ListFields(ctx context.Context, uid, docID int64) ([]Field, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+fieldCols+` FROM fields WHERE user_id = ? AND document_id = ? ORDER BY page, y, x, id`, uid, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Field{}
	for rows.Next() {
		f, err := scanField(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

func insertField(ctx context.Context, x execer, f *Field) error {
	res, err := x.ExecContext(ctx, `INSERT INTO fields (user_id, document_id, recipient_id, kind, page, x, y, w, h, required, label, value, filled_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.UserID, f.DocumentID, f.RecipientID, f.Kind, f.Page, f.X, f.Y, f.W, f.H, boolInt(f.Required), f.Label, f.Value, f.FilledAt)
	if err != nil {
		return err
	}
	f.ID, _ = res.LastInsertId()
	return nil
}

// CreateField adds one box.
func (s *Store) CreateField(ctx context.Context, f *Field) error { return insertField(ctx, s.DB, f) }

// ReplaceFields makes a draft's boxes exactly fs (ids of this document are
// kept, the rest are new). Returns the boxes.
func (s *Store) ReplaceFields(ctx context.Context, uid, docID int64, fs []Field) ([]Field, error) {
	have, err := s.ListFields(ctx, uid, docID)
	if err != nil {
		return nil, err
	}
	known := map[int64]bool{}
	for _, f := range have {
		known[f.ID] = true
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	keep := map[int64]bool{}
	for i := range fs {
		f := &fs[i]
		f.UserID, f.DocumentID = uid, docID
		if f.ID != 0 && known[f.ID] {
			keep[f.ID] = true
			if _, err := tx.ExecContext(ctx, `UPDATE fields SET recipient_id = ?, kind = ?, page = ?, x = ?, y = ?, w = ?, h = ?, required = ?,
				label = ?, value = ?, filled_at = ? WHERE user_id = ? AND id = ?`,
				f.RecipientID, f.Kind, f.Page, f.X, f.Y, f.W, f.H, boolInt(f.Required), f.Label, f.Value, f.FilledAt, uid, f.ID); err != nil {
				_ = tx.Rollback()
				return nil, err
			}
			continue
		}
		f.ID = 0
		if err := insertField(ctx, tx, f); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		keep[f.ID] = true
	}
	for id := range known {
		if !keep[id] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM fields WHERE user_id = ? AND id = ?`, uid, id); err != nil {
				_ = tx.Rollback()
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.ListFields(ctx, uid, docID)
}

// CompleteRecipient stores what a person filled in and marks them done, in
// one transaction: the values (box id → value) of their own boxes, how and
// from where they signed.
func (s *Store) CompleteRecipient(ctx context.Context, r *Recipient, values map[int64]string, at string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for id, v := range values {
		filled := at
		if v == "" {
			filled = ""
		}
		if _, err := tx.ExecContext(ctx, `UPDATE fields SET value = ?, filled_at = ? WHERE user_id = ? AND recipient_id = ? AND id = ?`,
			v, filled, r.UserID, r.ID, id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE recipients SET status = 'done', done_at = ?, ip = ?, user_agent = ?, auth_method = ?,
		opened_at = CASE WHEN opened_at = '' THEN ? ELSE opened_at END
		WHERE user_id = ? AND id = ? AND status IN ('sent','opened')`, at, r.IP, r.UserAgent, r.AuthMethod, at, r.UserID, r.ID)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_ = tx.Rollback()
		return ErrConflict
	}
	return tx.Commit()
}

// ---- history ----

// AddAudit writes one line of a document's history.
func (s *Store) AddAudit(ctx context.Context, e *AuditEvent) error {
	if e.At == "" {
		e.At = Now()
	}
	var rid any
	if e.RecipientID != nil && *e.RecipientID != 0 {
		rid = *e.RecipientID
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO audit (user_id, document_id, recipient_id, action, actor, ip, user_agent, detail, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, e.UserID, e.DocumentID, rid, e.Action, e.Actor, e.IP, e.UserAgent, e.Detail, e.At)
	if err != nil {
		return err
	}
	e.ID, _ = res.LastInsertId()
	return nil
}

func scanAudit(row interface{ Scan(...any) error }, withTitle bool) (*AuditEvent, error) {
	var e AuditEvent
	var rid sql.NullInt64
	dest := []any{&e.ID, &e.UserID, &e.DocumentID, &rid, &e.Action, &e.Actor, &e.IP, &e.UserAgent, &e.Detail, &e.At}
	if withTitle {
		dest = append(dest, &e.DocumentTitle)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, notFound(err)
	}
	if rid.Valid {
		e.RecipientID = &rid.Int64
	}
	return &e, nil
}

const auditCols = `a.id, a.user_id, a.document_id, a.recipient_id, a.action, a.actor, a.ip, a.user_agent, a.detail, a.at`

// ListAudit returns a document's history, oldest first.
func (s *Store) ListAudit(ctx context.Context, uid, docID int64) ([]AuditEvent, error) {
	return s.queryAudit(ctx, false, `SELECT `+auditCols+` FROM audit a WHERE a.user_id = ? AND a.document_id = ? ORDER BY a.at, a.id`, uid, docID)
}

// RecentAudit returns a person's latest history lines across documents
// (with each document's title), newest first. actions limits what kind (empty = all).
func (s *Store) RecentAudit(ctx context.Context, uid int64, from, to string, actions []string, limit int) ([]AuditEvent, error) {
	where := []string{"a.user_id = ?"}
	args := []any{uid}
	if from != "" {
		where = append(where, "a.at >= ?")
		args = append(args, from)
	}
	if to != "" {
		where = append(where, "a.at < ?")
		args = append(args, to)
	}
	if len(actions) > 0 {
		where = append(where, "a.action IN ("+strings.TrimSuffix(strings.Repeat("?,", len(actions)), ",")+")")
		for _, a := range actions {
			args = append(args, a)
		}
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	args = append(args, limit)
	return s.queryAudit(ctx, true, `SELECT `+auditCols+`, d.title FROM audit a JOIN documents d ON d.id = a.document_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY a.at DESC, a.id DESC LIMIT ?`, args...)
}

func (s *Store) queryAudit(ctx context.Context, withTitle bool, q string, args ...any) ([]AuditEvent, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		e, err := scanAudit(rows, withTitle)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// ---- saved signatures ----

const sigCols = `id, user_id, kind, method, data, typed_text, font, is_default, created_at`

func scanSig(row interface{ Scan(...any) error }) (*SavedSignature, error) {
	var g SavedSignature
	var def int
	if err := row.Scan(&g.ID, &g.UserID, &g.Kind, &g.Method, &g.Data, &g.TypedText, &g.Font, &def, &g.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	g.IsDefault = def == 1
	return &g, nil
}

// ListSignatures returns a person's saved signatures and initials (default first).
func (s *Store) ListSignatures(ctx context.Context, uid int64) ([]SavedSignature, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+sigCols+` FROM signatures WHERE user_id = ? ORDER BY kind DESC, is_default DESC, id DESC`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SavedSignature{}
	for rows.Next() {
		g, err := scanSig(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

// GetSignature returns one of a person's saved signatures.
func (s *Store) GetSignature(ctx context.Context, uid, id int64) (*SavedSignature, error) {
	return scanSig(s.DB.QueryRowContext(ctx, `SELECT `+sigCols+` FROM signatures WHERE user_id = ? AND id = ?`, uid, id))
}

// DefaultSignature is a person's default signature or initials (else the newest).
func (s *Store) DefaultSignature(ctx context.Context, uid int64, kind string) (*SavedSignature, error) {
	return scanSig(s.DB.QueryRowContext(ctx, `SELECT `+sigCols+` FROM signatures WHERE user_id = ? AND kind = ? ORDER BY is_default DESC, id DESC LIMIT 1`, uid, kind))
}

// CreateSignature saves one; the first of its kind (or one marked default) becomes the default.
func (s *Store) CreateSignature(ctx context.Context, g *SavedSignature) error {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM signatures WHERE user_id = ? AND kind = ?`, g.UserID, g.Kind).Scan(&n)
	if n == 0 {
		g.IsDefault = true
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO signatures (user_id, kind, method, data, typed_text, font, is_default) VALUES (?, ?, ?, ?, ?, ?, 0)`,
		g.UserID, g.Kind, g.Method, g.Data, g.TypedText, g.Font)
	if err != nil {
		return err
	}
	g.ID, _ = res.LastInsertId()
	if g.IsDefault {
		if err := s.SetDefaultSignature(ctx, g.UserID, g.ID); err != nil {
			return err
		}
	}
	got, err := s.GetSignature(ctx, g.UserID, g.ID)
	if err == nil {
		*g = *got
	}
	return err
}

// SetDefaultSignature makes one the default of its kind.
func (s *Store) SetDefaultSignature(ctx context.Context, uid, id int64) error {
	g, err := s.GetSignature(ctx, uid, id)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE signatures SET is_default = CASE WHEN id = ? THEN 1 ELSE 0 END WHERE user_id = ? AND kind = ?`, id, uid, g.Kind); err != nil {
		return err
	}
	return nil
}

// DeleteSignature removes one; another of its kind becomes the default.
func (s *Store) DeleteSignature(ctx context.Context, uid, id int64) error {
	g, err := s.GetSignature(ctx, uid, id)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM signatures WHERE user_id = ? AND id = ?`, uid, id); err != nil {
		return err
	}
	if g.IsDefault {
		if next, err := s.DefaultSignature(ctx, uid, g.Kind); err == nil {
			return s.SetDefaultSignature(ctx, uid, next.ID)
		}
	}
	return nil
}
