package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/pocket"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// linkPickRoutes are the routes that reach the other Pocket apps (pickers,
// filing), email and the AI helpers.
func (s *Server) linkPickRoutes(r chi.Router) {
	r.Get("/people", s.handlePeople)
	r.Get("/links/documents", s.handlePickDocuments)
	r.Get("/links/files", s.handlePickFiles)
	r.Get("/links/invoicing", s.handlePickInvoices)
	r.Post("/documents/import", s.handleImport)
	r.Post("/documents/{id}/file", s.handleFile)
	r.Post("/documents/{id}/summary", s.handleSummaryAI)
	r.Post("/documents/{id}/message", s.handleMessageAI)
	r.Post("/ai/fields", s.handleFieldsAI)
	r.Post("/inbox/{rid}/explain", s.handleExplainAI)
	r.Post("/email/test", s.handleEmailTest)
}

// pick answers a picker: {connected, items, error?, app_url?}.
func pick(w http.ResponseWriter, items any, err error, app pocketApp, appURL string) {
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"connected": !isNotConnected(err), "items": []any{},
			"error": app.name + ": " + strings.TrimPrefix(err.Error(), app.name+" "), "app_url": appURL})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connected": true, "items": items, "app_url": appURL})
}

// linkFail maps a failed call to another Pocket app to a plain answer.
func (s *Server) linkFail(w http.ResponseWriter, err error, app pocketApp) {
	var fb *pocket.Forbidden
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case isNotConnected(err):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, pocket.ErrNotFound):
		writeErr(w, http.StatusBadGateway, app.name+": not found there (it may have been deleted)")
	case errors.As(err, &fb):
		writeErr(w, http.StatusBadGateway, app.name+" does not allow this yet ("+fb.Error()+") — update "+app.name)
	default:
		writeErr(w, http.StatusBadGateway, app.name+": "+strings.TrimPrefix(err.Error(), app.name+": "))
	}
}

// ---- people ----

type personOut struct {
	Name      string `json:"name"`
	Email     string `json:"email"`
	Source    string `json:"source"` // recent | contacts | box
	ContactID *int64 `json:"contact_id,omitempty"`
}

