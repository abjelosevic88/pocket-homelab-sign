package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/notify"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// The side effects of a document changing state. The signing flow
// (documents_api.go, public.go) calls these after it has committed the
// change and written its own history lines; they email people, push to the
// owner, publish on the Core bus, add/tick Pocket Tasks and file the signed
// PDF. They never fail the request: problems are logged and land in the
// history ("email_failed", …).

// emailResult is what happened to one person's email.
type emailResult struct {
	RecipientID int64  `json:"recipient_id"`
	Sent        bool   `json:"sent"`
	Error       string `json:"error"`
}

// detached keeps the side effects going when the request that caused them
// ends (a signer closing the tab), bounded so nothing hangs forever.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
}

// ownerOf is the document's owner (nil if gone).
func (s *Server) ownerOf(ctx context.Context, d *store.Document) *store.User {
	u, err := s.store.GetUser(ctx, d.UserID)
	if err != nil {
		return nil
	}
	return u
}

// accountFor is the account here with this email, if any.
func (s *Server) accountFor(ctx context.Context, email string) *store.User {
	if strings.TrimSpace(email) == "" {
		return nil
	}
	u, err := s.store.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return nil
	}
	return u
}

// inviteRecipients: it is now these people's turn (sent, or reminded when
// reminder is true): email each their link, a "Sign …" task for people with
// an account here, sign.sent / sign.waiting.
func (s *Server) inviteRecipients(ctx context.Context, d *store.Document, rs []store.Recipient, reminder bool) []emailResult {
	ctx, cancel := detached(ctx)
	defer cancel()
	out := make([]emailResult, 0, len(rs))
	if d.SelfSign {
		for _, r := range rs {
			out = append(out, emailResult{RecipientID: r.ID, Error: "you sign it yourself here"})
		}
		return out
	}
	owner := s.ownerOf(ctx, d)
	what := "Invitation"
	if reminder {
		what = "Reminder"
	}
	var names []map[string]any
	for i := range rs {
		r := rs[i]
		res := emailResult{RecipientID: r.ID}
		acct := s.accountFor(ctx, r.Email)
		switch {
		case owner != nil && strings.EqualFold(owner.Email, r.Email):
			res.Error = "you sign it in Pocket Sign → To sign"
		default:
			if err := s.mailFor(ctx, d, &r, what, s.inviteMail(ctx, d, &r, reminder)); err != nil {
				res.Error = err.Error()
			} else {
				res.Sent = true
			}
		}
		out = append(out, res)
		if acct != nil && !reminder {
			s.recipientTask(ctx, d, &r, acct)
			verb, _ := roleWords(r.Role)
			s.publish(ctx, acct.ID, "sign.waiting", fmt.Sprintf("document:%d:recipient:%d", d.ID, r.ID), map[string]any{
				"document_id": d.ID, "recipient_id": r.ID, "title": d.Title, "role": r.Role, "action": verb,
				"sender_name": s.senderOf(ctx, d.UserID), "sender_email": emailOf(owner),
				"expires_at": d.ExpiresAt, "url": s.inboxPage(&r)})
		}
		names = append(names, map[string]any{"recipient_id": r.ID, "name": r.Name, "email": r.Email, "role": r.Role, "emailed": res.Sent})
	}
	if !reminder && len(rs) > 0 {
		s.publish(ctx, d.UserID, "sign.sent", fmt.Sprintf("document:%d", d.ID), map[string]any{
			"document_id": d.ID, "title": d.Title, "recipients": names, "expires_at": d.ExpiresAt, "url": s.documentPage(d)})
		s.followupTask(ctx, d)
	}
	return out
}

func emailOf(u *store.User) string {
	if u == nil {
		return ""
	}
	return u.Email
}

func (s *Server) settingsOf(ctx context.Context, uid int64) store.Settings {
	st, _ := s.store.GetSettings(ctx, uid)
	return st
}

// push sends a notification to a person when they want this kind.
func (s *Server) push(ctx context.Context, uid int64, want bool, title, body, link, priority string) {
	if !want || s.cfg.DemoData {
		return
	}
	st := s.settingsOf(ctx, uid)
	n := notify.New(st.NotifyURL, st.NotifyFormat)
	if !n.Configured() {
		return
	}
	if err := n.Send(ctx, notify.Message{Title: title, Body: body, Link: link, Priority: priority, Tags: []string{"pen"}}); err != nil {
		s.log.Warn("notification failed", "user", uid, "err", err)
	}
}

