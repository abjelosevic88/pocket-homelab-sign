package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/pdfseal"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- the signing flow: drafts, sending, signing, the end ----
//
// Every change of a document's state happens under s.docMu, writes its
// history lines, and only then runs the side effects (hooks.go: emails,
// pushes, events, tasks). Sending and reminding wait for the emails (the
// owner sees what happened); what a signer does runs the side effects in
// the background so their page answers at once.

// userErr is a problem the person can fix; it reaches them as is.
type userErr struct {
	code int
	msg  string
}

func (e *userErr) Error() string { return e.msg }

func badReq(format string, a ...any) error {
	return &userErr{http.StatusBadRequest, fmt.Sprintf(format, a...)}
}
func conflictErr(format string, a ...any) error {
	return &userErr{http.StatusConflict, fmt.Sprintf(format, a...)}
}
func forbidden(format string, a ...any) error {
	return &userErr{http.StatusForbidden, fmt.Sprintf(format, a...)}
}

// failUser answers with the user-facing message of a userErr, else like fail.
func (s *Server) failUser(w http.ResponseWriter, err error, context string) {
	var ue *userErr
	if errors.As(err, &ue) {
		writeErr(w, ue.code, ue.msg)
		return
	}
	s.fail(w, err, context)
}

// hookWG tracks side effects running in the background (tests wait on it).
var hookWG sync.WaitGroup

// later runs side effects after the request, with their own deadline.
func (s *Server) later(f func(ctx context.Context)) {
	hookWG.Add(1)
	go func() {
		defer hookWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		f(ctx)
	}()
}

// ---- PDFs on disk ----

func (s *Server) blobPath(sha string) string {
	return filepath.Join(s.cfg.DataDir, "files", sha[:2], sha+".pdf")
}

// saveBlob writes bytes content-addressed (once) and returns their sha256.
func (s *Server) saveBlob(data []byte) (string, error) {
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	p := s.blobPath(sha)
	if fi, err := os.Stat(p); err == nil && fi.Size() == int64(len(data)) {
		now := time.Now()
		_ = os.Chtimes(p, now, now) // fresh again: the cleaner leaves it alone
		return sha, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	tmp := p + ".tmp-" + newNonce()[:8]
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return sha, nil
}

// fileBytes reads a kept PDF.
func (s *Server) fileBytes(f *store.File) ([]byte, error) {
	if f == nil || len(f.SHA256) < 2 {
		return nil, store.ErrNotFound
	}
	return os.ReadFile(s.blobPath(f.SHA256))
}

// keepFile stores a PDF for a person.
func (s *Server) keepFile(ctx context.Context, uid int64, name string, data []byte, pages []pdfseal.Page) (*store.File, error) {
	sha, err := s.saveBlob(data)
	if err != nil {
		return nil, err
	}
	f := &store.File{UserID: uid, SHA256: sha, Name: name, Size: int64(len(data))}
	for _, p := range pages {
		f.Pages = append(f.Pages, store.PageSize{W: p.W, H: p.H})
	}
	if err := s.store.CreateFile(ctx, f); err != nil {
		return nil, err
	}
	return f, nil
}

// gcFiles forgets file rows no document uses any more (after an hour) and
// removes PDFs from disk that no row points at.
func (s *Server) gcFiles(ctx context.Context) {
	cut := time.Now().Add(-time.Hour)
	if n, err := s.store.DropOrphanFiles(ctx, cut.UTC().Format(time.RFC3339Nano)); err != nil {
		s.log.Warn("clean files", "err", err)
	} else if n > 0 {
		s.log.Debug("clean files: rows", "removed", n)
	}
	known, err := s.store.KnownSHAs(ctx)
	if err != nil {
		return
	}
	root := filepath.Join(s.cfg.DataDir, "files")
	_ = filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return nil
		}
		name := de.Name()
		sha := strings.TrimSuffix(name, ".pdf")
		if known[sha] {
			return nil
		}
		if fi, err := de.Info(); err == nil && fi.ModTime().After(cut) {
			return nil
		}
		if err := os.Remove(p); err == nil {
			s.log.Debug("clean files: removed", "file", name)
		}
		return nil
	})
}