// handlePeople suggests people to send to: the ones you sent to before,
// your Pocket Contacts and the accounts on this box (names and emails only).
func (s *Server) handlePeople(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	uid := actorID(ctx)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	lq := strings.ToLower(q)
	out := []personOut{}
	seen := map[string]bool{}
	add := func(p personOut) {
		p.Email = strings.ToLower(strings.TrimSpace(p.Email))
		if p.Email == "" || !strings.Contains(p.Email, "@") || seen[p.Email] {
			return
		}
		seen[p.Email] = true
		out = append(out, p)
	}
	if recent, err := s.store.RecentPeople(ctx, uid, q, 8); err == nil {
		for _, p := range recent {
			add(personOut{Name: p.Name, Email: p.Email, Source: "recent"})
		}
	}
	if q != "" {
		if conn, err := optional(s.clients(ctx, uid).conn(ctx, appContacts, scopeContactsRead)); err == nil && conn != nil {
			if cs, err := conn.client.SearchContacts(ctx, q, 10); err == nil {
				for _, c := range cs {
					id := c.ID
					for _, e := range c.Emails {
						add(personOut{Name: c.FN, Email: e, Source: "contacts", ContactID: &id})
					}
				}
			}
		}
	}
	if users, err := s.store.ListUsers(ctx); err == nil {
		for _, u := range users {
			if lq == "" || strings.Contains(strings.ToLower(u.Name), lq) || strings.Contains(strings.ToLower(u.Email), lq) {
				add(personOut{Name: u.Name, Email: u.Email, Source: "box"})
			}
		}
	}
	if len(out) > 15 {
		out = out[:15]
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- pickers ----

type pickedDocument struct {
	ID            int64  `json:"id"`
	Title         string `json:"title"`
	Created       string `json:"created"`
	Mime          string `json:"mime"`
	Correspondent string `json:"correspondent"`
}

func (s *Server) handlePickDocuments(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	uid := actorID(ctx)
	conn, err := s.clients(ctx, uid).conn(ctx, appDocuments, scopeDocumentsRead)
	if err != nil {
		pick(w, nil, err, appDocuments, "")
		return
	}
	docs, err := conn.client.SearchDocuments(ctx, strings.TrimSpace(r.URL.Query().Get("q")), 60)
	items := []pickedDocument{}
	for _, d := range docs {
		if d.Mime != "" && d.Mime != "application/pdf" && !strings.HasSuffix(strings.ToLower(d.OriginalName), ".pdf") {
			continue
		}
		items = append(items, pickedDocument{ID: d.ID, Title: firstNonEmpty(d.Title, d.OriginalName), Created: d.Created, Mime: d.Mime, Correspondent: d.Correspondent})
		if len(items) == 25 {
			break
		}
	}
	pick(w, items, err, appDocuments, conn.public)
}

type pickedFile struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Space    string `json:"space,omitempty"`
}

func (s *Server) handlePickFiles(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	uid := actorID(ctx)
	conn, err := s.clients(ctx, uid).conn(ctx, appFiles, scopeFilesRead)
	if err != nil {
		pick(w, nil, err, appFiles, "")
		return
	}
	space := strings.TrimSpace(r.URL.Query().Get("space"))
	dir := "/" + strings.Trim(r.URL.Query().Get("path"), "/")
	es, err := conn.client.ListFiles(ctx, space, dir)
	items := []pickedFile{}
	for _, e := range es {
		if strings.HasPrefix(e.Name, ".") || (!e.IsDir && !strings.HasSuffix(strings.ToLower(e.Name), ".pdf")) {
			continue
		}
		items = append(items, pickedFile{Name: e.Name, Path: firstNonEmpty(e.Path, path.Join(dir, e.Name)), Dir: e.IsDir, Size: e.Size, Modified: e.Modified, Space: space})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Dir != items[j].Dir {
			return items[i].Dir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	pick(w, items, err, appFiles, conn.public)
}

type pickedInvoice struct {
	ID       int64   `json:"id"`
	Number   string  `json:"number"`
	Client   string  `json:"client"`
	Total    float64 `json:"total"`
	Currency string  `json:"currency"`
	IssuedOn string  `json:"issued_on"`
	Status   string  `json:"status"`
}

func (s *Server) handlePickInvoices(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	uid := actorID(ctx)
	conn, err := s.clients(ctx, uid).conn(ctx, appInvoicing, scopeInvoicesRead)
	if err != nil {
		pick(w, nil, err, appInvoicing, "")
		return
	}
	invs, err := conn.client.Invoices(ctx, strings.TrimSpace(r.URL.Query().Get("q")), 25)
	items := []pickedInvoice{}
	for _, v := range invs {
		items = append(items, pickedInvoice{ID: v.ID, Number: v.Number, Client: v.ClientName, Total: v.Total, Currency: v.Currency, IssuedOn: v.IssueDate, Status: v.Status})
	}
	pick(w, items, err, appInvoicing, conn.public)
}

// ---- start from a PDF in another Pocket app ----

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		App      string `json:"app"`
		ID       int64  `json:"id"`
		Path     string `json:"path"`
		Space    string `json:"space"`
		Title    string `json:"title"`
		SelfSign bool   `json:"self_sign"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	uid := actorID(ctx)
	cl := s.clients(ctx, uid)
	max := s.cfg.MaxUploadBytes
	var pdf []byte
	var title, name string
	var app pocketApp
	var err error
	switch in.App {
	case "documents":
		app = appDocuments
		var conn *siblingConn
		if conn, err = cl.conn(ctx, appDocuments, scopeDocumentsRead); err == nil {
			var meta struct {
				Document pocket.Document `json:"document"`
			}
			if e := conn.client.Do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/documents/%d", in.ID), nil, nil, &meta); e == nil {
				title, name = meta.Document.Title, meta.Document.OriginalName
			}
			pdf, _, err = conn.client.DownloadDocument(ctx, in.ID, max)
		}
	case "files":
		app = appFiles
		var conn *siblingConn
		if conn, err = cl.conn(ctx, appFiles, scopeFilesRead); err == nil {
			name = path.Base(in.Path)
			title = strings.TrimSuffix(name, path.Ext(name))
			pdf, _, err = conn.client.DownloadFile(ctx, in.Space, in.Path, max)
		}
	case "invoicing":
		app = appInvoicing
		var conn *siblingConn
		if conn, err = cl.conn(ctx, appInvoicing, scopeInvoicesRead); err == nil {
			var inv pocket.Invoice
			if e := conn.client.Do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/invoices/%d", in.ID), nil, nil, &inv); e == nil && inv.Number != "" {
				title = "Invoice " + inv.Number
				if inv.ClientName != "" {
					title += " — " + inv.ClientName
				}
			}
			name = safePDFName(firstNonEmpty(title, fmt.Sprintf("Invoice %d", in.ID))) + ".pdf"
			pdf, err = conn.client.InvoicePDF(ctx, in.ID, max)
			var fb *pocket.Forbidden
			if errors.As(err, &fb) {
				err = &notConnected{"this Pocket Invoicing version does not let other apps read invoice PDFs yet — update Pocket Invoicing"}
			}
		}
	default:
		writeErr(w, http.StatusBadRequest, "app is documents, files or invoicing")
		return
	}
	if err != nil {
		s.linkFail(w, err, app)
		return
	}
	if !bytes.HasPrefix(bytes.TrimLeft(pdf, " \r\n\t\x00"), []byte("%PDF")) {
		writeErr(w, http.StatusBadRequest, "that is not a PDF — only PDFs can be signed here")
		return
	}
	title = firstNonEmpty(strings.TrimSpace(in.Title), strings.TrimSpace(title), strings.TrimSuffix(name, path.Ext(name)), "Document")
	d, err := s.createDraftFromPDF(ctx, uid, title, firstNonEmpty(name, safePDFName(title)+".pdf"), pdf, in.SelfSign, "", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dv, err := s.viewer(ctx).document(d)
	if err != nil {
		s.fail(w, err, "document")
		return
	}
	writeJSON(w, http.StatusCreated, dv)
}

// ---- save the signed PDF in another Pocket app (by hand) ----

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To   string `json:"to"`
		Path string `json:"path"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	app := appDocuments
	switch in.To {
	case "documents":
	case "files":
		app = appFiles
	default:
		writeErr(w, http.StatusBadRequest, "to is documents or files")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	uid := actorID(ctx)
	d, err := s.store.GetDocument(ctx, uid, idParam(r, "id"))
	if err != nil {
		s.fail(w, err, "document")
		return
	}
	if d.Status != "completed" || d.SealedFileID == nil {
		writeErr(w, http.StatusConflict, "only a signed document can be saved there")
		return
	}
	f, err := s.store.GetFile(ctx, uid, *d.SealedFileID)
	if err != nil {
		s.fail(w, err, "signed PDF")
		return
	}
	pdf, err := s.fileBytes(f)
	if err != nil {
		s.fail(w, err, "signed PDF")
		return
	}
	url, err := s.fileSigned(ctx, d, in.To, in.Path, pdf, firstNonEmpty(f.Name, safePDFName(d.Title)+" - signed.pdf"))
	if err != nil {
		s.linkFail(w, err, app)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": url})
}
