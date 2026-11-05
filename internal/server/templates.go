package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- templates ----
//
// A template is a document row of kind "template": a PDF with people
// (roles such as "Tenant", with or without a name and email) and boxes.
// "Use" copies it into a new document; the public link lets anyone fill in
// the first person and sign, which makes a new document each time.

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	ds, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Kind: "template", Q: r.URL.Query().Get("q"), Limit: 200})
	if err != nil {
		s.fail(w, err, "templates")
		return
	}
	writeJSON(w, http.StatusOK, s.viewer(ctx).templateRows(uid, ds))
}

func (s *Server) ownTemplate(w http.ResponseWriter, r *http.Request) (*store.Document, bool) {
	d, ok := s.ownDoc(w, r)
	if !ok {
		return nil, false
	}
	if d.Kind != "template" {
		writeErr(w, http.StatusNotFound, "not found")
		return nil, false
	}
	return d, true
}

func (s *Server) handleUseTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, ok := s.ownTemplate(w, r)
	if !ok {
		return
	}
	var in struct {
		Title   string `json:"title"`
		Message string `json:"message"`
		People  []struct {
			RecipientID int64  `json:"recipient_id"`
			Name        string `json:"name"`
			Email       string `json:"email"`
			ContactID   *int64 `json:"contact_id"`
		} `json:"people"`
		Send bool `json:"send"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	people := map[int64]recipientIn{}
	for _, p := range in.People {
		email, ok := cleanEmail(p.Email)
		if !ok {
			writeErr(w, http.StatusBadRequest, firstNonEmpty(p.Name, p.Email)+": the email address does not look right")
			return
		}
		people[p.RecipientID] = recipientIn{Name: p.Name, Email: email, ContactID: p.ContactID}
	}
	d, err := s.copyDocument(ctx, t, "document", in.Title, people, "", "", "")
	if err != nil {
		s.fail(w, err, "use template")
		return
	}
	if strings.TrimSpace(in.Message) != "" {
		d.Message = clip(in.Message, 4000)
		_ = s.store.UpdateDocument(ctx, d)
	}
	t.Uses++
	_ = s.store.UpdateDocument(ctx, t)
	if !in.Send {
		s.writeDoc(w, r, http.StatusCreated, d)
		return
	}
	sent, emails, err := s.sendDocument(ctx, d.UserID, d.ID, "")
	if err != nil {
		var ue *userErr
		if asUserErr(err, &ue) {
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
}

// directRole is who fills in a template's public link: the first person
// (by position) who acts.
func directRole(rs []store.Recipient) *store.Recipient {
	sortByPosition(rs)
	for i := range rs {
		if rs[i].Acts() {
			return &rs[i]
		}
	}
	return nil
}

func (s *Server) handleTemplateDirect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, ok := s.ownTemplate(w, r)
	if !ok {
		return
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Enabled {
		rs, err := s.store.ListRecipients(ctx, t.UserID, t.ID)
		if err != nil {
			s.fail(w, err, "people")
			return
		}
		first := directRole(rs)
		if first == nil {
			writeErr(w, http.StatusBadRequest, "add the person who fills in the link first (someone who signs)")
			return
		}
		fs, _ := s.store.ListFields(ctx, t.UserID, t.ID)
		boxes := 0
		for _, f := range fs {
			if f.RecipientID == first.ID {
				boxes++
			}
		}
		if first.Role == "signer" && boxes == 0 {
			writeErr(w, http.StatusBadRequest, firstNonEmpty(first.RoleName, first.Name, "The first person")+" has no box to sign: place at least one")
			return
		}
		for _, o := range rs {
			if o.ID != first.ID && o.Email == "" {
				writeErr(w, http.StatusBadRequest, firstNonEmpty(o.RoleName, o.Name, "someone")+" needs a name and email: only the first person is filled in by whoever opens the link")
				return
			}
		}
		if t.DirectNonce == "" {
			t.DirectNonce = newNonce()
		}
		t.DirectHash = tokenHash(s.templateToken(t))
	} else {
		t.DirectNonce, t.DirectHash = "", ""
	}
	if err := s.store.UpdateDocument(ctx, t); err != nil {
		s.fail(w, err, "template link")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"direct_url": s.templateLink(t)})
}

// ---- the template's public link ----

func (s *Server) directTemplate(w http.ResponseWriter, r *http.Request) (*store.Document, bool) {
	tok := chi.URLParam(r, "token")
	t, err := s.store.TemplateByDirectHash(r.Context(), tokenHash(tok))
	if err != nil || t.DirectNonce == "" || s.templateToken(t) != tok {
		writeErr(w, http.StatusNotFound, "This link does not work any more. Ask the person who shared it for a new one.")
		return nil, false
	}
	return t, true
}

func (s *Server) handleDirectView(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	t, ok := s.directTemplate(w, r)
	if !ok {
		return
	}
	rs, _ := s.store.ListRecipients(ctx, t.UserID, t.ID)
	first := directRole(rs)
	if first == nil {
		writeErr(w, http.StatusNotFound, "This link does not work any more.")
		return
	}
	name, _ := s.senderName(ctx, t.UserID)
	pages := []store.PageSize{}
	if f, err := s.store.GetFile(ctx, t.UserID, t.FileID); err == nil {
		pages = f.Pages
	}
	fs, _ := s.store.ListFields(ctx, t.UserID, t.ID)
	mine := []store.Field{}
	for _, f := range fs {
		if f.RecipientID == first.ID {
			f.Value = ""
			mine = append(mine, f)
		}
	}
	box, _ := s.store.GetSettings(ctx, 0)
	writeJSON(w, http.StatusOK, map[string]any{"title": t.Title, "message": t.Message, "sender": map[string]string{"name": name},
		"role_name": firstNonEmpty(first.RoleName, first.Name), "pages": pages, "fields": mine, "app_title": firstNonEmpty(box.Title, "Pocket Sign")})
}

// handleDirectStart makes a document from the template for whoever opened
// its link and answers with their own signing link's token.
func (s *Server) handleDirectStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, ok := s.directTemplate(w, r)
	if !ok {
		return
	}
	var in struct{ Name, Email string }
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	email, okE := cleanEmail(in.Email)
	name := clip(in.Name, 120)
	if !okE || email == "" {
		writeErr(w, http.StatusBadRequest, "please type your email address")
		return
	}
	if name == "" {
		writeErr(w, http.StatusBadRequest, "please type your name")
		return
	}
	rs, _ := s.store.ListRecipients(ctx, t.UserID, t.ID)
	first := directRole(rs)
	if first == nil {
		writeErr(w, http.StatusNotFound, "This link does not work any more.")
		return
	}
	for _, o := range rs {
		if o.ID != first.ID && o.Email == email {
			writeErr(w, http.StatusBadRequest, "please use your own email address")
			return
		}
	}
	d, err := s.copyDocument(ctx, t, "document", t.Title+" — "+name, map[int64]recipientIn{first.ID: {Name: name, Email: email}}, actorOf(name, email), clientIP(r), r.UserAgent())
	if err != nil {
		s.fail(w, err, "start")
		return
	}
	// whoever opened the link goes first, the others after them
	d.OrderMode = "sequential"
	_ = s.store.UpdateDocument(ctx, d)
	drs, _ := s.store.ListRecipients(ctx, d.UserID, d.ID)
	var visitor *store.Recipient
	for i := range drs {
		if drs[i].Email == email {
			drs[i].Position, drs[i].AuthMethod = 0, "direct"
			_ = s.store.UpdateRecipient(ctx, &drs[i])
			visitor = &drs[i]
		}
	}
	t.Uses++
	_ = s.store.UpdateDocument(ctx, t)
	if _, _, err := s.sendDocument(ctx, d.UserID, d.ID, ""); err != nil {
		s.failUser(w, err, "start")
		return
	}
	if visitor == nil {
		writeErr(w, http.StatusInternalServerError, "start: the signer went missing")
		return
	}
	fresh, err := s.store.GetRecipient(ctx, d.UserID, visitor.ID)
	if err != nil {
		s.fail(w, err, "start")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": s.recipientToken(fresh)})
}
