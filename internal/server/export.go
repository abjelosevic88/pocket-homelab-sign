package server

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/pdfseal"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- export / import of one person's data ----
//
// The JSON export carries everything a person owns here: documents and
// templates with their PDFs (base64), people, boxes (with what was filled
// in), the history, and their saved signatures. Signing links, access codes
// and email codes are never exported.

type exportDoc struct {
	App        string                 `json:"app"`
	Version    string                 `json:"version"`
	Exported   string                 `json:"exported_at"`
	Documents  []exportDocument       `json:"documents"`
	Signatures []store.SavedSignature `json:"signatures"`
}

type exportFile struct {
	Name   string           `json:"name"`
	SHA256 string           `json:"sha256"`
	Pages  []store.PageSize `json:"pages"`
	Data   []byte           `json:"data"` // base64 in JSON
}

type exportRecipient struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Role          string `json:"role"`
	RoleName      string `json:"role_name"`
	Position      int    `json:"position"`
	Status        string `json:"status"`
	VerifyEmail   bool   `json:"verify_email"`
	SentAt        string `json:"sent_at"`
	OpenedAt      string `json:"opened_at"`
	DoneAt        string `json:"done_at"`
	DeclinedAt    string `json:"declined_at"`
	DeclineReason string `json:"decline_reason"`
	IP            string `json:"ip"`
	UserAgent     string `json:"user_agent"`
	AuthMethod    string `json:"auth_method"`
}

type exportDocument struct {
	ID          int64              `json:"id"`
	Kind        string             `json:"kind"`
	Title       string             `json:"title"`
	Message     string             `json:"message"`
	Status      string             `json:"status"`
	OrderMode   string             `json:"order_mode"`
	SelfSign    bool               `json:"self_sign"`
	Certificate bool               `json:"certificate"`
	ExpiresAt   string             `json:"expires_at"`
	RemindEvery int                `json:"remind_every"`
	RemindMax   int                `json:"remind_max"`
	SentAt      string             `json:"sent_at"`
	CompletedAt string             `json:"completed_at"`
	VoidReason  string             `json:"void_reason"`
	TemplateID  *int64             `json:"template_id"`
	Uses        int                `json:"uses"`
	Text        string             `json:"text"`
	Summary     string             `json:"summary"`
	Source      string             `json:"source"`
	SourceRef   string             `json:"source_ref"`
	SourceURL   string             `json:"source_url"`
	CreatedAt   string             `json:"created_at"`
	UpdatedAt   string             `json:"updated_at"`
	File        *exportFile        `json:"file"`
	Sealed      *exportFile        `json:"sealed"`
	Recipients  []exportRecipient  `json:"recipients"`
	Fields      []store.Field      `json:"fields"`
	Audit       []store.AuditEvent `json:"audit"`
}

// allDocuments lists a person's documents and templates, oldest first.
func (s *Server) allDocuments(ctx context.Context, uid int64) ([]store.Document, error) {
	var out []store.Document
	for _, kind := range []string{"template", "document"} {
		ds, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Kind: kind, Limit: 1000000})
		if err != nil {
			return nil, err
		}
		out = append(out, ds...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Kind == "template") != (out[j].Kind == "template") {
			return out[i].Kind == "template" // templates first: documents may point at them
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *Server) exportFileOf(ctx context.Context, uid, id int64) *exportFile {
	if id == 0 {
		return nil
	}
	f, err := s.store.GetFile(ctx, uid, id)
	if err != nil {
		return nil
	}
	b, err := s.fileBytes(f)
	if err != nil {
		s.log.Warn("export: PDF missing on disk", "file", f.ID, "sha", f.SHA256)
		return nil
	}
	return &exportFile{Name: f.Name, SHA256: f.SHA256, Pages: f.Pages, Data: b}
}

func (s *Server) export(ctx context.Context, uid int64) exportDoc {
	doc := exportDoc{App: "pocket-sign", Version: Version, Exported: store.Now(), Documents: []exportDocument{}, Signatures: []store.SavedSignature{}}
	ds, err := s.allDocuments(ctx, uid)
	if err != nil {
		s.log.Warn("export", "err", err)
	}
	for _, d := range ds {
		e := exportDocument{ID: d.ID, Kind: d.Kind, Title: d.Title, Message: d.Message, Status: d.Status, OrderMode: d.OrderMode,
			SelfSign: d.SelfSign, Certificate: d.Certificate, ExpiresAt: d.ExpiresAt, RemindEvery: d.RemindEvery, RemindMax: d.RemindMax,
			SentAt: d.SentAt, CompletedAt: d.CompletedAt, VoidReason: d.VoidReason, TemplateID: d.TemplateID, Uses: d.Uses, Text: d.Text,
			Summary: d.Summary, Source: d.Source, SourceRef: d.SourceRef, SourceURL: d.SourceURL, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
			File: s.exportFileOf(ctx, uid, d.FileID)}
		if d.SealedFileID != nil {
			e.Sealed = s.exportFileOf(ctx, uid, *d.SealedFileID)
		}
		rs, _ := s.store.ListRecipients(ctx, uid, d.ID)
		for _, r := range rs {
			e.Recipients = append(e.Recipients, exportRecipient{ID: r.ID, Name: r.Name, Email: r.Email, Role: r.Role, RoleName: r.RoleName,
				Position: r.Position, Status: r.Status, VerifyEmail: r.VerifyEmail, SentAt: r.SentAt, OpenedAt: r.OpenedAt, DoneAt: r.DoneAt,
				DeclinedAt: r.DeclinedAt, DeclineReason: r.DeclineReason, IP: r.IP, UserAgent: r.UserAgent, AuthMethod: r.AuthMethod})
		}
		e.Fields, _ = s.store.ListFields(ctx, uid, d.ID)
		e.Audit, _ = s.store.ListAudit(ctx, uid, d.ID)
		doc.Documents = append(doc.Documents, e)
	}
	if sigs, err := s.store.ListSignatures(ctx, uid); err == nil {
		doc.Signatures = sigs
	}
	return doc
}

