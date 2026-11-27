package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// ---- files ----

const fileCols = `id, user_id, sha256, name, size, pages, created_at`

func scanFile(row interface{ Scan(...any) error }) (*File, error) {
	var f File
	var pages string
	if err := row.Scan(&f.ID, &f.UserID, &f.SHA256, &f.Name, &f.Size, &pages, &f.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	_ = json.Unmarshal([]byte(pages), &f.Pages)
	if f.Pages == nil {
		f.Pages = []PageSize{}
	}
	return &f, nil
}

// CreateFile records a PDF kept for a person.
func (s *Store) CreateFile(ctx context.Context, f *File) error {
	pages, _ := json.Marshal(f.Pages)
	if f.Pages == nil {
		pages = []byte("[]")
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO files (user_id, sha256, name, size, pages) VALUES (?, ?, ?, ?, ?)`,
		f.UserID, f.SHA256, f.Name, f.Size, string(pages))
	if err != nil {
		return err
	}
	f.ID, _ = res.LastInsertId()
	got, err := s.GetFile(ctx, f.UserID, f.ID)
	if err == nil {
		*f = *got
	}
	return err
}

// GetFile returns one of a person's files.
func (s *Store) GetFile(ctx context.Context, uid, id int64) (*File, error) {
	return scanFile(s.DB.QueryRowContext(ctx, `SELECT `+fileCols+` FROM files WHERE user_id = ? AND id = ?`, uid, id))
}

// FilesBySHA finds every kept file with these bytes (any person): Verify.
func (s *Store) FilesBySHA(ctx context.Context, sha string) ([]File, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+fileCols+` FROM files WHERE sha256 = ? ORDER BY id`, sha)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

// DropOrphanFiles deletes file rows no document points at that are older
// than the cut-off (a fresh upload gets its document a moment later).
func (s *Store) DropOrphanFiles(ctx context.Context, olderThan string) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM files WHERE created_at < ?
		AND id NOT IN (SELECT file_id FROM documents)
		AND id NOT IN (SELECT sealed_file_id FROM documents WHERE sealed_file_id IS NOT NULL)`, olderThan)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// KnownSHAs is every sha256 a file row still points at (to clean the disk).
func (s *Store) KnownSHAs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT sha256 FROM files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		out[sha] = true
	}
	return out, rows.Err()
}

// ---- documents ----

const docCols = `id, user_id, kind, title, message, file_id, sealed_file_id, status, order_mode, self_sign, certificate,
	expires_at, remind_every, remind_max, sent_at, completed_at, void_reason, template_id, direct_nonce, direct_hash, uses,
	text, summary, filed, task_id, source, source_ref, source_url, created_at, updated_at`

func scanDoc(row interface{ Scan(...any) error }) (*Document, error) {
	var d Document
	var sealed, tmpl, task sql.NullInt64
	var self, cert int
	if err := row.Scan(&d.ID, &d.UserID, &d.Kind, &d.Title, &d.Message, &d.FileID, &sealed, &d.Status, &d.OrderMode, &self, &cert,
		&d.ExpiresAt, &d.RemindEvery, &d.RemindMax, &d.SentAt, &d.CompletedAt, &d.VoidReason, &tmpl, &d.DirectNonce, &d.DirectHash, &d.Uses,
		&d.Text, &d.Summary, &d.Filed, &task, &d.Source, &d.SourceRef, &d.SourceURL, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return nil, notFound(err)
	}
	d.SelfSign, d.Certificate = self == 1, cert == 1
	if sealed.Valid {
		d.SealedFileID = &sealed.Int64
	}
	if tmpl.Valid {
		d.TemplateID = &tmpl.Int64
	}
	if task.Valid {
		d.TaskID = &task.Int64
	}
	return &d, nil
}

