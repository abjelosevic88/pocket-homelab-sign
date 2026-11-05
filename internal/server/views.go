package server

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- what the API returns (web/src/lib/types.ts) ----

type fileView struct {
	ID     int64            `json:"id"`
	Name   string           `json:"name"`
	Size   int64            `json:"size"`
	SHA256 string           `json:"sha256"`
	Pages  []store.PageSize `json:"pages"`
}

type recipientRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	Position int    `json:"position"`
	Status   string `json:"status"`
	DoneAt   string `json:"done_at"`
	OpenedAt string `json:"opened_at"`
}

type recipientView struct {
	recipientRow
	RoleName      string `json:"role_name"`
	VerifyEmail   bool   `json:"verify_email"`
	HasAccessCode bool   `json:"has_access_code"`
	SentAt        string `json:"sent_at"`
	DeclinedAt    string `json:"declined_at"`
	DeclineReason string `json:"decline_reason"`
	RemindedAt    string `json:"reminded_at"`
	Reminders     int    `json:"reminders"`
	EmailError    string `json:"email_error"`
	AuthMethod    string `json:"auth_method"`
	IP            string `json:"ip"`
	UserAgent     string `json:"user_agent"`
	ContactID     *int64 `json:"contact_id"`
	Link          string `json:"link"`
	HasAccount    bool   `json:"has_account"`
}

type progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

type documentRow struct {
	ID          int64          `json:"id"`
	Kind        string         `json:"kind"`
	Title       string         `json:"title"`
	Status      string         `json:"status"`
	SelfSign    bool           `json:"self_sign"`
	CreatedAt   string         `json:"created_at"`
	UpdatedAt   string         `json:"updated_at"`
	SentAt      string         `json:"sent_at"`
	CompletedAt string         `json:"completed_at"`
	ExpiresAt   string         `json:"expires_at"`
	PageCount   int            `json:"page_count"`
	Recipients  []recipientRow `json:"recipients"`
	Progress    progress       `json:"progress"`
	Next        string         `json:"next"`
	Source      string         `json:"source"`
	SourceRef   string         `json:"source_ref"`
	SourceURL   string         `json:"source_url"`
}

type templateRole struct {
	ID       int64  `json:"id"`
	RoleName string `json:"role_name"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	Email    string `json:"email"`
}

type templateRow struct {
	documentRow
	DirectURL string         `json:"direct_url"`
	Uses      int            `json:"uses"`
	Roles     []templateRole `json:"roles"`
}

type filedView struct {
	Documents *struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	} `json:"documents"`
	Files *struct {
		Path string `json:"path"`
		URL  string `json:"url"`
	} `json:"files"`
}

type documentView struct {
	documentRow
	Recipients  []recipientView `json:"recipients"`
	Message     string          `json:"message"`
	OrderMode   string          `json:"order_mode"`
	Certificate bool            `json:"certificate"`
	RemindEvery int             `json:"remind_every"`
	RemindMax   int             `json:"remind_max"`
	VoidReason  string          `json:"void_reason"`
	TemplateID  *int64          `json:"template_id"`
	File        *fileView       `json:"file"`
	Sealed      *fileView       `json:"sealed"`
	Fields      []store.Field   `json:"fields"`
	Summary     json.RawMessage `json:"summary"`
	Filed       filedView       `json:"filed"`
	HasText     bool            `json:"has_text"`
	DirectURL   string          `json:"direct_url"`
	Uses        int             `json:"uses"`
}

type inboxItem struct {
	RecipientID int64  `json:"recipient_id"`
	DocumentID  int64  `json:"document_id"`
	Title       string `json:"title"`
	SenderName  string `json:"sender_name"`
	SenderEmail string `json:"sender_email"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	SentAt      string `json:"sent_at"`
	ExpiresAt   string `json:"expires_at"`
	DoneAt      string `json:"done_at"`
	PageCount   int    `json:"page_count"`
}