// progress counts the people who have to act and those who did.
func (s *Server) progress(ctx context.Context, d *store.Document) (done, total int, rs []store.Recipient) {
	rs, _ = s.store.ListRecipients(ctx, d.UserID, d.ID)
	for _, r := range rs {
		if !r.Acts() {
			continue
		}
		total++
		if r.Status == "done" {
			done++
		}
	}
	return done, total, rs
}

func pastTense(role string) string {
	switch role {
	case "approver":
		return "approved"
	case "viewer":
		return "read"
	}
	return "signed"
}

// onOpened: someone opened their link for the first time.
func (s *Server) onOpened(ctx context.Context, d *store.Document, r *store.Recipient) {
	ctx, cancel := detached(ctx)
	defer cancel()
	who := firstNonEmpty(r.Name, r.Email)
	if !d.SelfSign {
		s.push(ctx, d.UserID, s.settingsOf(ctx, d.UserID).NotifyOpened, "Opened: "+d.Title, who+" opened “"+d.Title+"”.", s.documentPage(d), "info")
	}
	s.publish(ctx, d.UserID, "sign.opened", fmt.Sprintf("document:%d:recipient:%d", d.ID, r.ID), map[string]any{
		"document_id": d.ID, "recipient_id": r.ID, "title": d.Title, "name": r.Name, "email": r.Email, "url": s.documentPage(d)})
}

// onRecipientDone: someone signed / approved / read it (the document may
// still wait for others).
func (s *Server) onRecipientDone(ctx context.Context, d *store.Document, r *store.Recipient) {
	ctx, cancel := detached(ctx)
	defer cancel()
	done, total, _ := s.progress(ctx, d)
	who := firstNonEmpty(r.Name, r.Email)
	if !d.SelfSign && done < total {
		s.push(ctx, d.UserID, s.settingsOf(ctx, d.UserID).NotifySigned, who+" "+pastTense(r.Role)+" "+d.Title,
			fmt.Sprintf("%s %s “%s”. %d of %d done.", who, pastTense(r.Role), d.Title, done, total), s.documentPage(d), "success")
	}
	s.publish(ctx, d.UserID, "sign.signed", fmt.Sprintf("document:%d:recipient:%d", d.ID, r.ID), map[string]any{
		"document_id": d.ID, "recipient_id": r.ID, "title": d.Title, "name": r.Name, "email": r.Email, "role": r.Role,
		"done": done, "total": total, "url": s.documentPage(d)})
	s.tickTask(ctx, r)
}

// onCompleted: everyone is done and the signed PDF exists (d.SealedFileID).
func (s *Server) onCompleted(ctx context.Context, d *store.Document) {
	ctx, cancel := detached(ctx)
	defer cancel()
	if fresh, err := s.store.GetDocument(ctx, d.UserID, d.ID); err == nil {
		d = fresh
	}
	st := s.settingsOf(ctx, d.UserID)
	owner := s.ownerOf(ctx, d)
	var pdf []byte
	name := safePDFName(d.Title) + " - signed.pdf"
	sha := ""
	if d.SealedFileID != nil {
		if f, err := s.store.GetFile(ctx, d.UserID, *d.SealedFileID); err == nil {
			sha = f.SHA256
			name = firstNonEmpty(f.Name, name)
			if b, err := s.fileBytes(f); err == nil {
				pdf = b
			} else {
				s.log.Warn("signed PDF unreadable", "document", d.ID, "err", err)
			}
		}
	}
	_, _, rs := s.progress(ctx, d)
	if !d.SelfSign {
		for i := range rs {
			r := rs[i]
			if r.Email == "" || (owner != nil && strings.EqualFold(owner.Email, r.Email)) {
				continue
			}
			_ = s.mailFor(ctx, d, &r, "Signed copy", s.completedMail(ctx, d, &r, pdf, name))
		}
		if st.CopyMe && owner != nil {
			_ = s.mailFor(ctx, d, nil, "Signed copy", s.completedMail(ctx, d, nil, pdf, name))
		}
		s.push(ctx, d.UserID, st.NotifyCompleted, "Signed: "+d.Title, "Everyone signed “"+d.Title+"”. The signed PDF is ready.", s.documentPage(d), "success")
	}
	var signers []map[string]any
	for _, r := range rs {
		if r.Acts() {
			signers = append(signers, map[string]any{"name": r.Name, "email": r.Email, "role": r.Role, "done_at": r.DoneAt})
		}
	}
	s.publish(ctx, d.UserID, "sign.completed", fmt.Sprintf("document:%d", d.ID), map[string]any{
		"document_id": d.ID, "title": d.Title, "signers": signers, "completed_at": d.CompletedAt, "sha256": sha,
		"self_sign": d.SelfSign, "source": d.Source, "source_ref": d.SourceRef, "url": s.documentPage(d)})
	for i := range rs {
		s.tickTask(ctx, &rs[i])
	}
	s.closeFollowup(ctx, d)
	if len(pdf) > 0 {
		if st.DocumentsAuto {
			if _, err := s.fileSigned(ctx, d, "documents", "", pdf, name); err != nil && !isNotConnected(err) {
				s.log.Warn("filing in Pocket Documents failed", "document", d.ID, "err", err)
			}
		}
		if st.FilesAuto {
			if _, err := s.fileSigned(ctx, d, "files", "", pdf, name); err != nil && !isNotConnected(err) {
				s.log.Warn("saving in Pocket Files failed", "document", d.ID, "err", err)
			}
		}
	}
}