// CreateDocument inserts a document or template.
func (s *Store) CreateDocument(ctx context.Context, d *Document) error {
	if d.Kind == "" {
		d.Kind = "document"
	}
	if d.Status == "" {
		d.Status = "draft"
	}
	if d.OrderMode == "" {
		d.OrderMode = "parallel"
	}
	if d.Filed == "" {
		d.Filed = "{}"
	}
	now := Now()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO documents (user_id, kind, title, message, file_id, sealed_file_id, status, order_mode,
		self_sign, certificate, expires_at, remind_every, remind_max, sent_at, completed_at, void_reason, template_id, direct_nonce,
		direct_hash, uses, text, summary, filed, task_id, source, source_ref, source_url, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.UserID, d.Kind, d.Title, d.Message, d.FileID, nullI(d.SealedFileID), d.Status, d.OrderMode, boolInt(d.SelfSign), boolInt(d.Certificate),
		d.ExpiresAt, d.RemindEvery, d.RemindMax, d.SentAt, d.CompletedAt, d.VoidReason, nullI(d.TemplateID), d.DirectNonce, d.DirectHash, d.Uses,
		d.Text, d.Summary, d.Filed, nullI(d.TaskID), d.Source, d.SourceRef, d.SourceURL, firstNonEmpty(d.CreatedAt, now), now)
	if err != nil {
		return err
	}
	d.ID, _ = res.LastInsertId()
	got, err := s.GetDocument(ctx, d.UserID, d.ID)
	if err == nil {
		*d = *got
	}
	return err
}

// UpdateDocument saves every changeable column of a document.
func (s *Store) UpdateDocument(ctx context.Context, d *Document) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE documents SET title = ?, message = ?, file_id = ?, sealed_file_id = ?, status = ?, order_mode = ?,
		self_sign = ?, certificate = ?, expires_at = ?, remind_every = ?, remind_max = ?, sent_at = ?, completed_at = ?, void_reason = ?,
		direct_nonce = ?, direct_hash = ?, uses = ?, text = ?, summary = ?, filed = ?, task_id = ?, updated_at = ?
		WHERE user_id = ? AND id = ?`,
		d.Title, d.Message, d.FileID, nullI(d.SealedFileID), d.Status, d.OrderMode, boolInt(d.SelfSign), boolInt(d.Certificate),
		d.ExpiresAt, d.RemindEvery, d.RemindMax, d.SentAt, d.CompletedAt, d.VoidReason, d.DirectNonce, d.DirectHash, d.Uses,
		d.Text, d.Summary, d.Filed, nullI(d.TaskID), Now(), d.UserID, d.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetDocument returns one of a person's documents or templates.
func (s *Store) GetDocument(ctx context.Context, uid, id int64) (*Document, error) {
	return scanDoc(s.DB.QueryRowContext(ctx, `SELECT `+docCols+` FROM documents WHERE user_id = ? AND id = ?`, uid, id))
}

// DocumentByID returns a document whoever owns it — only for the signing
// flow, which proves access another way (a link, the recipient's email).
func (s *Store) DocumentByID(ctx context.Context, id int64) (*Document, error) {
	return scanDoc(s.DB.QueryRowContext(ctx, `SELECT `+docCols+` FROM documents WHERE id = ?`, id))
}

// TemplateByDirectHash finds the template behind a public template link.
func (s *Store) TemplateByDirectHash(ctx context.Context, hash string) (*Document, error) {
	if hash == "" {
		return nil, ErrNotFound
	}
	return scanDoc(s.DB.QueryRowContext(ctx, `SELECT `+docCols+` FROM documents WHERE kind = 'template' AND direct_hash = ?`, hash))
}

// DeleteDocument removes a document (its people, boxes and history go with it).
func (s *Store) DeleteDocument(ctx context.Context, uid, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM documents WHERE user_id = ? AND id = ?`, uid, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DocFilter narrows ListDocuments.
type DocFilter struct {
	Kind     string   // document (default) | template
	Statuses []string // empty = all
	Q        string   // title, people, words in the PDF
	From, To string   // updated_at range (RFC 3339 prefix compare), optional
	Limit    int
	Offset   int
	Order    string // "updated" (default) | "sent" | "completed" | "oldest_sent"
}