func toFileView(f *store.File) *fileView {
	if f == nil {
		return nil
	}
	pages := f.Pages
	if pages == nil {
		pages = []store.PageSize{}
	}
	return &fileView{ID: f.ID, Name: f.Name, Size: f.Size, SHA256: f.SHA256, Pages: pages}
}

func toRecipientRow(r store.Recipient) recipientRow {
	return recipientRow{ID: r.ID, Name: r.Name, Email: r.Email, Role: r.Role, Position: r.Position, Status: r.Status, DoneAt: r.DoneAt, OpenedAt: r.OpenedAt}
}

// viewer builds views for one request, caching files and the box's emails.
type viewer struct {
	s        *Server
	ctx      context.Context
	files    map[int64]*store.File
	accounts map[string]bool
}

func (s *Server) viewer(ctx context.Context) *viewer {
	return &viewer{s: s, ctx: ctx, files: map[int64]*store.File{}}
}

func (v *viewer) file(uid, id int64) *store.File {
	if id == 0 {
		return nil
	}
	if f, ok := v.files[id]; ok {
		return f
	}
	f, err := v.s.store.GetFile(v.ctx, uid, id)
	if err != nil {
		f = nil
	}
	v.files[id] = f
	return f
}

func (v *viewer) hasAccount(email string) bool {
	if v.accounts == nil {
		v.accounts = map[string]bool{}
		if us, err := v.s.store.ListUsers(v.ctx); err == nil {
			for _, u := range us {
				v.accounts[strings.ToLower(u.Email)] = true
			}
		}
	}
	return email != "" && v.accounts[strings.ToLower(email)]
}

// waitingFor names the people whose turn it is now.
func waitingFor(d *store.Document, rs []store.Recipient) string {
	if d.Status != "pending" {
		return ""
	}
	var names []string
	for _, r := range rs {
		if r.Acts() && (r.Status == "sent" || r.Status == "opened") {
			names = append(names, firstNonEmpty(r.Name, r.Email))
		}
	}
	return strings.Join(names, ", ")
}

func progressOf(rs []store.Recipient) progress {
	var p progress
	for _, r := range rs {
		if !r.Acts() {
			continue
		}
		p.Total++
		if r.Status == "done" {
			p.Done++
		}
	}
	return p
}

func (v *viewer) row(d *store.Document, rs []store.Recipient) documentRow {
	row := documentRow{ID: d.ID, Kind: d.Kind, Title: d.Title, Status: d.Status, SelfSign: d.SelfSign, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
		SentAt: d.SentAt, CompletedAt: d.CompletedAt, ExpiresAt: d.ExpiresAt, Recipients: make([]recipientRow, 0, len(rs)),
		Progress: progressOf(rs), Next: waitingFor(d, rs), Source: d.Source, SourceRef: d.SourceRef, SourceURL: d.SourceURL}
	if f := v.file(d.UserID, d.FileID); f != nil {
		row.PageCount = len(f.Pages)
	}
	for _, r := range rs {
		row.Recipients = append(row.Recipients, toRecipientRow(r))
	}
	return row
}

// rows builds list rows for documents, fetching their people in one go.
func (v *viewer) rows(uid int64, ds []store.Document) []documentRow {
	ids := make([]int64, 0, len(ds))
	for _, d := range ds {
		ids = append(ids, d.ID)
	}
	byDoc, _ := v.s.store.RecipientsOf(v.ctx, uid, ids)
	out := make([]documentRow, 0, len(ds))
	for i := range ds {
		out = append(out, v.row(&ds[i], byDoc[ds[i].ID]))
	}
	return out
}