// onDeclined: r declined; the document is over.
func (s *Server) onDeclined(ctx context.Context, d *store.Document, r *store.Recipient) {
	ctx, cancel := detached(ctx)
	defer cancel()
	who := firstNonEmpty(r.Name, r.Email)
	owner := s.ownerOf(ctx, d)
	if owner != nil && !strings.EqualFold(owner.Email, r.Email) {
		_ = s.mailFor(ctx, d, r, "Declined", s.declinedMail(ctx, d, r))
	}
	body := who + " declined “" + d.Title + "”."
	if strings.TrimSpace(r.DeclineReason) != "" {
		body += " Reason: " + strings.TrimSpace(r.DeclineReason)
	}
	s.push(ctx, d.UserID, s.settingsOf(ctx, d.UserID).NotifyDeclined, "Declined: "+d.Title, body, s.documentPage(d), "warning")
	s.publish(ctx, d.UserID, "sign.declined", fmt.Sprintf("document:%d", d.ID), map[string]any{
		"document_id": d.ID, "recipient_id": r.ID, "title": d.Title, "name": r.Name, "email": r.Email, "reason": r.DeclineReason, "url": s.documentPage(d)})
	s.closeAllTasks(ctx, d)
}

// onVoided: the owner cancelled it; rs are the people who had a link.
func (s *Server) onVoided(ctx context.Context, d *store.Document, rs []store.Recipient) {
	ctx, cancel := detached(ctx)
	defer cancel()
	owner := s.ownerOf(ctx, d)
	if !d.SelfSign {
		for i := range rs {
			r := rs[i]
			if r.Email == "" || r.Status == "done" || (owner != nil && strings.EqualFold(owner.Email, r.Email)) {
				continue
			}
			_ = s.mailFor(ctx, d, &r, "Cancellation", s.cancelledMail(ctx, d, &r))
		}
	}
	s.publish(ctx, d.UserID, "sign.voided", fmt.Sprintf("document:%d", d.ID), map[string]any{
		"document_id": d.ID, "title": d.Title, "reason": d.VoidReason, "url": s.documentPage(d)})
	s.closeAllTasks(ctx, d)
}

// onExpired: the deadline passed before everyone signed.
func (s *Server) onExpired(ctx context.Context, d *store.Document) {
	ctx, cancel := detached(ctx)
	defer cancel()
	done, total, _ := s.progress(ctx, d)
	s.push(ctx, d.UserID, s.settingsOf(ctx, d.UserID).NotifyExpired, "Expired: "+d.Title,
		fmt.Sprintf("“%s” expired before everyone signed (%d of %d done). You can send it again.", d.Title, done, total), s.documentPage(d), "warning")
	s.publish(ctx, d.UserID, "sign.expired", fmt.Sprintf("document:%d", d.ID), map[string]any{
		"document_id": d.ID, "title": d.Title, "done": done, "total": total, "url": s.documentPage(d)})
	s.closeAllTasks(ctx, d)
}

