package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/pdfseal"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- the signed PDF ----
//
// The boxes go onto the pages, the certificate pages after them, then a
// digital seal over the whole file: the box's own key (made on first use,
// DATA_DIR/seal.key + seal.crt) or one the admin uploaded as a .p12
// (DATA_DIR/seal-own.key + seal-own.crt), which wins.

var (
	sealerMu  sync.Mutex
	sealerFor = map[string]*pdfseal.Sealer{} // by DATA_DIR
)

func (s *Server) sealPaths(own bool) (string, string) {
	if own {
		return filepath.Join(s.cfg.DataDir, "seal-own.key"), filepath.Join(s.cfg.DataDir, "seal-own.crt")
	}
	return filepath.Join(s.cfg.DataDir, "seal.key"), filepath.Join(s.cfg.DataDir, "seal.crt")
}

func (s *Server) sealHost() string {
	if u, err := url.Parse(s.cfg.BaseURL); err == nil && u.Host != "" {
		return u.Hostname()
	}
	return "this server"
}

// sealer is the key that seals signed PDFs (made on first use).
func (s *Server) sealer() (*pdfseal.Sealer, bool, error) {
	sealerMu.Lock()
	defer sealerMu.Unlock()
	if sl, ok := sealerFor[s.cfg.DataDir]; ok {
		_, own := s.ownSealExists()
		return sl, own, nil
	}
	if kp, cp := s.sealPaths(true); fileExists(kp) && fileExists(cp) {
		k, _ := os.ReadFile(kp)
		c, _ := os.ReadFile(cp)
		if sl, err := pdfseal.Load(k, c); err == nil {
			sealerFor[s.cfg.DataDir] = sl
			return sl, true, nil
		} else {
			s.log.Warn("own sealing certificate unusable, using the generated one", "err", err)
		}
	}
	kp, cp := s.sealPaths(false)
	if !fileExists(kp) || !fileExists(cp) {
		k, c, err := pdfseal.Generate("Pocket Sign — " + s.sealHost())
		if err != nil {
			return nil, false, err
		}
		if err := os.MkdirAll(s.cfg.DataDir, 0o755); err != nil {
			return nil, false, err
		}
		if err := os.WriteFile(kp, k, 0o600); err != nil {
			return nil, false, err
		}
		if err := os.WriteFile(cp, c, 0o644); err != nil {
			return nil, false, err
		}
	}
	k, err := os.ReadFile(kp)
	if err != nil {
		return nil, false, err
	}
	c, err := os.ReadFile(cp)
	if err != nil {
		return nil, false, err
	}
	sl, err := pdfseal.Load(k, c)
	if err != nil {
		return nil, false, err
	}
	sealerFor[s.cfg.DataDir] = sl
	return sl, false, nil
}

func (s *Server) ownSealExists() (string, bool) {
	kp, cp := s.sealPaths(true)
	return cp, fileExists(kp) && fileExists(cp)
}

