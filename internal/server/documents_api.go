package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/pdfseal"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// documentRoutes are the owner's routes: documents, templates, what waits
// for me, saved signatures, verify. See docs/design.md.
func (s *Server) documentRoutes(r chi.Router) {
	r.Get("/overview", s.handleOverview)
	r.Get("/summary", s.handleSummary)
	r.Get("/activity", s.handleActivity)
	r.Get("/search", s.handleSearch)
	r.Get("/day/{date}", s.handleDay)
	r.Get("/stats", s.handleStats)

	r.Get("/documents", s.handleListDocuments)
	r.Post("/documents", s.handleCreateDocument)
	r.Get("/documents/{id}", s.handleGetDocument)
	r.Put("/documents/{id}", s.handleUpdateDocument)
	r.Delete("/documents/{id}", s.handleDeleteDocument)
	r.Put("/documents/{id}/recipients", s.handleReplaceRecipients)
	r.Put("/documents/{id}/recipients/{rid}", s.handleChangeRecipient)
	r.Post("/documents/{id}/recipients/{rid}/reset", s.handleResetLink)
	r.Put("/documents/{id}/fields", s.handleReplaceFields)
	r.Post("/documents/{id}/send", s.handleSend)
	r.Post("/documents/{id}/remind", s.handleRemind)
	r.Post("/documents/{id}/void", s.handleVoid)
	r.Post("/documents/{id}/duplicate", s.handleDuplicate)
	r.Post("/documents/{id}/save-template", s.handleSaveTemplate)
	r.Post("/documents/{id}/reseal", s.handleReseal)
	r.Get("/documents/{id}/pdf", s.handleOriginalPDF)
	r.Get("/documents/{id}/signed.pdf", s.handleSignedPDF)
	r.Get("/documents/{id}/certificate.pdf", s.handleCertificatePDF)
	r.Get("/documents/{id}/audit", s.handleAudit)

	r.Get("/templates", s.handleListTemplates)
	r.Post("/templates", s.handleCreateTemplate)
	r.Post("/templates/{id}/use", s.handleUseTemplate)
	r.Post("/templates/{id}/direct", s.handleTemplateDirect)

	r.Get("/inbox", s.handleInbox)
	r.Get("/inbox/{rid}", s.inbox(s.signView))
	r.Get("/inbox/{rid}/pdf", s.inbox(s.signPDF))
	r.Post("/inbox/{rid}/opened", s.inbox(s.signOpened))
	r.Post("/inbox/{rid}/complete", s.inbox(s.signComplete))
	r.Post("/inbox/{rid}/decline", s.inbox(s.signDecline))
	r.Get("/inbox/{rid}/download", s.inbox(s.signDownload))

	r.Get("/signatures", s.handleListSignatures)
	r.Post("/signatures", s.handleCreateSignature)
	r.Delete("/signatures/{id}", s.handleDeleteSignature)
	r.Post("/signatures/{id}/default", s.handleDefaultSignature)

	r.Post("/verify", s.handleVerify)

	r.Get("/seal", s.handleGetSeal)
	r.Post("/seal", s.handlePutSeal)
	r.Delete("/seal", s.handleDeleteSeal)
}

// ownDoc loads one of the caller's documents (or templates); other people's → 404.
func (s *Server) ownDoc(w http.ResponseWriter, r *http.Request) (*store.Document, bool) {
	d, err := s.store.GetDocument(r.Context(), actorID(r.Context()), idParam(r, "id"))
	if err != nil {
		s.fail(w, err, "document")
		return nil, false
	}
	return d, true
}

// linkMayChange: a Pocket app acting through a link changes only what it sent.
func linkMayChange(ctx context.Context, d *store.Document) error {
	if app := linkApp(ctx); app != "" && d.Source != app {
		return forbidden("this document was not sent by %s", app)
	}
	return nil
}

func (s *Server) writeDoc(w http.ResponseWriter, r *http.Request, status int, d *store.Document) {
	dv, err := s.viewer(r.Context()).document(d)
	if err != nil {
		s.fail(w, err, "document")
		return
	}
	writeJSON(w, status, dv)
}

// ---- lists ----

var statusGroups = map[string][]string{
	"ended": {"completed", "declined", "voided", "expired"},
	"all":   nil, "": nil,
}