// sendEmailCode emails r the code that unlocks their link.
func (s *Server) sendEmailCode(ctx context.Context, d *store.Document, r *store.Recipient, code string) error {
	ctx, cancel := detached(ctx)
	defer cancel()
	err := s.mailFor(ctx, d, r, "Code", s.codeMail(ctx, d, r, code))
	if errors.Is(err, errEmailOff) {
		return errors.New("the sender does not send emails from Pocket Sign, so no code can be sent — ask them for help")
	}
	if err != nil {
		return errors.New("the code could not be emailed; please try again in a minute")
	}
	return nil
}

// ---- Pocket Tasks ----

// recipientTask adds "Sign …" to the Pocket Tasks of a person with an
// account here, through THEIR OWN connection, when they want that.
func (s *Server) recipientTask(ctx context.Context, d *store.Document, r *store.Recipient, acct *store.User) {
	if r.TaskID != nil || acct == nil {
		return
	}
	st := s.settingsOf(ctx, acct.ID)
	if !st.TasksInbox {
		return
	}
	conn, err := optional(s.clients(ctx, acct.ID).conn(ctx, appTasks, scopeTasksWrite))
	if err != nil || conn == nil {
		if err != nil {
			s.log.Debug("tasks: no task for the recipient", "recipient", r.ID, "err", err)
		}
		return
	}
	verb, _ := roleWords(r.Role)
	sender := s.senderOf(ctx, d.UserID)
	title := strings.ToUpper(verb[:1]) + verb[1:] + ": " + d.Title
	notes := "From " + sender + " in Pocket Sign."
	if strings.TrimSpace(d.Message) != "" {
		notes += "\n\n" + strings.TrimSpace(d.Message)
	}
	t, err := conn.client.CreateTask(ctx, title, notes, localDate(d.ExpiresAt), s.inboxPage(r))
	if err != nil {
		s.log.Warn("tasks: adding the recipient's task failed", "recipient", r.ID, "err", err)
		return
	}
	id := t.ID
	r.TaskID = &id
	_ = s.store.SetRecipientTask(ctx, d.UserID, r.ID, &id)
}

// tickTask ticks a recipient's "Sign …" task (through their own connection).
func (s *Server) tickTask(ctx context.Context, r *store.Recipient) {
	if r.TaskID == nil {
		return
	}
	acct := s.accountFor(ctx, r.Email)
	if acct == nil {
		return
	}
	conn, err := optional(s.clients(ctx, acct.ID).conn(ctx, appTasks, scopeTasksWrite))
	if err != nil || conn == nil {
		return
	}
	if err := conn.client.CompleteTask(ctx, *r.TaskID); err != nil {
		s.log.Debug("tasks: ticking failed", "recipient", r.ID, "err", err)
		return
	}
	_ = s.store.SetRecipientTask(ctx, r.UserID, r.ID, nil)
}

// followupTask is the owner's "Follow up" task for what they sent, when they want one.
func (s *Server) followupTask(ctx context.Context, d *store.Document) {
	if d.TaskID != nil || d.SelfSign || d.Kind == "template" {
		return
	}
	st := s.settingsOf(ctx, d.UserID)
	if !st.TasksFollowup {
		return
	}
	conn, err := optional(s.clients(ctx, d.UserID).conn(ctx, appTasks, scopeTasksWrite))
	if err != nil || conn == nil {
		return
	}
	due := localDate(d.ExpiresAt)
	if due == "" {
		due = time.Now().AddDate(0, 0, 7).Format("2006-01-02")
	}
	t, err := conn.client.CreateTask(ctx, "Follow up: "+d.Title, "Waiting for signatures in Pocket Sign.", due, s.documentPage(d))
	if err != nil {
		s.log.Warn("tasks: follow-up task failed", "document", d.ID, "err", err)
		return
	}
	id := t.ID
	d.TaskID = &id
	_ = s.store.SetDocumentTask(ctx, d.UserID, d.ID, &id)
}

func (s *Server) closeFollowup(ctx context.Context, d *store.Document) {
	if d.TaskID == nil {
		return
	}
	conn, err := optional(s.clients(ctx, d.UserID).conn(ctx, appTasks, scopeTasksWrite))
	if err != nil || conn == nil {
		return
	}
	if err := conn.client.CompleteTask(ctx, *d.TaskID); err == nil {
		_ = s.store.SetDocumentTask(ctx, d.UserID, d.ID, nil)
	}
}