// ListDocuments returns a person's documents (or templates) and how many match.
func (s *Store) ListDocuments(ctx context.Context, uid int64, f DocFilter) ([]Document, int, error) {
	if f.Kind == "" {
		f.Kind = "document"
	}
	where := []string{"d.user_id = ?", "d.kind = ?"}
	args := []any{uid, f.Kind}
	if len(f.Statuses) > 0 {
		where = append(where, "d.status IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.Statuses)), ",")+")")
		for _, st := range f.Statuses {
			args = append(args, st)
		}
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		where = append(where, `(lower(d.title) LIKE ? OR lower(d.text) LIKE ? OR lower(d.source_ref) LIKE ? OR EXISTS (SELECT 1 FROM recipients r WHERE r.document_id = d.id AND (lower(r.name) LIKE ? OR lower(r.email) LIKE ?)))`)
		args = append(args, like, like, like, like, like)
	}
	if f.From != "" {
		where = append(where, "d.updated_at >= ?")
		args = append(args, f.From)
	}
	if f.To != "" {
		where = append(where, "d.updated_at < ?")
		args = append(args, f.To)
	}
	w := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM documents d WHERE `+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := "d.updated_at DESC, d.id DESC"
	switch f.Order {
	case "sent":
		order = "d.sent_at DESC, d.id DESC"
	case "oldest_sent":
		order = "d.sent_at ASC, d.id ASC"
	case "completed":
		order = "d.completed_at DESC, d.id DESC"
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	q := `SELECT ` + prefixCols(docCols, "d.") + ` FROM documents d WHERE ` + w + ` ORDER BY ` + order + ` LIMIT ? OFFSET ?`
	rows, err := s.DB.QueryContext(ctx, q, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Document
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *d)
	}
	return out, total, rows.Err()
}

// CountByStatus counts a person's documents per status, plus "templates".
func (s *Store) CountByStatus(ctx context.Context, uid int64) (map[string]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT CASE WHEN kind = 'template' THEN 'templates' ELSE status END, COUNT(1) FROM documents WHERE user_id = ? GROUP BY 1`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// SetDocumentTask remembers the owner's follow-up task in Pocket Tasks.
func (s *Store) SetDocumentTask(ctx context.Context, uid, docID int64, taskID *int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE documents SET task_id = ? WHERE user_id = ? AND id = ?`, nullI(taskID), uid, docID)
	return err
}

// SetFiled remembers where the signed PDF was saved (JSON, see Document.Filed).
func (s *Store) SetFiled(ctx context.Context, uid, docID int64, filedJSON string) error {
	if filedJSON == "" {
		filedJSON = "{}"
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE documents SET filed = ? WHERE user_id = ? AND id = ?`, filedJSON, uid, docID)
	return err
}

// SetSummary keeps the AI summary (JSON).
func (s *Store) SetSummary(ctx context.Context, uid, docID int64, summaryJSON string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE documents SET summary = ? WHERE user_id = ? AND id = ?`, summaryJSON, uid, docID)
	return err
}

// DocumentsUsingFile counts the documents pointing at a file.
func (s *Store) DocumentsUsingFile(ctx context.Context, fileID int64) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM documents WHERE file_id = ? OR sealed_file_id = ?`, fileID, fileID).Scan(&n)
	return n, err
}

// DocumentsForFile lists the documents a file is the original or the signed result of.
func (s *Store) DocumentsForFile(ctx context.Context, fileID int64) ([]Document, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+docCols+` FROM documents WHERE file_id = ? OR sealed_file_id = ? ORDER BY id`, fileID, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Document
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func prefixCols(cols, p string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = p + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// DocumentsOnDay is a person's documents sent, completed or due (the last day
// to sign, still pending or run out) between from and to: UTC timestamps,
// from inclusive, to exclusive. Pocket Day's day, read in full whatever day it is.
func (s *Store) DocumentsOnDay(ctx context.Context, uid int64, from, to string) ([]Document, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+docCols+` FROM documents WHERE user_id = ? AND kind = 'document' AND (
		(sent_at >= ? AND sent_at < ?) OR (completed_at >= ? AND completed_at < ?)
		OR (expires_at >= ? AND expires_at < ? AND status IN ('pending', 'expired'))) ORDER BY id LIMIT 1000`,
		uid, from, to, from, to, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Document
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}