func (s *Server) forgetSealer() {
	sealerMu.Lock()
	delete(sealerFor, s.cfg.DataDir)
	sealerMu.Unlock()
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// docID is the document's id as printed on the certificate.
func printedID(d *store.Document) string { return fmt.Sprintf("PS-%06d", d.ID) }

// signatureBytes decodes a data URL's PNG.
func signatureBytes(v string) []byte {
	i := strings.Index(v, ";base64,")
	if i < 0 {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(v[i+8:])
	if err != nil {
		return nil
	}
	return b
}

// certificateFor gathers what the certificate pages say about a document.
func (s *Server) certificateFor(ctx context.Context, d *store.Document, note string) (pdfseal.Certificate, error) {
	rs, err := s.store.ListRecipients(ctx, d.UserID, d.ID)
	if err != nil {
		return pdfseal.Certificate{}, err
	}
	fs, err := s.store.ListFields(ctx, d.UserID, d.ID)
	if err != nil {
		return pdfseal.Certificate{}, err
	}
	hist, err := s.store.ListAudit(ctx, d.UserID, d.ID)
	if err != nil {
		return pdfseal.Certificate{}, err
	}
	f, err := s.store.GetFile(ctx, d.UserID, d.FileID)
	if err != nil {
		return pdfseal.Certificate{}, err
	}
	name, email := s.senderName(ctx, d.UserID)
	box, _ := s.store.GetSettings(ctx, 0)
	c := pdfseal.Certificate{AppName: firstNonEmpty(box.SealName, "Pocket Sign"), Title: d.Title, DocumentID: printedID(d), FileName: f.Name,
		OriginalSHA: f.SHA256, Pages: len(f.Pages), Owner: actorOf(name, email), SentAt: d.SentAt, CompletedAt: d.CompletedAt,
		Status: d.Status, GeneratedFor: note}
	if base := strings.TrimRight(s.cfg.SigningBase(), "/"); base != "" {
		c.VerifyURL = base + "/check"
	}
	for _, r := range rs {
		p := pdfseal.Person{Name: firstNonEmpty(r.Name, r.Email), Email: r.Email, Role: r.Role, Status: r.Status, AuthMethod: r.AuthMethod,
			IP: r.IP, UserAgent: r.UserAgent, SentAt: r.SentAt, OpenedAt: r.OpenedAt, DoneAt: r.DoneAt, DeclinedAt: r.DeclinedAt, DeclineReason: r.DeclineReason}
		for _, kind := range []string{"signature", "initials"} {
			for _, fl := range fs {
				if p.Signature == nil && fl.RecipientID == r.ID && fl.Kind == kind && fl.Value != "" {
					p.Signature = signatureBytes(fl.Value)
				}
			}
		}
		c.People = append(c.People, p)
	}
	for _, e := range hist {
		if e.Action == "downloaded" {
			continue
		}
		c.History = append(c.History, pdfseal.Event{At: e.At, Action: e.Action, Actor: e.Actor, IP: e.IP, Detail: e.Detail})
	}
	return c, nil
}

// sealDocument makes the signed PDF of a completed document.
func (s *Server) sealDocument(ctx context.Context, d *store.Document) error {
	f, err := s.store.GetFile(ctx, d.UserID, d.FileID)
	if err != nil {
		return err
	}
	orig, err := s.fileBytes(f)
	if err != nil {
		return fmt.Errorf("the original PDF is missing: %w", err)
	}
	fs, err := s.store.ListFields(ctx, d.UserID, d.ID)
	if err != nil {
		return err
	}
	var items []pdfseal.Item
	for _, fl := range fs {
		if fl.Value == "" {
			continue
		}
		it := pdfseal.Item{Page: fl.Page, X: fl.X, Y: fl.Y, W: fl.W, H: fl.H, Kind: fl.Kind, Text: fl.Value}
		if fl.Kind == "signature" || fl.Kind == "initials" {
			it.Image, it.Text = signatureBytes(fl.Value), ""
		}
		items = append(items, it)
	}
	out, err := pdfseal.Stamp(orig, items)
	if err != nil {
		return err
	}
	if d.Certificate {
		c, err := s.certificateFor(ctx, d, "")
		if err != nil {
			return err
		}
		cert, err := pdfseal.CertificatePDF(c)
		if err != nil {
			return fmt.Errorf("certificate: %w", err)
		}
		if out, err = pdfseal.Append(out, cert); err != nil {
			return err
		}
	}
	detail := ""
	if sl, _, err := s.sealer(); err != nil {
		detail = "without a digital seal: " + err.Error()
	} else {
		box, _ := s.store.GetSettings(ctx, 0)
		sealed, err := sl.Seal(out, pdfseal.SealInfo{Name: firstNonEmpty(box.SealName, "Pocket Sign"), Location: s.sealHost(),
			Reason: "Signed by everyone through " + firstNonEmpty(box.SealName, "Pocket Sign") + " (" + printedID(d) + ")", At: time.Now()})
		if err != nil {
			detail = "without a digital seal: " + err.Error()
			s.log.Warn("digital seal", "document", d.ID, "err", err)
		} else {
			out = sealed
		}
	}
	pages, err := pdfseal.Pages(out)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(d.Title)
	name = strings.NewReplacer("/", "-", "\\", "-", "\"", "'", "\n", " ").Replace(name)
	sf, err := s.keepFile(ctx, d.UserID, firstNonEmpty(name, "document")+" - signed.pdf", out, pages)
	if err != nil {
		return err
	}
	d.SealedFileID = &sf.ID
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		return err
	}
	msg := "SHA-256 " + sf.SHA256
	if detail != "" {
		msg += ", " + detail
	}
	s.audit(ctx, d, 0, "sealed", "Pocket Sign", "", "", msg)
	return nil
}

// ---- Settings → Sealing (admin) ----

func (s *Server) handleGetSeal(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	sl, own, err := s.sealer()
	if err != nil {
		s.fail(w, err, "sealing key")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"subject": sl.Cert.Subject.CommonName, "issuer": sl.Cert.Issuer.CommonName,
		"not_after": sl.Cert.NotAfter.UTC().Format(time.RFC3339), "uploaded": own})
}

func (s *Server) handlePutSeal(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "send the certificate as a .p12 / .pfx file")
		return
	}
	f, _, err := r.FormFile("p12")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "send the certificate as a .p12 / .pfx file (field p12)")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		s.fail(w, err, "read certificate")
		return
	}
	k, c, err := pdfseal.FromPKCS12(data, r.FormValue("password"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	kp, cp := s.sealPaths(true)
	if err := os.WriteFile(kp, k, 0o600); err != nil {
		s.fail(w, err, "save certificate")
		return
	}
	if err := os.WriteFile(cp, c, 0o644); err != nil {
		s.fail(w, err, "save certificate")
		return
	}
	s.forgetSealer()
	s.handleGetSeal(w, r)
}

func (s *Server) handleDeleteSeal(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	kp, cp := s.sealPaths(true)
	for _, p := range []string{kp, cp} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.fail(w, err, "remove certificate")
			return
		}
	}
	s.forgetSealer()
	s.handleGetSeal(w, r)
}