// closeAllTasks: the document is over, nobody has to do anything.
func (s *Server) closeAllTasks(ctx context.Context, d *store.Document) {
	rs, _ := s.store.ListRecipients(ctx, d.UserID, d.ID)
	for i := range rs {
		s.tickTask(ctx, &rs[i])
	}
	s.closeFollowup(ctx, d)
}

// localDate is the day of an RFC 3339 time here ("" when there is none).
func localDate(rfc string) string {
	if rfc == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, rfc)
	if err != nil {
		return ""
	}
	return t.Local().Format("2006-01-02")
}

// ---- filing the signed PDF ----

// filed is documents.filed.
type filed struct {
	Documents *filedDoc  `json:"documents"`
	Files     *filedFile `json:"files"`
}

type filedDoc struct {
	ID  int64  `json:"id"`
	URL string `json:"url"`
}

type filedFile struct {
	Path string `json:"path"`
	URL  string `json:"url"`
}

func parseFiled(raw string) filed {
	var f filed
	_ = json.Unmarshal([]byte(raw), &f)
	return f
}

var unsafeName = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]+`)

// safePDFName is a title usable as a file name.
func safePDFName(title string) string {
	n := strings.TrimSpace(unsafeName.ReplaceAllString(title, " "))
	n = strings.Join(strings.Fields(n), " ")
	if len([]rune(n)) > 100 {
		n = string([]rune(n)[:100])
	}
	if n == "" {
		n = "Document"
	}
	return n
}

// fileSigned saves the signed PDF in Pocket Documents ("documents") or
// Pocket Files ("files", into folder dir or the person's default folder),
// records where, and writes a history line. Returns a page to open it.
func (s *Server) fileSigned(ctx context.Context, d *store.Document, to, dir string, pdf []byte, name string) (string, error) {
	st := s.settingsOf(ctx, d.UserID)
	cl := s.clients(ctx, d.UserID)
	f := parseFiled(d.Filed)
	if fresh, err := s.store.GetDocument(ctx, d.UserID, d.ID); err == nil {
		f = parseFiled(fresh.Filed)
	}
	var where, url string
	switch to {
	case "documents":
		conn, err := cl.conn(ctx, appDocuments, scopeDocumentsRead, scopeDocumentsWrite)
		if err != nil {
			return "", err
		}
		tags, err := conn.client.EnsureTags(ctx, store.SplitTags(st.DocumentsTags))
		if err != nil {
			s.log.Debug("documents: tags", "err", err)
		}
		created := localDate(firstNonEmpty(d.CompletedAt, store.Now()))
		id, err := conn.client.UploadDocument(ctx, name, d.Title, created, fmt.Sprintf("sign:%d", d.ID), tags, pdf)
		if err != nil {
			return "", fmt.Errorf("Pocket Documents: %w", err)
		}
		url = strings.TrimRight(conn.public, "/") + fmt.Sprintf("/documents/%d", id)
		f.Documents = &filedDoc{ID: id, URL: url}
		where = "Pocket Documents"
	case "files":
		conn, err := cl.conn(ctx, appFiles, scopeFilesWrite)
		if err != nil {
			return "", err
		}
		folder := strings.Trim(firstNonEmpty(strings.TrimSpace(dir), st.FilesFolder), "/ ")
		target := name
		if folder != "" {
			target = folder + "/" + name
		}
		e, err := conn.client.UploadFile(ctx, "", "/", target, pdf)
		if err != nil {
			return "", fmt.Errorf("Pocket Files: %w", err)
		}
		p := firstNonEmpty(e.Path, "/"+target)
		url = strings.TrimRight(conn.public, "/") + "/f/home" + strings.TrimRight(path.Dir(p), "/")
		f.Files = &filedFile{Path: p, URL: url}
		where = "Pocket Files: " + p
	default:
		return "", errors.New("save it in documents or files")
	}
	b, _ := json.Marshal(f)
	if err := s.store.SetFiled(ctx, d.UserID, d.ID, string(b)); err != nil {
		return url, err
	}
	_ = s.store.AddAudit(ctx, &store.AuditEvent{UserID: d.UserID, DocumentID: d.ID, Action: "filed", Actor: "Pocket Sign", Detail: "Saved in " + where})
	return url, nil
}