// ---- who did it ----

func actorOf(name, email string) string {
	name, email = strings.TrimSpace(name), strings.TrimSpace(email)
	switch {
	case name != "" && email != "" && !strings.EqualFold(name, email):
		return name + " <" + email + ">"
	case email != "":
		return email
	}
	return name
}

// ownerActor is the person (or the Pocket app acting for them) doing something.
func (s *Server) ownerActor(ctx context.Context, uid int64) string {
	u := userFrom(ctx)
	if u == nil || u.ID != uid {
		u, _ = s.store.GetUser(ctx, uid)
	}
	who := "Pocket Sign"
	if u != nil {
		who = actorOf(u.Name, u.Email)
	}
	if app := linkApp(ctx); app != "" {
		return "Pocket " + titleCase(app) + " for " + who
	}
	return who
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (s *Server) audit(ctx context.Context, d *store.Document, rid int64, action, actor, ip, ua, detail string) {
	e := &store.AuditEvent{UserID: d.UserID, DocumentID: d.ID, Action: action, Actor: actor, IP: ip, UserAgent: ua, Detail: detail}
	if rid != 0 {
		e.RecipientID = &rid
	}
	if err := s.store.AddAudit(ctx, e); err != nil {
		s.log.Warn("history", "action", action, "err", err)
	}
}

// senderName is how the owner signs off in emails and on the signing page.
func (s *Server) senderName(ctx context.Context, uid int64) (string, string) {
	u, err := s.store.GetUser(ctx, uid)
	if err != nil {
		return "Pocket Sign", ""
	}
	st, _ := s.store.GetSettings(ctx, uid)
	return firstNonEmpty(st.SenderName, u.Name, u.Email), u.Email
}

// ---- drafts ----

// applyDefaults gives a new document the owner's usual expiry, reminders,
// order and certificate.
func applyDefaults(st store.Settings, d *store.Document) {
	if st.DefaultExpiryDays > 0 {
		d.ExpiresAt = endOfDay(time.Now().AddDate(0, 0, st.DefaultExpiryDays)).UTC().Format(time.RFC3339)
	}
	d.RemindEvery = st.DefaultRemindEvery
	d.RemindMax = 3
	d.OrderMode = firstNonEmpty(st.DefaultOrder, "parallel")
	d.Certificate = st.DefaultCertificate
}

func endOfDay(t time.Time) time.Time {
	y, m, dd := t.Date()
	return time.Date(y, m, dd, 23, 59, 0, 0, t.Location())
}

func titleFromFile(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.TrimSuffix(name, filepath.Ext(name))
	name = strings.NewReplacer("_", " ").Replace(name)
	return strings.TrimSpace(name)
}

// createDraftFromPDF checks a PDF, keeps it and makes a draft document of
// it with the owner's defaults (self-sign: the owner is its only signer).
func (s *Server) createDraftFromPDF(ctx context.Context, uid int64, title, filename string, pdf []byte, selfSign bool, source, sourceRef, sourceURL string) (*store.Document, error) {
	return s.createFromPDF(ctx, uid, "document", title, filename, pdf, selfSign, source, sourceRef, sourceURL)
}

func (s *Server) createFromPDF(ctx context.Context, uid int64, kind, title, filename string, pdf []byte, selfSign bool, source, sourceRef, sourceURL string) (*store.Document, error) {
	if int64(len(pdf)) > s.maxUpload() {
		return nil, badReq("the PDF is %d MB; up to %d MB can be signed", len(pdf)>>20, s.maxUpload()>>20)
	}
	keep, pages, err := pdfseal.Prepare(pdf)
	if err != nil {
		return nil, badReq("%s", err.Error())
	}
	filename = firstNonEmpty(strings.TrimSpace(filepath.Base(filename)), "document.pdf")
	if !strings.HasSuffix(strings.ToLower(filename), ".pdf") {
		filename += ".pdf"
	}
	f, err := s.keepFile(ctx, uid, filename, keep, pages)
	if err != nil {
		return nil, err
	}
	st, _ := s.store.GetSettings(ctx, uid)
	d := &store.Document{UserID: uid, Kind: kind, Title: clip(firstNonEmpty(strings.TrimSpace(title), titleFromFile(filename), "Document"), 200),
		FileID: f.ID, SelfSign: selfSign && kind == "document", Source: source, SourceRef: clip(sourceRef, 200), SourceURL: clip(sourceURL, 500)}
	applyDefaults(st, d)
	if kind == "template" {
		d.ExpiresAt = ""
	}
	if d.SelfSign {
		d.ExpiresAt, d.RemindEvery = "", 0
		d.OrderMode = "parallel"
	}
	if err := s.store.CreateDocument(ctx, d); err != nil {
		return nil, err
	}
	if d.SelfSign {
		u, err := s.store.GetUser(ctx, uid)
		if err != nil {
			return nil, err
		}
		me := &store.Recipient{UserID: uid, DocumentID: d.ID, Name: firstNonEmpty(u.Name, u.Email), Email: u.Email, Role: "signer", Position: 1}
		if err := s.store.CreateRecipient(ctx, me); err != nil {
			return nil, err
		}
	}
	detail := fmt.Sprintf("from %s (%d %s)", filename, len(pages), plural(len(pages), "page", "pages"))
	s.audit(ctx, d, 0, "created", s.ownerActor(ctx, uid), "", "", detail)
	return d, nil
}

func (s *Server) maxUpload() int64 {
	if s.cfg.MaxUploadBytes > 0 {
		return s.cfg.MaxUploadBytes
	}
	return 40 << 20
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func clip(v string, n int) string {
	v = strings.TrimSpace(v)
	if len([]rune(v)) <= n {
		return v
	}
	return string([]rune(v)[:n])
}

// cleanEmail lower-cases and checks an address ("" stays "").
func cleanEmail(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return "", true
	}
	a, err := mail.ParseAddress(v)
	if err != nil || a.Address != v || len(v) > 254 || !strings.Contains(v[strings.LastIndex(v, "@")+1:], ".") && !strings.HasSuffix(v, "@localhost") {
		return "", false
	}
	return v, true
}

var roles = map[string]bool{"signer": true, "approver": true, "viewer": true, "cc": true}

var fieldKinds = map[string]bool{"signature": true, "initials": true, "name": true, "email": true, "date": true, "text": true, "checkbox": true, "company": true, "title": true}

// ---- sending ----

// sendDocument checks a draft and sends it: everyone gets a link; those
// whose turn it is get an email (hooks), the others wait for theirs.
func (s *Server) sendDocument(ctx context.Context, uid, docID int64, message string) (*store.Document, []emailResult, error) {
	s.docMu.Lock()
	d, err := s.store.GetDocument(ctx, uid, docID)
	if err != nil {
		s.docMu.Unlock()
		return nil, nil, err
	}
	invite, err := s.sendLocked(ctx, d, message)
	s.docMu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	var res []emailResult
	if !d.SelfSign && len(invite) > 0 {
		res = s.inviteRecipients(ctx, d, invite, false)
	}
	if res == nil {
		res = []emailResult{}
	}
	if fresh, err := s.store.GetDocument(ctx, uid, docID); err == nil {
		d = fresh
	}
	return d, res, nil
}

func (s *Server) sendLocked(ctx context.Context, d *store.Document, message string) ([]store.Recipient, error) {
	if d.Kind != "document" {
		return nil, badReq("a template is not sent; use it to make a document")
	}
	if d.Status != "draft" {
		return nil, conflictErr("this document was already sent")
	}
	rs, err := s.store.ListRecipients(ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	fs, err := s.store.ListFields(ctx, d.UserID, d.ID)
	if err != nil {
		return nil, err
	}
	if err := s.checkReady(ctx, d, rs, fs); err != nil {
		return nil, err
	}
	now := store.Now()
	if strings.TrimSpace(message) != "" {
		d.Message = clip(message, 4000)
	}
	d.Status, d.SentAt = "pending", now
	for i := range rs {
		r := &rs[i]
		s.newLink(r)
		r.Status = "waiting"
	}
	invite := nextUp(d, rs)
	for i := range rs {
		r := &rs[i]
		for _, n := range invite {
			if n.ID == r.ID {
				r.Status, r.SentAt = "sent", now
			}
		}
		if err := s.store.UpdateRecipient(ctx, r); err != nil {
			return nil, err
		}
	}
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		return nil, err
	}
	acting := 0
	for _, r := range rs {
		if r.Acts() {
			acting++
		}
	}
	detail := fmt.Sprintf("to %d %s", acting, plural(acting, "person", "people"))
	if d.SelfSign {
		detail = "to sign it yourself"
	} else if d.OrderMode == "sequential" {
		detail += ", one after another"
	}
	s.audit(ctx, d, 0, "sent", s.ownerActor(ctx, d.UserID), "", "", detail)
	// return the fresh rows of the people whose turn it is
	var out []store.Recipient
	for _, r := range rs {
		for _, n := range invite {
			if n.ID == r.ID {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// checkReady says what is missing before a draft can go out.
func (s *Server) checkReady(ctx context.Context, d *store.Document, rs []store.Recipient, fs []store.Field) error {
	acting := 0
	seen := map[string]bool{}
	boxes := map[int64]int{}
	for _, f := range fs {
		boxes[f.RecipientID]++
	}
	st, _ := s.store.GetSettings(ctx, d.UserID)
	for _, r := range rs {
		who := firstNonEmpty(r.Name, r.Email, "someone")
		if r.Email == "" {
			return badReq("%s has no email address", who)
		}
		if _, ok := cleanEmail(r.Email); !ok {
			return badReq("%s: the email address does not look right", who)
		}
		if seen[r.Email] {
			return badReq("%s is on the list twice", r.Email)
		}
		seen[r.Email] = true
		if r.Acts() {
			acting++
		}
		switch {
		case r.Role == "signer" && boxes[r.ID] == 0:
			return badReq("%s has no box to sign: place at least one", who)
		case r.Role != "signer" && boxes[r.ID] > 0:
			return badReq("only people who sign get boxes: %s %s", who, roleDoes(r.Role))
		}
		if r.VerifyEmail && s.emailVia(st) == "none" {
			return badReq("%s should get a code by email, but sending email is off (Settings → Email)", who)
		}
	}
	if acting == 0 {
		return badReq("add at least one person who signs, approves or reads it")
	}
	if d.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, d.ExpiresAt); err == nil && t.Before(time.Now().Add(time.Minute)) {
			return badReq("the last day to sign has already passed: pick a later day")
		}
	}
	return nil
}

func roleDoes(role string) string {
	switch role {
	case "approver":
		return "approves it"
	case "viewer":
		return "only reads it"
	case "cc":
		return "only gets a copy"
	}
	return "signs it"
}

// nextUp is who should have the document now and does not yet (rs in
// position order): everyone acting at once, or the next step in turn.
func nextUp(d *store.Document, rs []store.Recipient) []store.Recipient {
	var out []store.Recipient
	if d.OrderMode != "sequential" {
		for _, r := range rs {
			if r.Acts() && r.Status == "waiting" {
				out = append(out, r)
			}
		}
		return out
	}
	step := -1
	for _, r := range rs {
		if r.Acts() && r.Status != "done" {
			if step == -1 || r.Position < step {
				step = r.Position
			}
		}
	}
	if step == -1 {
		return nil
	}
	for _, r := range rs {
		if r.Acts() && r.Position == step && r.Status == "waiting" {
			out = append(out, r)
		}
	}
	return out
}

// ---- reminders ----

// remind emails the people whose turn it is (rs, or everyone whose turn it
// is when rs is empty) again.
func (s *Server) remind(ctx context.Context, d *store.Document, rs []store.Recipient) []emailResult {
	if d.Status != "pending" || d.SelfSign {
		return []emailResult{}
	}
	if len(rs) == 0 {
		all, _ := s.store.ListRecipients(ctx, d.UserID, d.ID)
		for _, r := range all {
			if r.Acts() && (r.Status == "sent" || r.Status == "opened") {
				rs = append(rs, r)
			}
		}
	}
	var due []store.Recipient
	for _, r := range rs {
		if r.Acts() && (r.Status == "sent" || r.Status == "opened") {
			due = append(due, r)
		}
	}
	if len(due) == 0 {
		return []emailResult{}
	}
	res := s.inviteRecipients(ctx, d, due, true)
	for _, r := range due {
		_ = s.store.MarkReminded(ctx, d.UserID, r.ID)
		actor := s.ownerActor(ctx, d.UserID)
		if userFrom(ctx) == nil {
			actor = "Pocket Sign"
		}
		s.audit(ctx, d, r.ID, "reminded", actor, "", "", "to "+actorOf(r.Name, r.Email))
	}
	if res == nil {
		res = []emailResult{}
	}
	return res
}

// ---- signing ----

// signMeta is how and from where someone acted.
type signMeta struct {
	IP, UserAgent, AuthMethod string
	At                        time.Time
}

func (m signMeta) at() string {
	if m.At.IsZero() {
		return store.Now()
	}
	return m.At.UTC().Format(time.RFC3339Nano)
}

// markOpened records the first time someone opened their link.
func (s *Server) markOpened(ctx context.Context, d *store.Document, r *store.Recipient, meta signMeta) {
	s.docMu.Lock()
	fresh, err := s.store.GetRecipient(ctx, d.UserID, r.ID)
	if err != nil || fresh.Status != "sent" || d.Status != "pending" {
		s.docMu.Unlock()
		return
	}
	fresh.Status, fresh.OpenedAt = "opened", meta.at()
	err = s.store.UpdateRecipient(ctx, fresh)
	s.docMu.Unlock()
	if err != nil {
		return
	}
	*r = *fresh
	s.audit(ctx, d, r.ID, "opened", actorOf(r.Name, r.Email), meta.IP, meta.UserAgent, authDetail(meta.AuthMethod))
	dd, rr := *d, *fresh
	s.later(func(ctx context.Context) { s.onOpened(ctx, &dd, &rr) })
}

func authDetail(m string) string {
	switch m {
	case "account":
		return "signed in to their account"
	case "link+code":
		return "from their signing link, with the access code"
	case "link+email":
		return "from their signing link, with the code sent to their email"
	case "link+code+email":
		return "from their signing link, with the access code and the code sent to their email"
	case "direct":
		return "from the template's public link"
	}
	return "from their signing link"
}

// signAs stores what r filled in and marks them done; when that was the
// last person the document is sealed and completed, else (one after
// another) the next people get theirs.
func (s *Server) signAs(ctx context.Context, d *store.Document, r *store.Recipient, values map[int64]string, meta signMeta) error {
	s.docMu.Lock()
	d, r, err := s.reload(ctx, d, r)
	if err != nil {
		s.docMu.Unlock()
		return err
	}
	if err := canAct(d, r); err != nil {
		s.docMu.Unlock()
		return err
	}
	fs, err := s.store.ListFields(ctx, d.UserID, d.ID)
	if err != nil {
		s.docMu.Unlock()
		return err
	}
	clean, err := s.cleanValues(ctx, d, r, fs, values, meta)
	if err != nil {
		s.docMu.Unlock()
		return err
	}
	if r.AuthMethod != "direct" {
		r.AuthMethod = meta.AuthMethod
	}
	r.IP, r.UserAgent = clip(meta.IP, 100), clip(meta.UserAgent, 400)
	at := meta.at()
	if err := s.store.CompleteRecipient(ctx, r, clean, at); err != nil {
		s.docMu.Unlock()
		if errors.Is(err, store.ErrConflict) {
			return conflictErr("this was already done")
		}
		return err
	}
	action := map[string]string{"approver": "approved", "viewer": "viewed"}[r.Role]
	if action == "" {
		action = "signed"
	}
	s.audit(ctx, d, r.ID, action, actorOf(r.Name, r.Email), meta.IP, meta.UserAgent, authDetail(r.AuthMethod))
	completed, invite, err := s.advanceLocked(ctx, d)
	s.docMu.Unlock()
	if err != nil {
		return err
	}
	done, _ := s.store.GetRecipient(ctx, d.UserID, r.ID)
	if done != nil {
		*r = *done
	}
	dd, rr := *d, *r
	s.later(func(ctx context.Context) {
		s.onRecipientDone(ctx, &dd, &rr)
		if len(invite) > 0 {
			s.inviteRecipients(ctx, &dd, invite, false)
		}
		if completed {
			if fresh, err := s.store.GetDocument(ctx, dd.UserID, dd.ID); err == nil {
				s.onCompleted(ctx, fresh)
			}
		}
	})
	return nil
}

func (s *Server) reload(ctx context.Context, d *store.Document, r *store.Recipient) (*store.Document, *store.Recipient, error) {
	fd, err := s.store.GetDocument(ctx, d.UserID, d.ID)
	if err != nil {
		return nil, nil, err
	}
	fr, err := s.store.GetRecipient(ctx, d.UserID, r.ID)
	if err != nil {
		return nil, nil, err
	}
	if fr.DocumentID != fd.ID {
		return nil, nil, store.ErrNotFound
	}
	return fd, fr, nil
}

// canAct says why r cannot sign now (nil = they can).
func canAct(d *store.Document, r *store.Recipient) error {
	if why := whyNot(d, r, nil); why != "" {
		return conflictErr("%s", why)
	}
	return nil
}

// whyNot is the plain reason someone cannot act now ("" = they can).
func whyNot(d *store.Document, r *store.Recipient, rs []store.Recipient) string {
	switch {
	case r.Status == "done":
		switch r.Role {
		case "approver":
			return "You approved this document."
		case "viewer":
			return "You have read this document."
		case "cc":
			return "Everyone has signed. Here is your copy."
		}
		return "You have signed this document."
	case r.Status == "declined":
		return "You declined this document."
	case d.Status == "voided":
		why := "The sender cancelled this document."
		if d.VoidReason != "" {
			why += " " + d.VoidReason
		}
		return why
	case d.Status == "expired":
		return "The last day to sign this document has passed."
	case d.Status == "declined":
		return "Someone declined this document, so it is closed."
	case d.Status == "completed":
		return "Everyone has signed this document."
	case d.Status != "pending":
		return "This document is not out for signing."
	case r.Role == "cc":
		return "You will get the signed PDF when everyone has signed."
	case r.Status == "waiting":
		var first []string
		for _, o := range rs {
			if o.ID != r.ID && o.Acts() && (o.Status == "sent" || o.Status == "opened") {
				first = append(first, firstNonEmpty(o.Name, "someone"))
			}
		}
		if len(first) > 0 {
			return "It is not your turn yet: waiting for " + strings.Join(first, ", ") + " first."
		}
		return "It is not your turn yet."
	}
	return ""
}

// cleanValues checks what r filled in against their own boxes: required
// boxes filled, signatures real PNGs, the date and email as they are.
func (s *Server) cleanValues(ctx context.Context, d *store.Document, r *store.Recipient, fs []store.Field, values map[int64]string, meta signMeta) (map[int64]string, error) {
	out := map[int64]string{}
	for id := range values {
		mine := false
		for _, f := range fs {
			if f.ID == id && f.RecipientID == r.ID {
				mine = true
			}
		}
		if !mine {
			return nil, badReq("box %d is not yours to fill in", id)
		}
	}
	for _, f := range fs {
		if f.RecipientID != r.ID {
			continue
		}
		v, sent := values[f.ID]
		if !sent {
			v = f.Value // filled in before (the owner's own boxes in a self-signed draft)
		}
		v = strings.TrimSpace(v)
		switch f.Kind {
		case "signature", "initials":
			if v != "" {
				png, err := s.cleanSignature(v)
				if err != nil {
					return nil, badReq("the %s could not be read: %v", f.Kind, err)
				}
				v = png
			}
		case "checkbox":
			if v == "1" || v == "true" || v == "on" || v == "yes" {
				v = "1"
			} else {
				v = ""
			}
		case "email":
			v = r.Email
		case "name":
			if v == "" {
				v = r.Name
			}
			v = clip(v, 200)
		case "date":
			if v == "" {
				v = s.signDate(ctx, d.UserID, meta)
			}
			v = clip(v, 40)
		default:
			v = clip(v, 500)
		}
		if f.Required && v == "" && f.Kind != "checkbox" {
			return nil, badReq("please fill in every required box (%s on page %d)", firstNonEmpty(f.Label, kindWord(f.Kind)), f.Page)
		}
		out[f.ID] = v
	}
	return out, nil
}

func kindWord(k string) string {
	switch k {
	case "signature":
		return "your signature"
	case "initials":
		return "your initials"
	case "company":
		return "the company"
	}
	return "the " + k
}

// cleanSignature takes a data:image/…;base64 URL and returns a clean PNG data URL.
func (s *Server) cleanSignature(v string) (string, error) {
	if len(v) > 3<<20 {
		return "", errors.New("the image is too big")
	}
	i := strings.Index(v, ";base64,")
	if !strings.HasPrefix(v, "data:image/") || i < 0 {
		return "", errors.New("not an image")
	}
	raw, err := base64.StdEncoding.DecodeString(v[i+8:])
	if err != nil {
		return "", errors.New("not an image")
	}
	png, err := pdfseal.CleanPNG(raw)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}

// signDate is today in the owner's date format.
func (s *Server) signDate(ctx context.Context, uid int64, meta signMeta) string {
	t := meta.At
	if t.IsZero() {
		t = time.Now()
	}
	st, _ := s.store.GetSettings(ctx, uid)
	switch st.DateFormat {
	case "dmy-slash":
		return t.Format("02/01/2006")
	case "mdy-slash":
		return t.Format("01/02/2006")
	case "ymd":
		return t.Format("2006-01-02")
	case "dmmmy":
		return t.Format("2 Jan 2006")
	case "mmmdy":
		return t.Format("Jan 2, 2006")
	}
	return t.Format("02.01.2006")
}

// advanceLocked moves the document on after someone finished: completed
// (sealed) when everyone acting is done, else the next people in turn get
// their links. Call with docMu held.
func (s *Server) advanceLocked(ctx context.Context, d *store.Document) (bool, []store.Recipient, error) {
	rs, err := s.store.ListRecipients(ctx, d.UserID, d.ID)
	if err != nil {
		return false, nil, err
	}
	all := true
	for _, r := range rs {
		if r.Acts() && r.Status != "done" {
			all = false
		}
	}
	if all {
		now := store.Now()
		d.Status, d.CompletedAt = "completed", now
		if err := s.store.UpdateDocument(ctx, d); err != nil {
			return false, nil, err
		}
		for i := range rs {
			if rs[i].Role == "cc" {
				rs[i].Status, rs[i].DoneAt = "done", now
				_ = s.store.UpdateRecipient(ctx, &rs[i])
			}
		}
		s.audit(ctx, d, 0, "completed", "Pocket Sign", "", "", "everyone has done their part")
		if err := s.sealDocument(ctx, d); err != nil {
			s.log.Error("seal", "document", d.ID, "err", err)
			s.audit(ctx, d, 0, "sealed", "Pocket Sign", "", "", "the signed PDF could not be made: "+err.Error())
		}
		return true, nil, nil
	}
	invite := nextUp(d, rs)
	now := store.Now()
	for i := range invite {
		invite[i].Status, invite[i].SentAt = "sent", now
		if err := s.store.UpdateRecipient(ctx, &invite[i]); err != nil {
			return false, nil, err
		}
	}
	if d.SelfSign {
		invite = nil
	}
	return false, invite, nil
}

// declineAs closes the document because r will not sign.
func (s *Server) declineAs(ctx context.Context, d *store.Document, r *store.Recipient, reason string, meta signMeta) error {
	s.docMu.Lock()
	d, r, err := s.reload(ctx, d, r)
	if err != nil {
		s.docMu.Unlock()
		return err
	}
	if err := canAct(d, r); err != nil {
		s.docMu.Unlock()
		return err
	}
	at := meta.at()
	r.Status, r.DeclinedAt, r.DeclineReason = "declined", at, clip(reason, 1000)
	r.IP, r.UserAgent = clip(meta.IP, 100), clip(meta.UserAgent, 400)
	if r.AuthMethod != "direct" {
		r.AuthMethod = meta.AuthMethod
	}
	if err := s.store.UpdateRecipient(ctx, r); err != nil {
		s.docMu.Unlock()
		return err
	}
	d.Status, d.CompletedAt = "declined", at
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		s.docMu.Unlock()
		return err
	}
	detail := "no reason given"
	if r.DeclineReason != "" {
		detail = "“" + r.DeclineReason + "”"
	}
	s.audit(ctx, d, r.ID, "declined", actorOf(r.Name, r.Email), meta.IP, meta.UserAgent, detail)
	s.docMu.Unlock()
	dd, rr := *d, *r
	s.later(func(ctx context.Context) { s.onDeclined(ctx, &dd, &rr) })
	return nil
}

// voidDocument cancels a pending document; the links stop working.
func (s *Server) voidDocument(ctx context.Context, d *store.Document, reason string) error {
	s.docMu.Lock()
	fresh, err := s.store.GetDocument(ctx, d.UserID, d.ID)
	if err != nil {
		s.docMu.Unlock()
		return err
	}
	if fresh.Status != "pending" {
		s.docMu.Unlock()
		return conflictErr("only a document waiting for signatures can be cancelled")
	}
	*d = *fresh
	d.Status, d.CompletedAt, d.VoidReason = "voided", store.Now(), clip(reason, 1000)
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		s.docMu.Unlock()
		return err
	}
	detail := ""
	if d.VoidReason != "" {
		detail = "“" + d.VoidReason + "”"
	}
	s.audit(ctx, d, 0, "voided", s.ownerActor(ctx, d.UserID), "", "", detail)
	s.docMu.Unlock()
	rs, _ := s.store.ListRecipients(ctx, d.UserID, d.ID)
	var had []store.Recipient
	for _, r := range rs {
		if r.Acts() && (r.Status == "sent" || r.Status == "opened" || r.Status == "done") {
			had = append(had, r)
		}
	}
	if !d.SelfSign {
		s.onVoided(ctx, d, had)
	}
	return nil
}

// expireDocument ends a pending document whose last day passed.
func (s *Server) expireDocument(ctx context.Context, d *store.Document) error {
	s.docMu.Lock()
	fresh, err := s.store.GetDocument(ctx, d.UserID, d.ID)
	if err != nil {
		s.docMu.Unlock()
		return err
	}
	if fresh.Status != "pending" {
		s.docMu.Unlock()
		return nil
	}
	*d = *fresh
	d.Status, d.CompletedAt = "expired", store.Now()
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		s.docMu.Unlock()
		return err
	}
	s.audit(ctx, d, 0, "expired", "Pocket Sign", "", "", "the last day to sign was "+dayOf(d.ExpiresAt))
	s.docMu.Unlock()
	s.onExpired(ctx, d)
	return nil
}

func dayOf(rfc string) string {
	if t, err := time.Parse(time.RFC3339, rfc); err == nil {
		return t.Local().Format("2 January 2006")
	}
	return rfc
}

// sortByPosition keeps people in signing order.
func sortByPosition(rs []store.Recipient) {
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].Position != rs[j].Position {
			return rs[i].Position < rs[j].Position
		}
		return rs[i].ID < rs[j].ID
	})
}
