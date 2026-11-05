package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/pdfseal"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- Check a PDF ----
//
// Anyone holding a PDF can ask whether it is exactly a document signed
// here: its sha256 is looked up among the kept files (any person — having
// the exact bytes is the proof). The answer names the document and who
// signed, nothing more. The digital seal is checked too.

type verifySigner struct {
	Name   string `json:"name"`
	DoneAt string `json:"done_at"`
	Role   string `json:"role"`
}

type verifyDoc struct {
	Title       string         `json:"title"`
	Status      string         `json:"status"`
	CompletedAt string         `json:"completed_at"`
	Signers     []verifySigner `json:"signers"`
}

type verifyResult struct {
	SHA256   string            `json:"sha256"`
	Match    bool              `json:"match"`
	Kind     string            `json:"kind"` // signed | original | ""
	Document *verifyDoc        `json:"document"`
	Seal     pdfseal.SealCheck `json:"seal"`
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload()+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "choose the PDF to check (up to the upload limit)")
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "choose the PDF to check (field file)")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, s.maxUpload()+1))
	if err != nil {
		s.fail(w, err, "read")
		return
	}
	sum := sha256.Sum256(data)
	out := verifyResult{SHA256: hex.EncodeToString(sum[:]), Seal: pdfseal.Check(data)}
	files, err := s.store.FilesBySHA(ctx, out.SHA256)
	if err != nil {
		s.fail(w, err, "check")
		return
	}
	for _, fl := range files {
		ds, err := s.store.DocumentsForFile(ctx, fl.ID)
		if err != nil {
			continue
		}
		for _, d := range ds {
			if d.Kind != "document" {
				continue
			}
			kind := "original"
			if d.SealedFileID != nil && *d.SealedFileID == fl.ID {
				kind = "signed"
			}
			if out.Match && (out.Kind == "signed" || kind == "original") {
				continue
			}
			out.Match, out.Kind = true, kind
			out.Document = s.verifyDocument(r, &d)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) verifyDocument(r *http.Request, d *store.Document) *verifyDoc {
	vd := &verifyDoc{Title: d.Title, Status: d.Status, CompletedAt: d.CompletedAt, Signers: []verifySigner{}}
	rs, _ := s.store.ListRecipients(r.Context(), d.UserID, d.ID)
	for _, rc := range rs {
		if rc.Acts() && rc.Status == "done" {
			vd.Signers = append(vd.Signers, verifySigner{Name: firstNonEmpty(rc.Name, "Someone"), DoneAt: rc.DoneAt, Role: rc.Role})
		}
	}
	return vd
}