func (s *Server) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	st := r.URL.Query().Get("status")
	statuses, ok := statusGroups[st]
	if !ok {
		statuses = []string{st}
	}
	limit := queryInt(r, "limit")
	if limit <= 0 {
		limit = 50
	}
	ds, total, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Statuses: statuses, Q: r.URL.Query().Get("q"), Limit: limit, Offset: queryInt(r, "offset")})
	if err != nil {
		s.fail(w, err, "documents")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.viewer(ctx).rows(uid, ds), "total": total})
}

// ---- create ----

// createIn is the JSON way to make a document (Pocket apps, scripts).
type createIn struct {
	Title         string        `json:"title"`
	PDFBase64     string        `json:"pdf_base64"`
	FileName      string        `json:"file_name"`
	Message       string        `json:"message"`
	Recipients    []recipientIn `json:"recipients"`
	Fields        []fieldIn     `json:"fields"`
	AutoFields    bool          `json:"auto_fields"`
	Send          bool          `json:"send"`
	ExpiresInDays *int          `json:"expires_in_days"`
	RemindEvery   *int          `json:"remind_every"`
	OrderMode     string        `json:"order_mode"`
	Certificate   *bool         `json:"certificate"`
	SourceRef     string        `json:"source_ref"`
	SourceURL     string        `json:"source_url"`
	SelfSign      bool          `json:"self_sign"`
}

func (s *Server) handleCreateDocument(w http.ResponseWriter, r *http.Request) {
	s.createHandler(w, r, "document")
}

func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	s.createHandler(w, r, "template")
}

func (s *Server) createHandler(w http.ResponseWriter, r *http.Request, kind string) {
	ctx := r.Context()
	uid := actorID(ctx)
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload()+(1<<20))
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("the upload did not arrive (up to %d MB): %v", s.maxUpload()>>20, err))
			return
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "choose a PDF to upload (field file)")
			return
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, s.maxUpload()+1))
		if err != nil {
			s.fail(w, err, "read upload")
			return
		}
		self := queryBoolValue(r.FormValue("self_sign"))
		d, err := s.createFromPDF(ctx, uid, kind, r.FormValue("title"), hdr.Filename, data, self, linkApp(ctx), "", "")
		if err != nil {
			s.failUser(w, err, "create document")
			return
		}
		s.writeDoc(w, r, http.StatusCreated, d)
		return
	}
	var in createIn
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.maxUpload()*4/3+(1<<20))).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "send a PDF as multipart (field file) or JSON with pdf_base64")
		return
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.PDFBase64))
	if err != nil || len(data) == 0 {
		writeErr(w, http.StatusBadRequest, "pdf_base64 must be the PDF, base64")
		return
	}
	d, err := s.createFromJSON(ctx, uid, kind, in, data)
	if err != nil {
		s.failUser(w, err, "create document")
		return
	}
	if in.Send && kind == "document" {
		sent, emails, err := s.sendDocument(ctx, uid, d.ID, "")
		if err != nil {
			// the draft stays; say why it could not go out
			var ue *userErr
			if ok := asUserErr(err, &ue); ok {
				dv, _ := s.viewer(ctx).document(d)
				writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "the document was made but not sent: " + ue.msg, "document": dv})
				return
			}
			s.fail(w, err, "send")
			return
		}
		dv, err := s.viewer(ctx).document(sent)
		if err != nil {
			s.fail(w, err, "document")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"document": dv, "emails": emails})
		return
	}
	s.writeDoc(w, r, http.StatusCreated, d)
}

func asUserErr(err error, target **userErr) bool {
	ue, ok := err.(*userErr)
	if ok {
		*target = ue
	}
	return ok
}