func (s *Server) handleExportJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Disposition", `attachment; filename="pocket-sign-export.json"`)
	writeJSON(w, http.StatusOK, s.export(r.Context(), actorID(r.Context())))
}

// handleExportCSV writes one row per document (templates left out).
func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	ds, err := s.allDocuments(ctx, uid)
	if err != nil {
		s.fail(w, err, "export")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="pocket-sign.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "title", "status", "created", "sent", "finished", "expires", "people", "signed_by", "declined_by", "self_signed", "made_by_app", "signed_pdf_sha256"})
	for _, d := range ds {
		if d.Kind != "document" {
			continue
		}
		rs, _ := s.store.ListRecipients(ctx, uid, d.ID)
		var people, done, declined []string
		for _, rc := range rs {
			people = append(people, fmt.Sprintf("%s <%s> (%s, %s)", rc.Name, rc.Email, rc.Role, rc.Status))
			if rc.Status == "done" && rc.Acts() {
				done = append(done, firstNonEmpty(rc.Name, rc.Email)+" "+rc.DoneAt)
			}
			if rc.Status == "declined" {
				declined = append(declined, firstNonEmpty(rc.Name, rc.Email))
			}
		}
		sha := ""
		if d.SealedFileID != nil {
			if f, err := s.store.GetFile(ctx, uid, *d.SealedFileID); err == nil {
				sha = f.SHA256
			}
		}
		_ = cw.Write([]string{strconv.FormatInt(d.ID, 10), d.Title, d.Status, d.CreatedAt, d.SentAt, d.CompletedAt, d.ExpiresAt,
			strings.Join(people, "; "), strings.Join(done, "; "), strings.Join(declined, "; "), strconv.FormatBool(d.SelfSign), d.Source, sha})
	}
	cw.Flush()
}

// importedPending is what a document still out for signatures becomes on
// import: its signing links belonged to the place it came from.
// maxImportBytes is the largest export POST /import takes.
const maxImportBytes = 512 << 20

const importedPending = "Imported from another Pocket Sign while it was still out for signatures: the links from there do not work here. Make a copy to send it again."

