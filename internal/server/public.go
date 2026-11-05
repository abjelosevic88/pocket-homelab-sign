package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// publicRoutes are the signing pages' API: no account, the link is the key.
// Mounted at /api/v1/public on the app and on the public listener.
func (s *Server) publicRoutes(r chi.Router) {
	r.Use(s.rateLimit("public", 240, 5*time.Minute))
	r.Get("/sign/{token}", s.publicLocked(s.signView)) // a locked link answers with what it needs
	r.Get("/sign/{token}/pdf", s.public(s.signPDF))
	r.Post("/sign/{token}/unlock", s.publicLocked(s.signUnlock))
	r.Post("/sign/{token}/email-code", s.publicLocked(s.signEmailCode))
	r.Post("/sign/{token}/opened", s.public(s.signOpened))
	r.Post("/sign/{token}/complete", s.public(s.signComplete))
	r.Post("/sign/{token}/decline", s.public(s.signDecline))
	r.Get("/sign/{token}/download", s.public(s.signDownload))
	r.Get("/template/{token}", s.handleDirectView)
	r.With(s.rateLimit("direct", 10, time.Hour)).Post("/template/{token}", s.handleDirectStart)
	r.With(s.rateLimit("verify", 30, 10*time.Minute)).Post("/verify", s.handleVerify)
}

// signer is one person on one document, as the signing page sees them.
type signer struct {
	d      *store.Document
	r      *store.Recipient
	inApp  bool        // signed in here (the "To sign" list)
	viewer *store.User // inApp: who is looking
	open   bool        // codes passed (or none needed)
	token  string      // public: the link token
}

// authMethod is how this person was identified.
func (sg *signer) authMethod() string {
	if sg.inApp {
		return "account"
	}
	if sg.r.AuthMethod == "direct" {
		return "direct"
	}
	m := "link"
	if sg.r.AccessCode != "" {
		m += "+code"
	}
	if sg.r.VerifyEmail {
		m += "+email"
	}
	return m
}

func (sg *signer) meta(r *http.Request) signMeta {
	return signMeta{IP: clientIP(r), UserAgent: r.UserAgent(), AuthMethod: sg.authMethod(), At: time.Now()}
}

type signHandler func(w http.ResponseWriter, r *http.Request, sg *signer)

// resolveToken finds the person behind a signing link (sent documents only).
func (s *Server) resolveToken(ctx context.Context, tok string) (*signer, error) {
	if len(tok) < 20 || len(tok) > 100 {
		return nil, store.ErrNotFound
	}
	rec, err := s.store.RecipientByTokenHash(ctx, tokenHash(tok))
	if err != nil {
		return nil, err
	}
	d, err := s.store.DocumentByID(ctx, rec.DocumentID)
	if err != nil || d.Kind != "document" || d.Status == "draft" {
		return nil, store.ErrNotFound
	}
	return &signer{d: d, r: rec, token: tok}, nil
}

func (s *Server) publicSigner(w http.ResponseWriter, r *http.Request) (*signer, bool) {
	sg, err := s.resolveToken(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "This link does not work. It may have been replaced by a newer one — ask the sender to send it again.")
		return nil, false
	}
	sg.open = !needsUnlock(sg.r) || s.ticketOK(sg.r, r.Header.Get("X-Sign-Ticket"))
	return sg, true
}

func needsUnlock(r *store.Recipient) bool { return r.AccessCode != "" || r.VerifyEmail }

// public serves a signing-page route; locked links answer with the lock.
func (s *Server) public(h signHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		sg, ok := s.publicSigner(w, r)
		if !ok {
			return
		}
		if !sg.open {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "enter the code first", "locked": true})
			return
		}
		h(w, r, sg)
	}
}

// publicLocked serves the unlock routes (they work before the code).
func (s *Server) publicLocked(h signHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		sg, ok := s.publicSigner(w, r)
		if !ok {
			return
		}
		h(w, r, sg)
	}
}

// inbox serves a "To sign" route: the person signed in here is the recipient.
func (s *Server) inbox(h signHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		me := userFrom(ctx)
		rec, err := s.store.RecipientByID(ctx, idParam(r, "rid"))
		if err != nil || me == nil || linkApp(ctx) != "" || !strings.EqualFold(rec.Email, me.Email) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		d, err := s.store.DocumentByID(ctx, rec.DocumentID)
		if err != nil || d.Kind != "document" || d.Status == "draft" {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		h(w, r, &signer{d: d, r: rec, inApp: true, viewer: me, open: true})
	}
}

// ---- the signing page ----

const consentText = "I agree to sign this document electronically. My electronic signature counts the same as my handwritten one, and I have read the document."