func queryBoolValue(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func (s *Server) createFromJSON(ctx context.Context, uid int64, kind string, in createIn, pdf []byte) (*store.Document, error) {
	if len(in.Recipients) > 50 {
		return nil, badReq("up to 50 people")
	}
	d, err := s.createFromPDF(ctx, uid, kind, in.Title, in.FileName, pdf, in.SelfSign, linkApp(ctx), in.SourceRef, in.SourceURL)
	if err != nil {
		return nil, err
	}
	d.Message = clip(in.Message, 4000)
	if in.ExpiresInDays != nil {
		if *in.ExpiresInDays <= 0 {
			d.ExpiresAt = ""
		} else if *in.ExpiresInDays <= 365 {
			d.ExpiresAt = endOfDay(time.Now().AddDate(0, 0, *in.ExpiresInDays)).UTC().Format(time.RFC3339)
		}
	}
	if in.RemindEvery != nil && *in.RemindEvery >= 0 && *in.RemindEvery <= 30 {
		d.RemindEvery = *in.RemindEvery
	}
	if in.OrderMode == "parallel" || in.OrderMode == "sequential" {
		d.OrderMode = in.OrderMode
	}
	if in.Certificate != nil {
		d.Certificate = *in.Certificate
	}
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		return nil, err
	}
	if len(in.Recipients) > 0 && !d.SelfSign {
		for i := range in.Recipients {
			if in.Recipients[i].Position == 0 {
				in.Recipients[i].Position = i + 1
			}
		}
		rs, err := s.cleanRecipients(ctx, d, in.Recipients)
		if err != nil {
			return nil, err
		}
		if _, err := s.store.ReplaceRecipients(ctx, uid, d.ID, rs); err != nil {
			return nil, err
		}
	}
	rs, err := s.store.ListRecipients(ctx, uid, d.ID)
	if err != nil {
		return nil, err
	}
	f, err := s.store.GetFile(ctx, uid, d.FileID)
	if err != nil {
		return nil, err
	}
	var fields []store.Field
	for _, fi := range in.Fields {
		if fi.RecipientIndex < 0 || fi.RecipientIndex >= len(rs) {
			return nil, badReq("a box points at person %d; there are %d", fi.RecipientIndex, len(rs))
		}
		fi.RecipientID = rs[fi.RecipientIndex].ID
		fl, err := cleanField(fi, len(f.Pages), rs, d)
		if err != nil {
			return nil, err
		}
		fields = append(fields, fl)
	}
	if in.AutoFields && len(in.Fields) == 0 {
		fields = autoFields(rs, len(f.Pages))
	}
	if len(fields) > 0 {
		if _, err := s.store.ReplaceFields(ctx, uid, d.ID, fields); err != nil {
			return nil, err
		}
	}
	return s.store.GetDocument(ctx, uid, d.ID)
}

// autoFields puts a signature and a date box for every signer at the
// bottom of the last page, one row each, from the bottom up.
func autoFields(rs []store.Recipient, pages int) []store.Field {
	var out []store.Field
	row := 0
	for _, r := range rs {
		if r.Role != "signer" {
			continue
		}
		y := 0.86 - float64(row)*0.09
		if y < 0.05 {
			y = 0.05
		}
		out = append(out,
			store.Field{RecipientID: r.ID, Kind: "signature", Page: pages, X: 0.08, Y: y, W: 0.34, H: 0.06, Required: true},
			store.Field{RecipientID: r.ID, Kind: "date", Page: pages, X: 0.5, Y: y + 0.03, W: 0.2, H: 0.03, Required: true})
		row++
	}
	return out
}

// ---- one document ----

func (s *Server) handleGetDocument(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	s.writeDoc(w, r, http.StatusOK, d)
}

func (s *Server) handleUpdateDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.docMu.Lock()
	defer s.docMu.Unlock()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	var in struct {
		Title       string `json:"title"`
		Message     string `json:"message"`
		OrderMode   string `json:"order_mode"`
		ExpiresAt   string `json:"expires_at"`
		RemindEvery int    `json:"remind_every"`
		RemindMax   int    `json:"remind_max"`
		Certificate bool   `json:"certificate"`
		Text        string `json:"text"`
	}
	keys, err := decodeKeys(r, &in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	editable := d.Status == "draft"
	timing := d.Status == "draft" || d.Status == "pending"
	for k := range keys {
		switch k {
		case "title", "message", "order_mode", "certificate":
			if !editable {
				writeErr(w, http.StatusConflict, "it was sent already: only the last day and the reminders can change")
				return
			}
		case "expires_at", "remind_every", "remind_max":
			if !timing {
				writeErr(w, http.StatusConflict, "this document is over")
				return
			}
		}
	}
	if keys["title"] {
		if t := clip(in.Title, 200); t != "" {
			d.Title = t
		}
	}
	if keys["message"] {
		d.Message = clip(in.Message, 4000)
	}
	if keys["order_mode"] {
		if in.OrderMode != "parallel" && in.OrderMode != "sequential" {
			writeErr(w, http.StatusBadRequest, "order_mode is parallel or sequential")
			return
		}
		d.OrderMode = in.OrderMode
	}
	if keys["certificate"] {
		d.Certificate = in.Certificate
	}
	if keys["expires_at"] {
		v := strings.TrimSpace(in.ExpiresAt)
		switch {
		case v == "":
			d.ExpiresAt = ""
		default:
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				day, derr := time.ParseInLocation("2006-01-02", v, time.Local)
				if derr != nil {
					writeErr(w, http.StatusBadRequest, "expires_at is a date (YYYY-MM-DD) or a time (RFC 3339)")
					return
				}
				t = endOfDay(day)
			}
			if d.Status == "pending" && t.Before(time.Now()) {
				writeErr(w, http.StatusBadRequest, "pick a day that has not passed")
				return
			}
			d.ExpiresAt = t.UTC().Format(time.RFC3339)
		}
	}
	if keys["remind_every"] {
		if in.RemindEvery < 0 || in.RemindEvery > 30 {
			writeErr(w, http.StatusBadRequest, "remind every 0 (never) to 30 days")
			return
		}
		d.RemindEvery = in.RemindEvery
	}
	if keys["remind_max"] {
		if in.RemindMax < 0 || in.RemindMax > 10 {
			writeErr(w, http.StatusBadRequest, "0 to 10 reminders")
			return
		}
		d.RemindMax = in.RemindMax
	}
	if keys["text"] {
		d.Text = clip(in.Text, 400000)
	}
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		s.fail(w, err, "save document")
		return
	}
	s.writeDoc(w, r, http.StatusOK, d)
}