func (v *viewer) templateRows(uid int64, ds []store.Document) []templateRow {
	rows := v.rows(uid, ds)
	ids := make([]int64, 0, len(ds))
	for _, d := range ds {
		ids = append(ids, d.ID)
	}
	byDoc, _ := v.s.store.RecipientsOf(v.ctx, uid, ids)
	out := make([]templateRow, 0, len(ds))
	for i := range ds {
		tr := templateRow{documentRow: rows[i], DirectURL: v.s.templateLink(&ds[i]), Uses: ds[i].Uses, Roles: []templateRole{}}
		for _, r := range byDoc[ds[i].ID] {
			tr.Roles = append(tr.Roles, templateRole{ID: r.ID, RoleName: r.RoleName, Role: r.Role, Name: r.Name, Email: r.Email})
		}
		out = append(out, tr)
	}
	return out
}

// linkVisible: the owner sees a person's link while the document is pending
// and they still have something to do.
func linkVisible(d *store.Document, r *store.Recipient) bool {
	return r.Nonce != "" && d.Status == "pending" && r.Acts() && (r.Status == "waiting" || r.Status == "sent" || r.Status == "opened")
}

func (v *viewer) recipient(d *store.Document, r store.Recipient) recipientView {
	rv := recipientView{recipientRow: toRecipientRow(r), RoleName: r.RoleName, VerifyEmail: r.VerifyEmail, HasAccessCode: r.AccessCode != "",
		SentAt: r.SentAt, DeclinedAt: r.DeclinedAt, DeclineReason: r.DeclineReason, RemindedAt: r.RemindedAt, Reminders: r.Reminders,
		EmailError: r.EmailError, AuthMethod: r.AuthMethod, IP: r.IP, UserAgent: r.UserAgent, ContactID: r.ContactID,
		HasAccount: v.hasAccount(r.Email)}
	if linkVisible(d, &r) {
		rv.Link = v.s.recipientLink(&r)
	}
	return rv
}

// document is the owner's full view of one document or template.
func (v *viewer) document(d *store.Document) (*documentView, error) {
	rs, err := v.s.store.ListRecipients(v.ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	fs, err := v.s.store.ListFields(v.ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	dv := &documentView{documentRow: v.row(d, rs), Message: d.Message, OrderMode: d.OrderMode, Certificate: d.Certificate,
		RemindEvery: d.RemindEvery, RemindMax: d.RemindMax, VoidReason: d.VoidReason, TemplateID: d.TemplateID,
		File: toFileView(v.file(d.UserID, d.FileID)), Fields: fs, HasText: strings.TrimSpace(d.Text) != "",
		DirectURL: v.s.templateLink(d), Uses: d.Uses, Recipients: make([]recipientView, 0, len(rs))}
	if d.SealedFileID != nil {
		dv.Sealed = toFileView(v.file(d.UserID, *d.SealedFileID))
	}
	for _, r := range rs {
		dv.Recipients = append(dv.Recipients, v.recipient(d, r))
	}
	dv.Summary = json.RawMessage("null")
	if strings.TrimSpace(d.Summary) != "" && json.Valid([]byte(d.Summary)) {
		dv.Summary = json.RawMessage(d.Summary)
	}
	_ = json.Unmarshal([]byte(firstNonEmpty(d.Filed, "{}")), &dv.Filed)
	return dv, nil
}

func (v *viewer) inbox(rows []store.InboxRow) []inboxItem {
	out := make([]inboxItem, 0, len(rows))
	for _, ir := range rows {
		it := inboxItem{RecipientID: ir.Recipient.ID, DocumentID: ir.Document.ID, Title: ir.Document.Title,
			SenderName: firstNonEmpty(ir.SenderName, ir.SenderEmail), SenderEmail: ir.SenderEmail, Role: ir.Recipient.Role,
			Status: ir.Recipient.Status, SentAt: ir.Recipient.SentAt, ExpiresAt: ir.Document.ExpiresAt, DoneAt: ir.Recipient.DoneAt}
		if f := v.file(ir.Document.UserID, ir.Document.FileID); f != nil {
			it.PageCount = len(f.Pages)
		}
		out = append(out, it)
	}
	return out
}
