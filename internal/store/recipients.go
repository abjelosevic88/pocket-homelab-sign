package store

import (
	"context"
	"database/sql"
	"strings"
)

const recCols = `id, user_id, document_id, name, email, role, role_name, position, status, nonce, token_hash, access_code,
	verify_email, email_code, email_code_at, code_fails, locked_until, sent_at, opened_at, done_at, declined_at, decline_reason,
	ip, user_agent, auth_method, reminded_at, reminders, email_error, contact_id, task_id, created_at`

func scanRec(row interface{ Scan(...any) error }) (*Recipient, error) {
	var r Recipient
	var verify int
	var contact, task sql.NullInt64
	if err := row.Scan(&r.ID, &r.UserID, &r.DocumentID, &r.Name, &r.Email, &r.Role, &r.RoleName, &r.Position, &r.Status, &r.Nonce,
		&r.TokenHash, &r.AccessCode, &verify, &r.EmailCode, &r.EmailCodeAt, &r.CodeFails, &r.LockedUntil, &r.SentAt, &r.OpenedAt,
		&r.DoneAt, &r.DeclinedAt, &r.DeclineReason, &r.IP, &r.UserAgent, &r.AuthMethod, &r.RemindedAt, &r.Reminders, &r.EmailError,
		&contact, &task, &r.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	r.VerifyEmail = verify == 1
	if contact.Valid {
		r.ContactID = &contact.Int64
	}
	if task.Valid {
		r.TaskID = &task.Int64
	}
	return &r, nil
}

func (s *Store) queryRecs(ctx context.Context, q string, args ...any) ([]Recipient, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Recipient{}
	for rows.Next() {
		r, err := scanRec(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ListRecipients returns the people of one of a person's documents, in order.
func (s *Store) ListRecipients(ctx context.Context, uid, docID int64) ([]Recipient, error) {
	return s.queryRecs(ctx, `SELECT `+recCols+` FROM recipients WHERE user_id = ? AND document_id = ? ORDER BY position, id`, uid, docID)
}

// RecipientsOf lists the people of several documents at once (lists), by document id.
func (s *Store) RecipientsOf(ctx context.Context, uid int64, docIDs []int64) (map[int64][]Recipient, error) {
	out := map[int64][]Recipient{}
	if len(docIDs) == 0 {
		return out, nil
	}
	args := []any{uid}
	for _, id := range docIDs {
		args = append(args, id)
	}
	rs, err := s.queryRecs(ctx, `SELECT `+recCols+` FROM recipients WHERE user_id = ? AND document_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(docIDs)), ",")+`) ORDER BY position, id`, args...)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		out[r.DocumentID] = append(out[r.DocumentID], r)
	}
	return out, nil
}

// GetRecipient returns one person of one of the owner's documents.
func (s *Store) GetRecipient(ctx context.Context, uid, id int64) (*Recipient, error) {
	return scanRec(s.DB.QueryRowContext(ctx, `SELECT `+recCols+` FROM recipients WHERE user_id = ? AND id = ?`, uid, id))
}

// RecipientByID returns a recipient whoever owns the document — only for the
// signing flow (the caller proves access by email or link).
func (s *Store) RecipientByID(ctx context.Context, id int64) (*Recipient, error) {
	return scanRec(s.DB.QueryRowContext(ctx, `SELECT `+recCols+` FROM recipients WHERE id = ?`, id))
}

// RecipientByTokenHash finds the person a signing link belongs to.
func (s *Store) RecipientByTokenHash(ctx context.Context, hash string) (*Recipient, error) {
	if hash == "" {
		return nil, ErrNotFound
	}
	return scanRec(s.DB.QueryRowContext(ctx, `SELECT `+recCols+` FROM recipients WHERE token_hash = ?`, hash))
}

// CreateRecipient inserts one person.
func (s *Store) CreateRecipient(ctx context.Context, r *Recipient) error {
	return s.insertRec(ctx, s.DB, r)
}

type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func (s *Store) insertRec(ctx context.Context, x execer, r *Recipient) error {
	if r.Status == "" {
		r.Status = "draft"
	}
	if r.Role == "" {
		r.Role = "signer"
	}
	res, err := x.ExecContext(ctx, `INSERT INTO recipients (user_id, document_id, name, email, role, role_name, position, status, nonce,
		token_hash, access_code, verify_email, sent_at, opened_at, done_at, declined_at, decline_reason, ip, user_agent, auth_method, contact_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.UserID, r.DocumentID, r.Name, strings.ToLower(strings.TrimSpace(r.Email)), r.Role, r.RoleName, r.Position, r.Status, r.Nonce,
		r.TokenHash, r.AccessCode, boolInt(r.VerifyEmail), r.SentAt, r.OpenedAt, r.DoneAt, r.DeclinedAt, r.DeclineReason, r.IP, r.UserAgent,
		r.AuthMethod, nullI(r.ContactID))
	if err != nil {
		return conflict(err)
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

// UpdateRecipient saves every changeable column of a person.
func (s *Store) UpdateRecipient(ctx context.Context, r *Recipient) error {
	return s.updateRec(ctx, s.DB, r)
}

func (s *Store) updateRec(ctx context.Context, x execer, r *Recipient) error {
	res, err := x.ExecContext(ctx, `UPDATE recipients SET name = ?, email = ?, role = ?, role_name = ?, position = ?, status = ?, nonce = ?,
		token_hash = ?, access_code = ?, verify_email = ?, email_code = ?, email_code_at = ?, code_fails = ?, locked_until = ?, sent_at = ?,
		opened_at = ?, done_at = ?, declined_at = ?, decline_reason = ?, ip = ?, user_agent = ?, auth_method = ?, reminded_at = ?,
		reminders = ?, email_error = ?, contact_id = ?, task_id = ? WHERE user_id = ? AND id = ?`,
		r.Name, strings.ToLower(strings.TrimSpace(r.Email)), r.Role, r.RoleName, r.Position, r.Status, r.Nonce, r.TokenHash, r.AccessCode,
		boolInt(r.VerifyEmail), r.EmailCode, r.EmailCodeAt, r.CodeFails, r.LockedUntil, r.SentAt, r.OpenedAt, r.DoneAt, r.DeclinedAt,
		r.DeclineReason, r.IP, r.UserAgent, r.AuthMethod, r.RemindedAt, r.Reminders, r.EmailError, nullI(r.ContactID), nullI(r.TaskID),
		r.UserID, r.ID)
	if err != nil {
		return conflict(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ReplaceRecipients makes a draft's people exactly rs: rows with an id of
// this document are updated, rows without one are added, the rest removed
// (their boxes go too). Returns the people in order.
func (s *Store) ReplaceRecipients(ctx context.Context, uid, docID int64, rs []Recipient) ([]Recipient, error) {
	have, err := s.ListRecipients(ctx, uid, docID)
	if err != nil {
		return nil, err
	}
	known := map[int64]Recipient{}
	for _, r := range have {
		known[r.ID] = r
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	keep := map[int64]bool{}
	for i := range rs {
		r := &rs[i]
		r.UserID, r.DocumentID = uid, docID
		if old, ok := known[r.ID]; ok && r.ID != 0 {
			keep[r.ID] = true
			merged := old
			merged.Name, merged.Email, merged.Role, merged.RoleName, merged.Position = r.Name, r.Email, r.Role, r.RoleName, r.Position
			merged.AccessCode, merged.VerifyEmail, merged.ContactID = r.AccessCode, r.VerifyEmail, r.ContactID
			if err := s.updateRec(ctx, tx, &merged); err != nil {
				_ = tx.Rollback()
				return nil, err
			}
			continue
		}
		r.ID = 0
		if err := s.insertRec(ctx, tx, r); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		keep[r.ID] = true
	}
	for id := range known {
		if !keep[id] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM recipients WHERE user_id = ? AND id = ?`, uid, id); err != nil {
				_ = tx.Rollback()
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.ListRecipients(ctx, uid, docID)
}

// SetRecipientTask remembers a recipient's "Sign …" task in Pocket Tasks.
func (s *Store) SetRecipientTask(ctx context.Context, uid, rid int64, taskID *int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE recipients SET task_id = ? WHERE user_id = ? AND id = ?`, nullI(taskID), uid, rid)
	return err
}

// SetEmailError keeps the last email problem for a person (” = it worked).
func (s *Store) SetEmailError(ctx context.Context, uid, rid int64, msg string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE recipients SET email_error = ? WHERE user_id = ? AND id = ?`, msg, uid, rid)
	return err
}

// MarkReminded counts one more reminder sent now.
func (s *Store) MarkReminded(ctx context.Context, uid, rid int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE recipients SET reminded_at = ?, reminders = reminders + 1 WHERE user_id = ? AND id = ?`, Now(), uid, rid)
	return err
}

// InboxRow is one document waiting for (or done by) a person with an
// account here, found by their email, with who sent it.
type InboxRow struct {
	Recipient   Recipient
	Document    Document
	SenderName  string
	SenderEmail string
}

// Inbox lists what was sent to this email (any owner), sent documents only.
// waiting = it is their turn now; else what they finished or declined, and
// documents that ended, newest first.
func (s *Store) Inbox(ctx context.Context, email string, waiting bool, limit int) ([]InboxRow, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return nil, nil
	}
	cond := `r.status IN ('sent','opened') AND d.status = 'pending' AND r.role != 'cc'`
	order := `r.sent_at DESC, r.id DESC`
	if !waiting {
		cond = `(r.status IN ('done','declined') OR d.status IN ('completed','declined','voided','expired')) AND d.status != 'draft' AND (r.role != 'cc' OR d.status = 'completed')`
		order = `COALESCE(NULLIF(r.done_at, ''), NULLIF(r.declined_at, ''), d.completed_at, d.updated_at) DESC, r.id DESC`
	}
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+prefixCols(recCols, "r.")+`, `+prefixCols(docCols, "d.")+`, u.name, u.email
		FROM recipients r JOIN documents d ON d.id = r.document_id JOIN users u ON u.id = d.user_id
		WHERE r.email = ? AND d.kind = 'document' AND `+cond+` ORDER BY `+order+` LIMIT ?`, email, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InboxRow
	for rows.Next() {
		var ir InboxRow
		if err := scanInbox(rows, &ir); err != nil {
			return nil, err
		}
		out = append(out, ir)
	}
	return out, rows.Err()
}

// InboxOnDay is what a person did, or had to do, between from and to (UTC
// timestamps, to exclusive) on documents sent to them: the ones they signed,
// approved or read then, and the ones still waiting for them whose last day
// to sign falls then.
func (s *Store) InboxOnDay(ctx context.Context, email, from, to string) ([]InboxRow, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return nil, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+prefixCols(recCols, "r.")+`, `+prefixCols(docCols, "d.")+`, u.name, u.email
		FROM recipients r JOIN documents d ON d.id = r.document_id JOIN users u ON u.id = d.user_id
		WHERE r.email = ? AND d.kind = 'document' AND r.role != 'cc' AND (
			(r.status = 'done' AND r.done_at >= ? AND r.done_at < ?)
			OR (r.status IN ('sent','opened') AND d.status = 'pending' AND d.expires_at >= ? AND d.expires_at < ?))
		ORDER BY r.id LIMIT 1000`, email, from, to, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InboxRow
	for rows.Next() {
		var ir InboxRow
		if err := scanInbox(rows, &ir); err != nil {
			return nil, err
		}
		out = append(out, ir)
	}
	return out, rows.Err()
}

func scanInbox(rows *sql.Rows, ir *InboxRow) error {
	r := &ir.Recipient
	d := &ir.Document
	var verify, self, cert int
	var contact, task, sealed, tmpl, dtask sql.NullInt64
	err := rows.Scan(&r.ID, &r.UserID, &r.DocumentID, &r.Name, &r.Email, &r.Role, &r.RoleName, &r.Position, &r.Status, &r.Nonce,
		&r.TokenHash, &r.AccessCode, &verify, &r.EmailCode, &r.EmailCodeAt, &r.CodeFails, &r.LockedUntil, &r.SentAt, &r.OpenedAt,
		&r.DoneAt, &r.DeclinedAt, &r.DeclineReason, &r.IP, &r.UserAgent, &r.AuthMethod, &r.RemindedAt, &r.Reminders, &r.EmailError,
		&contact, &task, &r.CreatedAt,
		&d.ID, &d.UserID, &d.Kind, &d.Title, &d.Message, &d.FileID, &sealed, &d.Status, &d.OrderMode, &self, &cert,
		&d.ExpiresAt, &d.RemindEvery, &d.RemindMax, &d.SentAt, &d.CompletedAt, &d.VoidReason, &tmpl, &d.DirectNonce, &d.DirectHash, &d.Uses,
		&d.Text, &d.Summary, &d.Filed, &dtask, &d.Source, &d.SourceRef, &d.SourceURL, &d.CreatedAt, &d.UpdatedAt,
		&ir.SenderName, &ir.SenderEmail)
	if err != nil {
		return err
	}
	r.VerifyEmail = verify == 1
	if contact.Valid {
		r.ContactID = &contact.Int64
	}
	if task.Valid {
		r.TaskID = &task.Int64
	}
	d.SelfSign, d.Certificate = self == 1, cert == 1
	if sealed.Valid {
		d.SealedFileID = &sealed.Int64
	}
	if tmpl.Valid {
		d.TemplateID = &tmpl.Int64
	}
	if dtask.Valid {
		d.TaskID = &dtask.Int64
	}
	return nil
}

// Person is a name and email someone used before.
type Person struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// RecentPeople lists the people a person sent documents to, most recent
// first (q matches name or email).
func (s *Store) RecentPeople(ctx context.Context, uid int64, q string, limit int) ([]Person, error) {
	if limit <= 0 {
		limit = 10
	}
	like := "%" + strings.ToLower(strings.TrimSpace(q)) + "%"
	rows, err := s.DB.QueryContext(ctx, `SELECT name, email FROM recipients WHERE user_id = ? AND email != ''
		AND (lower(name) LIKE ? OR email LIKE ?) GROUP BY email ORDER BY MAX(id) DESC LIMIT ?`, uid, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.Name, &p.Email); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