func (s *Server) handleDeleteDocument(w http.ResponseWriter, r *http.Request) {
	s.docMu.Lock()
	defer s.docMu.Unlock()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if d.Status == "pending" {
		writeErr(w, http.StatusConflict, "it is waiting for signatures: cancel it first")
		return
	}
	if err := s.store.DeleteDocument(r.Context(), d.UserID, d.ID); err != nil {
		s.fail(w, err, "delete document")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- people ----

type recipientIn struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Email       string  `json:"email"`
	Role        string  `json:"role"`
	RoleName    string  `json:"role_name"`
	Position    int     `json:"position"`
	AccessCode  *string `json:"access_code"`
	VerifyEmail bool    `json:"verify_email"`
	ContactID   *int64  `json:"contact_id"`
}

// cleanRecipients checks a draft's people; access codes are hashed (absent
// keeps the current one).
func (s *Server) cleanRecipients(ctx context.Context, d *store.Document, in []recipientIn) ([]store.Recipient, error) {
	have, err := s.store.ListRecipients(ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	known := map[int64]store.Recipient{}
	for _, r := range have {
		known[r.ID] = r
	}
	seen := map[string]bool{}
	out := make([]store.Recipient, 0, len(in))
	for i, ri := range in {
		email, ok := cleanEmail(ri.Email)
		if !ok {
			return nil, badReq("%s: the email address does not look right", firstNonEmpty(ri.Name, ri.Email))
		}
		// An empty email is fine while it is a draft (the editor saves as you
		// type); sending checks that everyone has one (checkReady).
		if email != "" && seen[email] {
			return nil, badReq("%s is on the list twice", email)
		}
		seen[email] = true
		role := firstNonEmpty(ri.Role, "signer")
		if !roles[role] {
			return nil, badReq("role is signer, approver, viewer or cc")
		}
		name := clip(ri.Name, 120)
		if name == "" && email != "" {
			name = email[:strings.Index(email, "@")]
		}
		pos := ri.Position
		if pos <= 0 {
			pos = i + 1
		}
		r := store.Recipient{ID: ri.ID, Name: name, Email: email, Role: role, RoleName: clip(ri.RoleName, 60), Position: pos,
			VerifyEmail: ri.VerifyEmail, ContactID: ri.ContactID}
		if old, ok := known[ri.ID]; ok {
			r.AccessCode = old.AccessCode
		} else {
			r.ID = 0
		}
		if ri.AccessCode != nil {
			code := strings.TrimSpace(*ri.AccessCode)
			switch {
			case code == "":
				r.AccessCode = ""
			case len(code) < 4 || len(code) > 64:
				return nil, badReq("an access code is 4 to 64 characters")
			default:
				h, err := bcrypt.GenerateFromPassword([]byte(code), bcrypt.DefaultCost)
				if err != nil {
					return nil, err
				}
				r.AccessCode = string(h)
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Server) handleReplaceRecipients(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.docMu.Lock()
	defer s.docMu.Unlock()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if d.Status != "draft" {
		writeErr(w, http.StatusConflict, "it was sent already: the people cannot change")
		return
	}
	var in []recipientIn
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "send a list of people")
		return
	}
	if len(in) > 50 {
		writeErr(w, http.StatusBadRequest, "up to 50 people")
		return
	}
	if d.SelfSign {
		writeErr(w, http.StatusConflict, "you sign this one yourself: send it as a normal document to add people")
		return
	}
	rs, err := s.cleanRecipients(ctx, d, in)
	if err != nil {
		s.failUser(w, err, "people")
		return
	}
	if _, err := s.store.ReplaceRecipients(ctx, d.UserID, d.ID, rs); err != nil {
		s.fail(w, err, "save people")
		return
	}
	_ = s.store.UpdateDocument(ctx, d) // touch updated_at
	v := s.viewer(ctx)
	all, _ := s.store.ListRecipients(ctx, d.UserID, d.ID)
	out := make([]recipientView, 0, len(all))
	for _, rr := range all {
		out = append(out, v.recipient(d, rr))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleChangeRecipient fixes a person's name or email after sending: a
// new link, and their invitation again when it is their turn.
func (s *Server) handleChangeRecipient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.docMu.Lock()
	d, ok := s.ownDoc(w, r)
	if !ok {
		s.docMu.Unlock()
		return
	}
	rec, err := s.store.GetRecipient(ctx, d.UserID, idParam(r, "rid"))
	if err != nil || rec.DocumentID != d.ID {
		s.docMu.Unlock()
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	var in struct{ Name, Email string }
	if err := decode(r, &in); err != nil {
		s.docMu.Unlock()
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	email, okE := cleanEmail(in.Email)
	if !okE || email == "" {
		s.docMu.Unlock()
		writeErr(w, http.StatusBadRequest, "the email address does not look right")
		return
	}
	switch {
	case d.Status == "draft":
	case d.Status != "pending":
		s.docMu.Unlock()
		writeErr(w, http.StatusConflict, "this document is over")
		return
	case rec.Status == "done" || rec.Status == "declined":
		s.docMu.Unlock()
		writeErr(w, http.StatusConflict, rec.Name+" has already answered")
		return
	}
	others, _ := s.store.ListRecipients(ctx, d.UserID, d.ID)
	for _, o := range others {
		if o.ID != rec.ID && o.Email == email {
			s.docMu.Unlock()
			writeErr(w, http.StatusBadRequest, email+" is on the list already")
			return
		}
	}
	oldEmail := rec.Email
	rec.Name = firstNonEmpty(clip(in.Name, 120), rec.Name)
	rec.Email = email
	var invite []store.Recipient
	if d.Status == "pending" && oldEmail != email {
		s.newLink(rec)
		rec.EmailError, rec.OpenedAt, rec.CodeFails, rec.EmailCode = "", "", 0, ""
		if rec.Status == "opened" {
			rec.Status = "sent"
		}
		if rec.Status == "sent" {
			rec.SentAt = store.Now()
			invite = append(invite, *rec)
		}
	}
	if err := s.store.UpdateRecipient(ctx, rec); err != nil {
		s.docMu.Unlock()
		s.fail(w, err, "save person")
		return
	}
	if d.Status == "pending" && oldEmail != email {
		s.audit(ctx, d, rec.ID, "email_changed", s.ownerActor(ctx, d.UserID), "", "", oldEmail+" → "+email+" (the old link stops working)")
	}
	s.docMu.Unlock()
	var res []emailResult
	if len(invite) > 0 && !d.SelfSign {
		res = s.inviteRecipients(ctx, d, invite, false)
	}
	fresh, _ := s.store.GetRecipient(ctx, d.UserID, rec.ID)
	if fresh == nil {
		fresh = rec
	}
	out := map[string]any{"recipient": s.viewer(ctx).recipient(d, *fresh), "emails": orEmpty(res)}
	writeJSON(w, http.StatusOK, out)
}

func orEmpty(r []emailResult) []emailResult {
	if r == nil {
		return []emailResult{}
	}
	return r
}

func (s *Server) handleResetLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.docMu.Lock()
	defer s.docMu.Unlock()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	rec, err := s.store.GetRecipient(ctx, d.UserID, idParam(r, "rid"))
	if err != nil || rec.DocumentID != d.ID {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if d.Status != "pending" || !rec.Acts() || rec.Status == "done" || rec.Status == "declined" {
		writeErr(w, http.StatusConflict, "only an open link can be replaced")
		return
	}
	s.newLink(rec)
	rec.CodeFails, rec.LockedUntil, rec.EmailCode = 0, "", ""
	if err := s.store.UpdateRecipient(ctx, rec); err != nil {
		s.fail(w, err, "new link")
		return
	}
	s.audit(ctx, d, rec.ID, "link_reset", s.ownerActor(ctx, d.UserID), "", "", "for "+actorOf(rec.Name, rec.Email)+" (the old link stops working)")
	writeJSON(w, http.StatusOK, s.viewer(ctx).recipient(d, *rec))
}

// ---- boxes ----

type fieldIn struct {
	ID             int64   `json:"id"`
	RecipientID    int64   `json:"recipient_id"`
	RecipientIndex int     `json:"recipient_index"` // JSON create only
	Kind           string  `json:"kind"`
	Page           int     `json:"page"`
	X              float64 `json:"x"`
	Y              float64 `json:"y"`
	W              float64 `json:"w"`
	H              float64 `json:"h"`
	Required       *bool   `json:"required"`
	Label          string  `json:"label"`
	Value          *string `json:"value"`
}

func finite(v ...float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// cleanField checks one box; a value is kept only on the owner's own boxes
// (filled in ahead in a self-signed draft).
func cleanField(fi fieldIn, pages int, rs []store.Recipient, d *store.Document) (store.Field, error) {
	var owner *store.Recipient
	for i := range rs {
		if rs[i].ID == fi.RecipientID {
			owner = &rs[i]
		}
	}
	if owner == nil {
		return store.Field{}, badReq("a box belongs to someone who is not on the list")
	}
	kind := firstNonEmpty(fi.Kind, "signature")
	if !fieldKinds[kind] {
		return store.Field{}, badReq("unknown box kind %q", fi.Kind)
	}
	if fi.Page < 1 || fi.Page > pages {
		return store.Field{}, badReq("a box is on page %d; the PDF has %d", fi.Page, pages)
	}
	if !finite(fi.X, fi.Y, fi.W, fi.H) || fi.W <= 0 || fi.H <= 0 || fi.W > 1 || fi.H > 1 {
		return store.Field{}, badReq("a box has no usable size")
	}
	f := store.Field{ID: fi.ID, RecipientID: fi.RecipientID, Kind: kind, Page: fi.Page, W: fi.W, H: fi.H, Required: true, Label: clip(fi.Label, 120)}
	f.X, f.Y = clamp01(fi.X), clamp01(fi.Y)
	if f.X+f.W > 1 {
		f.X = math.Max(0, 1-f.W)
	}
	if f.Y+f.H > 1 {
		f.Y = math.Max(0, 1-f.H)
	}
	if fi.Required != nil {
		f.Required = *fi.Required
	}
	if fi.Value != nil && d.SelfSign {
		f.Value = clip(*fi.Value, 3<<20)
	}
	return f, nil
}

func (s *Server) handleReplaceFields(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.docMu.Lock()
	defer s.docMu.Unlock()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if d.Status != "draft" {
		writeErr(w, http.StatusConflict, "it was sent already: the boxes cannot change")
		return
	}
	var in []fieldIn
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "send a list of boxes")
		return
	}
	if len(in) > 1000 {
		writeErr(w, http.StatusBadRequest, "up to 1000 boxes")
		return
	}
	rs, err := s.store.ListRecipients(ctx, d.UserID, d.ID)
	if err != nil {
		s.fail(w, err, "people")
		return
	}
	f, err := s.store.GetFile(ctx, d.UserID, d.FileID)
	if err != nil {
		s.fail(w, err, "file")
		return
	}
	fs := make([]store.Field, 0, len(in))
	for _, fi := range in {
		fl, err := cleanField(fi, len(f.Pages), rs, d)
		if err != nil {
			s.failUser(w, err, "boxes")
			return
		}
		if fl.Value != "" && (fl.Kind == "signature" || fl.Kind == "initials") {
			if fl.Value, err = s.cleanSignature(fl.Value); err != nil {
				writeErr(w, http.StatusBadRequest, "the signature could not be read: "+err.Error())
				return
			}
		}
		fs = append(fs, fl)
	}
	out, err := s.store.ReplaceFields(ctx, d.UserID, d.ID, fs)
	if err != nil {
		s.fail(w, err, "save boxes")
		return
	}
	_ = s.store.UpdateDocument(ctx, d)
	writeJSON(w, http.StatusOK, out)
}

// ---- send, remind, cancel ----

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if err := linkMayChange(ctx, d); err != nil {
		s.failUser(w, err, "send")
		return
	}
	var in struct {
		Message string `json:"message"`
	}
	_ = decode(r, &in)
	sent, emails, err := s.sendDocument(ctx, d.UserID, d.ID, in.Message)
	if err != nil {
		s.failUser(w, err, "send")
		return
	}
	dv, err := s.viewer(ctx).document(sent)
	if err != nil {
		s.fail(w, err, "document")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": dv, "emails": emails})
}

func (s *Server) handleRemind(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if err := linkMayChange(ctx, d); err != nil {
		s.failUser(w, err, "remind")
		return
	}
	if d.Status != "pending" {
		writeErr(w, http.StatusConflict, "only a document waiting for signatures gets reminders")
		return
	}
	var in struct {
		RecipientID int64 `json:"recipient_id"`
	}
	_ = decode(r, &in)
	var rs []store.Recipient
	if in.RecipientID != 0 {
		rec, err := s.store.GetRecipient(ctx, d.UserID, in.RecipientID)
		if err != nil || rec.DocumentID != d.ID {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if !rec.Acts() || (rec.Status != "sent" && rec.Status != "opened") {
			writeErr(w, http.StatusConflict, "it is not "+firstNonEmpty(rec.Name, rec.Email)+"'s turn")
			return
		}
		rs = append(rs, *rec)
	}
	writeJSON(w, http.StatusOK, map[string]any{"emails": s.remind(ctx, d, rs)})
}

func (s *Server) handleVoid(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if err := linkMayChange(ctx, d); err != nil {
		s.failUser(w, err, "cancel")
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	_ = decode(r, &in)
	if err := s.voidDocument(ctx, d, in.Reason); err != nil {
		s.failUser(w, err, "cancel")
		return
	}
	s.writeDoc(w, r, http.StatusOK, d)
}

// ---- copies ----

// copyDocument makes a new draft (or template) from d: same PDF, people and
// boxes, nothing filled in. people overrides names/emails by recipient id.
func (s *Server) copyDocument(ctx context.Context, d *store.Document, kind, title string, people map[int64]recipientIn, actor, actorIP, actorUA string) (*store.Document, error) {
	st, _ := s.store.GetSettings(ctx, d.UserID)
	nd := &store.Document{UserID: d.UserID, Kind: kind, Title: firstNonEmpty(clip(title, 200), d.Title), Message: d.Message, FileID: d.FileID,
		OrderMode: d.OrderMode, SelfSign: d.SelfSign && kind == "document", Certificate: d.Certificate, RemindEvery: d.RemindEvery, RemindMax: d.RemindMax}
	if kind == "document" {
		applyDefaults(st, nd)
		nd.OrderMode, nd.Certificate, nd.RemindEvery, nd.RemindMax = d.OrderMode, d.Certificate, d.RemindEvery, d.RemindMax
		if d.Kind == "template" {
			nd.TemplateID = &d.ID
		}
		if nd.SelfSign {
			nd.ExpiresAt, nd.RemindEvery = "", 0
		}
	}
	if err := s.store.CreateDocument(ctx, nd); err != nil {
		return nil, err
	}
	rs, err := s.store.ListRecipients(ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	ids := map[int64]int64{}
	for i, r := range rs {
		nr := store.Recipient{UserID: d.UserID, DocumentID: nd.ID, Name: r.Name, Email: r.Email, Role: r.Role, RoleName: r.RoleName,
			Position: r.Position, AccessCode: r.AccessCode, VerifyEmail: r.VerifyEmail, ContactID: r.ContactID}
		if kind == "template" && nr.RoleName == "" {
			nr.RoleName = firstNonEmpty(r.Name, fmt.Sprintf("Person %d", i+1))
		}
		if p, ok := people[r.ID]; ok {
			if p.Name != "" {
				nr.Name = clip(p.Name, 120)
			}
			if p.Email != "" {
				nr.Email = p.Email
			}
			if p.ContactID != nil {
				nr.ContactID = p.ContactID
			}
		}
		if err := s.store.CreateRecipient(ctx, &nr); err != nil {
			return nil, err
		}
		ids[r.ID] = nr.ID
	}
	fs, err := s.store.ListFields(ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	for _, f := range fs {
		nf := store.Field{UserID: d.UserID, DocumentID: nd.ID, RecipientID: ids[f.RecipientID], Kind: f.Kind, Page: f.Page,
			X: f.X, Y: f.Y, W: f.W, H: f.H, Required: f.Required, Label: f.Label}
		if err := s.store.CreateField(ctx, &nf); err != nil {
			return nil, err
		}
	}
	detail := "copy of " + printedID(d)
	if d.Kind == "template" && kind == "document" {
		detail = "from the template “" + d.Title + "”"
	}
	if actor == "" {
		actor = s.ownerActor(ctx, d.UserID)
	} else {
		detail += " (its public link)"
	}
	s.audit(ctx, nd, 0, "created", actor, actorIP, actorUA, detail)
	return s.store.GetDocument(ctx, d.UserID, nd.ID)
}

func (s *Server) handleDuplicate(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	nd, err := s.copyDocument(r.Context(), d, d.Kind, d.Title, nil, "", "", "")
	if err != nil {
		s.fail(w, err, "copy")
		return
	}
	s.writeDoc(w, r, http.StatusCreated, nd)
}

func (s *Server) handleSaveTemplate(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	var in struct {
		Title string `json:"title"`
	}
	_ = decode(r, &in)
	nd, err := s.copyDocument(r.Context(), d, "template", in.Title, nil, "", "", "")
	if err != nil {
		s.fail(w, err, "save as template")
		return
	}
	s.writeDoc(w, r, http.StatusCreated, nd)
}

// handleReseal makes the signed PDF again when it is missing.
func (s *Server) handleReseal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.docMu.Lock()
	defer s.docMu.Unlock()
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if d.Status != "completed" {
		writeErr(w, http.StatusConflict, "only a completed document has a signed PDF")
		return
	}
	if d.SealedFileID != nil {
		writeErr(w, http.StatusConflict, "the signed PDF is there already")
		return
	}
	if err := s.sealDocument(ctx, d); err != nil {
		s.fail(w, err, "make the signed PDF")
		return
	}
	s.writeDoc(w, r, http.StatusOK, d)
}

// ---- PDFs ----

func (s *Server) servePDF(w http.ResponseWriter, r *http.Request, f *store.File, name string, download bool) {
	data, err := s.fileBytes(f)
	if err != nil {
		s.fail(w, err, "pdf")
		return
	}
	disp := "inline"
	if download {
		disp = "attachment"
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": firstNonEmpty(name, "document.pdf")}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (s *Server) handleOriginalPDF(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	f, err := s.store.GetFile(r.Context(), d.UserID, d.FileID)
	if err != nil {
		s.fail(w, err, "pdf")
		return
	}
	s.servePDF(w, r, f, f.Name, queryBool(r, "download"))
}

func (s *Server) handleSignedPDF(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if d.SealedFileID == nil {
		writeErr(w, http.StatusNotFound, "there is no signed PDF yet")
		return
	}
	f, err := s.store.GetFile(r.Context(), d.UserID, *d.SealedFileID)
	if err != nil {
		s.fail(w, err, "pdf")
		return
	}
	s.servePDF(w, r, f, f.Name, queryBool(r, "download"))
}

func (s *Server) handleCertificatePDF(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	if d.Kind != "document" || d.Status == "draft" {
		writeErr(w, http.StatusConflict, "a certificate exists once the document was sent")
		return
	}
	c, err := s.certificateFor(r.Context(), d, "Certificate only, made "+time.Now().UTC().Format("2006-01-02 15:04")+" UTC — the history so far.")
	if err != nil {
		s.fail(w, err, "certificate")
		return
	}
	pdf, err := pdfseal.CertificatePDF(c)
	if err != nil {
		s.fail(w, err, "certificate")
		return
	}
	disp := "inline"
	if queryBool(r, "download") {
		disp = "attachment"
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": d.Title + " - certificate.pdf"}))
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(pdf)
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	d, ok := s.ownDoc(w, r)
	if !ok {
		return
	}
	es, err := s.store.ListAudit(r.Context(), d.UserID, d.ID)
	if err != nil {
		s.fail(w, err, "history")
		return
	}
	writeJSON(w, http.StatusOK, es)
}