type signingField struct {
	store.Field
	Mine  bool `json:"mine"`
	Color int  `json:"color"`
}

type signingView struct {
	Locked         bool   `json:"locked"`
	NeedsCode      bool   `json:"needs_code"`
	NeedsEmailCode bool   `json:"needs_email_code"`
	EmailHint      string `json:"email_hint"`
	Document       struct {
		Title     string           `json:"title"`
		Message   string           `json:"message"`
		Status    string           `json:"status"`
		OrderMode string           `json:"order_mode"`
		ExpiresAt string           `json:"expires_at"`
		Pages     []store.PageSize `json:"pages"`
		Sender    struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"sender"`
		AppTitle string `json:"app_title"`
	} `json:"document"`
	Me struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Email  string `json:"email"`
		Role   string `json:"role"`
		Status string `json:"status"`
		DoneAt string `json:"done_at"`
	} `json:"me"`
	Recipients []signingPerson `json:"recipients"`
	Fields     []signingField  `json:"fields"`
	Consent    string          `json:"consent"`
	CanAct     bool            `json:"can_act"`
	WhyNot     string          `json:"why_not"`
	Download   string          `json:"download"`
	Saved      *savedPair      `json:"saved,omitempty"`
}

type signingPerson struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Status string `json:"status"`
	Color  int    `json:"color"`
	Me     bool   `json:"me"`
}

type savedPair struct {
	Signature *store.SavedSignature `json:"signature"`
	Initials  *store.SavedSignature `json:"initials"`
}

func emailHint(e string) string {
	at := strings.Index(e, "@")
	if at < 1 {
		return ""
	}
	return e[:1] + strings.Repeat("•", min(at-1, 6)) + e[at:]
}

func (s *Server) buildSigningView(ctx context.Context, sg *signer) (*signingView, error) {
	d, r := sg.d, sg.r
	v := &signingView{Consent: consentText, Recipients: []signingPerson{}, Fields: []signingField{}}
	name, email := s.senderName(ctx, d.UserID)
	box, _ := s.store.GetSettings(ctx, 0)
	v.Document.Title, v.Document.Status = d.Title, d.Status
	v.Document.Sender.Name, v.Document.Sender.Email = name, email
	v.Document.AppTitle = firstNonEmpty(box.Title, "Pocket Sign")
	v.Me.ID, v.Me.Name, v.Me.Role, v.Me.Status = r.ID, r.Name, r.Role, r.Status
	v.Document.Pages = []store.PageSize{}
	if !sg.open {
		v.Locked, v.NeedsCode, v.NeedsEmailCode = true, r.AccessCode != "", r.VerifyEmail
		v.EmailHint = emailHint(r.Email)
		return v, nil
	}
	v.Me.Email, v.Me.DoneAt = r.Email, r.DoneAt
	v.Document.Message, v.Document.OrderMode, v.Document.ExpiresAt = d.Message, d.OrderMode, d.ExpiresAt
	if f, err := s.store.GetFile(ctx, d.UserID, d.FileID); err == nil {
		v.Document.Pages = f.Pages
	}
	rs, err := s.store.ListRecipients(ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	color := map[int64]int{}
	done := map[int64]bool{}
	for i, o := range rs {
		color[o.ID] = i
		done[o.ID] = o.Status == "done"
		v.Recipients = append(v.Recipients, signingPerson{ID: o.ID, Name: firstNonEmpty(o.Name, "Someone"), Role: o.Role, Status: o.Status, Color: i, Me: o.ID == r.ID})
	}
	fs, err := s.store.ListFields(ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	for _, f := range fs {
		mine := f.RecipientID == r.ID
		if !mine && !done[f.RecipientID] {
			f.Value, f.FilledAt = "", ""
		}
		v.Fields = append(v.Fields, signingField{Field: f, Mine: mine, Color: color[f.RecipientID]})
	}
	v.WhyNot = whyNot(d, r, rs)
	v.CanAct = v.WhyNot == "" && r.Acts()
	if d.Status == "completed" && d.SealedFileID != nil {
		if sg.inApp {
			v.Download = "/api/v1/inbox/" + itoa(r.ID) + "/download"
		} else {
			v.Download = "/api/v1/public/sign/" + sg.token + "/download"
		}
	}
	if sg.inApp && sg.viewer != nil {
		v.Saved = &savedPair{}
		if g, err := s.store.DefaultSignature(ctx, sg.viewer.ID, "signature"); err == nil {
			v.Saved.Signature = g
		}
		if g, err := s.store.DefaultSignature(ctx, sg.viewer.ID, "initials"); err == nil {
			v.Saved.Initials = g
		}
	}
	return v, nil
}

func (s *Server) writeSigning(w http.ResponseWriter, r *http.Request, sg *signer) {
	v, err := s.buildSigningView(r.Context(), sg)
	if err != nil {
		s.fail(w, err, "signing page")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) signView(w http.ResponseWriter, r *http.Request, sg *signer) {
	s.writeSigning(w, r, sg)
}

func (s *Server) signPDF(w http.ResponseWriter, r *http.Request, sg *signer) {
	f, err := s.store.GetFile(r.Context(), sg.d.UserID, sg.d.FileID)
	if err != nil {
		s.fail(w, err, "pdf")
		return
	}
	s.servePDF(w, r, f, f.Name, false)
}

func (s *Server) signOpened(w http.ResponseWriter, r *http.Request, sg *signer) {
	if sg.r.Acts() {
		s.markOpened(r.Context(), sg.d, sg.r, sg.meta(r))
	}
	s.writeSigning(w, r, sg)
}

func (s *Server) signComplete(w http.ResponseWriter, r *http.Request, sg *signer) {
	ctx := r.Context()
	var in struct {
		Consent bool `json:"consent"`
		Values  []struct {
			ID    int64  `json:"id"`
			Value string `json:"value"`
		} `json:"values"`
		SaveSignature   bool   `json:"save_signature"`
		SignatureMethod string `json:"signature_method"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !in.Consent {
		writeErr(w, http.StatusBadRequest, "please agree to sign electronically first")
		return
	}
	values := map[int64]string{}
	for _, v := range in.Values {
		values[v.ID] = v.Value
	}
	if err := s.signAs(ctx, sg.d, sg.r, values, sg.meta(r)); err != nil {
		s.failUser(w, err, "sign")
		return
	}
	if in.SaveSignature && sg.inApp && sg.viewer != nil {
		s.keepSignatures(ctx, sg, in.SignatureMethod)
	}
	s.refresh(ctx, sg)
	s.writeSigning(w, r, sg)
}

// keepSignatures saves the signature (and initials) someone just used as
// their own for next time, unless they have one of that kind already.
func (s *Server) keepSignatures(ctx context.Context, sg *signer, method string) {
	fs, err := s.store.ListFields(ctx, sg.d.UserID, sg.d.ID)
	if err != nil {
		return
	}
	if method != "draw" && method != "type" && method != "upload" {
		method = "draw"
	}
	for _, kind := range []string{"signature", "initials"} {
		if _, err := s.store.DefaultSignature(ctx, sg.viewer.ID, kind); err == nil {
			continue
		}
		for _, f := range fs {
			if f.RecipientID == sg.r.ID && f.Kind == kind && f.Value != "" {
				_ = s.store.CreateSignature(ctx, &store.SavedSignature{UserID: sg.viewer.ID, Kind: kind, Method: method, Data: f.Value})
				break
			}
		}
	}
}

func (s *Server) refresh(ctx context.Context, sg *signer) {
	if d, err := s.store.DocumentByID(ctx, sg.d.ID); err == nil {
		sg.d = d
	}
	if r, err := s.store.RecipientByID(ctx, sg.r.ID); err == nil {
		sg.r = r
	}
}

func (s *Server) signDecline(w http.ResponseWriter, r *http.Request, sg *signer) {
	ctx := r.Context()
	var in struct {
		Reason string `json:"reason"`
	}
	_ = decode(r, &in)
	if err := s.declineAs(ctx, sg.d, sg.r, in.Reason, sg.meta(r)); err != nil {
		s.failUser(w, err, "decline")
		return
	}
	s.refresh(ctx, sg)
	s.writeSigning(w, r, sg)
}

func (s *Server) signDownload(w http.ResponseWriter, r *http.Request, sg *signer) {
	ctx := r.Context()
	if sg.d.Status != "completed" || sg.d.SealedFileID == nil {
		writeErr(w, http.StatusNotFound, "the signed PDF is ready once everyone has signed")
		return
	}
	f, err := s.store.GetFile(ctx, sg.d.UserID, *sg.d.SealedFileID)
	if err != nil {
		s.fail(w, err, "pdf")
		return
	}
	if !sg.inApp {
		s.audit(ctx, sg.d, sg.r.ID, "downloaded", actorOf(sg.r.Name, sg.r.Email), clientIP(r), r.UserAgent(), "the signed PDF")
	}
	s.servePDF(w, r, f, f.Name, true)
}

// ---- codes ----

func emailCodeHash(rid int64, code string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", rid, code)))
	return hex.EncodeToString(sum[:])
}

func (s *Server) signUnlock(w http.ResponseWriter, r *http.Request, sg *signer) {
	ctx := r.Context()
	var in struct {
		Code      string `json:"code"`
		EmailCode string `json:"email_code"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	s.docMu.Lock()
	defer s.docMu.Unlock()
	rec, err := s.store.GetRecipient(ctx, sg.d.UserID, sg.r.ID)
	if err != nil {
		s.fail(w, err, "unlock")
		return
	}
	if !needsUnlock(rec) {
		writeJSON(w, http.StatusOK, map[string]any{"ticket": s.ticket(rec, time.Now().Add(ticketTTL))})
		return
	}
	if rec.LockedUntil != "" {
		if t, err := time.Parse(time.RFC3339Nano, rec.LockedUntil); err == nil && time.Now().Before(t) {
			writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("Too many wrong codes. Try again in %d minutes.", int(time.Until(t).Minutes())+1))
			return
		}
	}
	code, emailCode := strings.TrimSpace(in.Code), strings.TrimSpace(in.EmailCode)
	if rec.AccessCode == "" && emailCode == "" {
		emailCode = code
	}
	if !rec.VerifyEmail && code == "" {
		code = emailCode
	}
	ok := true
	if rec.AccessCode != "" && bcrypt.CompareHashAndPassword([]byte(rec.AccessCode), []byte(code)) != nil {
		ok = false
	}
	if rec.VerifyEmail {
		fresh := false
		if t, err := time.Parse(time.RFC3339Nano, rec.EmailCodeAt); err == nil && time.Since(t) < 15*time.Minute {
			fresh = true
		}
		if !fresh || rec.EmailCode == "" || emailCodeHash(rec.ID, emailCode) != rec.EmailCode {
			ok = false
		}
	}
	meta := sg.meta(r)
	if !ok {
		rec.CodeFails++
		msg := "That code is not right."
		if rec.CodeFails >= 5 {
			rec.CodeFails = 0
			rec.LockedUntil = time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339Nano)
			msg = "Too many wrong codes. Try again in 15 minutes."
		}
		_ = s.store.UpdateRecipient(ctx, rec)
		s.audit(ctx, sg.d, rec.ID, "code_failed", actorOf(rec.Name, rec.Email), meta.IP, meta.UserAgent, "")
		status := http.StatusUnauthorized
		if rec.LockedUntil != "" {
			status = http.StatusTooManyRequests
		}
		writeJSON(w, status, map[string]any{"error": msg, "needs_code": rec.AccessCode != "", "needs_email_code": rec.VerifyEmail})
		return
	}
	rec.CodeFails, rec.LockedUntil, rec.EmailCode = 0, "", ""
	if err := s.store.UpdateRecipient(ctx, rec); err != nil {
		s.fail(w, err, "unlock")
		return
	}
	s.audit(ctx, sg.d, rec.ID, "code_ok", actorOf(rec.Name, rec.Email), meta.IP, meta.UserAgent, authDetail(sg.authMethod()))
	writeJSON(w, http.StatusOK, map[string]any{"ticket": s.ticket(rec, time.Now().Add(ticketTTL))})
}

func (s *Server) signEmailCode(w http.ResponseWriter, r *http.Request, sg *signer) {
	ctx := r.Context()
	if !sg.r.VerifyEmail {
		writeErr(w, http.StatusBadRequest, "no emailed code is needed for this link")
		return
	}
	if sg.d.Status != "pending" && sg.d.Status != "completed" {
		writeErr(w, http.StatusConflict, whyNot(sg.d, sg.r, nil))
		return
	}
	s.docMu.Lock()
	rec, err := s.store.GetRecipient(ctx, sg.d.UserID, sg.r.ID)
	if err != nil {
		s.docMu.Unlock()
		s.fail(w, err, "code")
		return
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.EmailCodeAt); err == nil && time.Since(t) < time.Minute {
		s.docMu.Unlock()
		writeErr(w, http.StatusTooManyRequests, "A code was just sent. Wait a minute before asking for another one.")
		return
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(1000000))
	code := fmt.Sprintf("%06d", n.Int64())
	rec.EmailCode, rec.EmailCodeAt = emailCodeHash(rec.ID, code), store.Now()
	err = s.store.UpdateRecipient(ctx, rec)
	s.docMu.Unlock()
	if err != nil {
		s.fail(w, err, "code")
		return
	}
	if err := s.sendEmailCode(ctx, sg.d, rec, code); err != nil {
		s.log.Warn("email code", "document", sg.d.ID, "err", err)
		writeErr(w, http.StatusBadGateway, "The code could not be emailed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "email_hint": emailHint(rec.Email)})
}

// ---- helpers ----

// clientIP is the caller's address (RealIP has run when TRUST_PROXY is on).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