// handleImportJSON merges an export into the caller's own data. Each
// document keeps its identity (the export's id, remembered per person), so
// importing the same file twice adds nothing.
func (s *Server) handleImportJSON(w http.ResponseWriter, r *http.Request) {
	var doc exportDoc
	// an export carries every PDF inside it, so it may be far larger than a usual request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, max(s.cfg.MaxBodyBytes, maxImportBytes))).Decode(&doc); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json (or larger than the import allows)")
		return
	}
	if doc.App != "" && doc.App != "pocket-sign" {
		writeErr(w, http.StatusBadRequest, "this is not a Pocket Sign export")
		return
	}
	ctx := r.Context()
	uid := actorID(ctx)
	counts, err := s.importDoc(ctx, uid, doc)
	if err != nil {
		s.fail(w, err, "import")
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

func (s *Server) importDoc(ctx context.Context, uid int64, doc exportDoc) (map[string]int, error) {
	counts := map[string]int{"documents": 0, "templates": 0, "signatures": 0, "skipped": 0}
	key := func(kind string, old int64) string { return fmt.Sprintf("import:%d:%s:%d", uid, kind, old) }
	known := func(old int64) (int64, bool) {
		v, _, ok := s.store.CacheGet(ctx, key("doc", old))
		if !ok {
			return 0, false
		}
		n, _ := strconv.ParseInt(v, 10, 64)
		if _, err := s.store.GetDocument(ctx, uid, n); err != nil {
			return 0, false
		}
		return n, true
	}
	ids := map[int64]int64{}
	for _, e := range doc.Documents {
		if id, ok := known(e.ID); ok {
			ids[e.ID] = id
			continue
		}
		if e.File == nil || len(e.File.Data) == 0 {
			counts["skipped"]++
			continue
		}
		orig, err := s.importFile(ctx, uid, e.File)
		if err != nil {
			counts["skipped"]++
			continue
		}
		d := store.Document{UserID: uid, Kind: e.Kind, Title: e.Title, Message: e.Message, FileID: orig.ID, Status: e.Status,
			OrderMode: e.OrderMode, SelfSign: e.SelfSign, Certificate: e.Certificate, ExpiresAt: e.ExpiresAt, RemindEvery: e.RemindEvery,
			RemindMax: e.RemindMax, SentAt: e.SentAt, CompletedAt: e.CompletedAt, VoidReason: e.VoidReason, Uses: e.Uses, Text: e.Text,
			Summary: e.Summary, Source: e.Source, SourceRef: e.SourceRef, SourceURL: e.SourceURL, CreatedAt: e.CreatedAt, Filed: "{}"}
		if d.Kind != "template" {
			d.Kind = "document"
		}
		if d.OrderMode != "sequential" {
			d.OrderMode = "parallel"
		}
		switch d.Status {
		case "draft", "completed", "declined", "voided", "expired":
		case "pending":
			d.Status, d.VoidReason, d.CompletedAt = "voided", importedPending, store.Now()
		default:
			d.Status = "draft"
		}
		if d.Kind == "template" {
			d.Status = "draft"
		}
		if e.TemplateID != nil {
			if t, ok := ids[*e.TemplateID]; ok {
				d.TemplateID = &t
			}
		}
		if e.Sealed != nil && len(e.Sealed.Data) > 0 && d.Status == "completed" {
			if sf, err := s.importFile(ctx, uid, e.Sealed); err == nil {
				d.SealedFileID = &sf.ID
			}
		}
		if err := s.store.CreateDocument(ctx, &d); err != nil {
			counts["skipped"]++
			continue
		}
		rids := map[int64]int64{}
		for _, er := range e.Recipients {
			rc := store.Recipient{UserID: uid, DocumentID: d.ID, Name: er.Name, Email: er.Email, Role: er.Role, RoleName: er.RoleName,
				Position: er.Position, Status: er.Status, VerifyEmail: er.VerifyEmail, SentAt: er.SentAt, OpenedAt: er.OpenedAt, DoneAt: er.DoneAt,
				DeclinedAt: er.DeclinedAt, DeclineReason: er.DeclineReason, IP: er.IP, UserAgent: er.UserAgent, AuthMethod: er.AuthMethod}
			switch rc.Role {
			case "signer", "approver", "viewer", "cc":
			default:
				rc.Role = "signer"
			}
			if err := s.store.CreateRecipient(ctx, &rc); err == nil {
				rids[er.ID] = rc.ID
			}
		}
		for _, f := range e.Fields {
			rid, ok := rids[f.RecipientID]
			if !ok {
				continue
			}
			nf := f
			nf.ID, nf.UserID, nf.DocumentID, nf.RecipientID = 0, uid, d.ID, rid
			_ = s.store.CreateField(ctx, &nf)
		}
		for _, a := range e.Audit {
			na := a
			na.ID, na.UserID, na.DocumentID = 0, uid, d.ID
			if a.RecipientID != nil {
				if rid, ok := rids[*a.RecipientID]; ok {
					na.RecipientID = &rid
				} else {
					na.RecipientID = nil
				}
			}
			_ = s.store.AddAudit(ctx, &na)
		}
		ids[e.ID] = d.ID
		_ = s.store.CachePut(ctx, key("doc", e.ID), strconv.FormatInt(d.ID, 10))
		if d.Kind == "template" {
			counts["templates"]++
		} else {
			counts["documents"]++
		}
	}
	have, _ := s.store.ListSignatures(ctx, uid)
	seen := map[string]bool{}
	for _, g := range have {
		seen[g.Kind+":"+sigHash(g.Data)] = true
	}
	for _, g := range doc.Signatures {
		if !strings.HasPrefix(g.Data, "data:image/png;base64,") || seen[g.Kind+":"+sigHash(g.Data)] {
			continue
		}
		ng := store.SavedSignature{UserID: uid, Kind: g.Kind, Method: g.Method, Data: g.Data, TypedText: g.TypedText, Font: g.Font}
		if ng.Kind != "initials" {
			ng.Kind = "signature"
		}
		if err := s.store.CreateSignature(ctx, &ng); err == nil {
			seen[g.Kind+":"+sigHash(g.Data)] = true
			counts["signatures"]++
		}
	}
	return counts, nil
}

func sigHash(data string) string {
	h := sha256.Sum256([]byte(data))
	return hex.EncodeToString(h[:8])
}

// importFile stores an exported PDF for this person (the bytes are checked
// against the export's checksum).
func (s *Server) importFile(ctx context.Context, uid int64, f *exportFile) (*store.File, error) {
	sum := sha256.Sum256(f.Data)
	if f.SHA256 != "" && hex.EncodeToString(sum[:]) != f.SHA256 {
		return nil, fmt.Errorf("the PDF does not match its checksum")
	}
	pages, err := pdfseal.Pages(f.Data)
	if err != nil {
		return nil, err
	}
	return s.keepFile(ctx, uid, f.Name, f.Data, pages)
}
