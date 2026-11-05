package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/mailer"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/pocket"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- email ----
//
// Each person sends their emails one of three ways (Settings → Email):
// through Pocket Mail (a Core link with mail:send, or Direct), so they leave
// from their own mailbox and land in its Sent folder; through their own SMTP
// server; or not at all — then they copy the signing links and share them
// however they like.

// outMail is one email Sign sends for a person.
type outMail struct {
	To          []string
	ToName      string // the name of the first address, when known
	Subject     string
	HTML, Text  string
	Attachments []mailAttachment
}

type mailAttachment struct {
	Name, MIME string
	Data       []byte
}

// errEmailOff: the person chose not to send emails.
var errEmailOff = errors.New("email is off (Settings → Email): copy the link and send it yourself")

// maxAttach is the largest signed PDF sent as an attachment; bigger ones go as a link only.
const maxAttach = 15 << 20

// emailVia is how a person's emails go out: mail | smtp | none.
func (s *Server) emailVia(st store.Settings) string {
	if st.EmailVia != "" {
		return st.EmailVia
	}
	if s.core.Configured() {
		return "mail"
	}
	return "none"
}

// sendMail sends m for person uid the way they chose (Pocket Mail, SMTP).
func (s *Server) sendMail(ctx context.Context, uid int64, m outMail) error {
	if len(m.To) == 0 || strings.TrimSpace(m.To[0]) == "" {
		return errors.New("no email address")
	}
	if s.cfg.DemoData {
		s.log.Debug("demo: email not sent", "to", m.To, "subject", m.Subject)
		return nil
	}
	st, err := s.store.GetSettings(ctx, uid)
	if err != nil {
		return err
	}
	switch s.emailVia(st) {
	case "mail":
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		conn, err := s.clients(ctx, uid).conn(ctx, appMail, scopeMailSend)
		if err != nil {
			return err
		}
		pm := pocket.Mail{From: st.MailFrom, Subject: m.Subject, BodyHTML: m.HTML, BodyText: m.Text}
		for i, to := range m.To {
			a := pocket.MailAddress{Addr: to}
			if i == 0 {
				a.Name = m.ToName
			}
			pm.To = append(pm.To, a)
		}
		for _, a := range m.Attachments {
			pm.Attachments = append(pm.Attachments, pocket.MailAttachment{Filename: a.Name, MIME: a.MIME, Data: base64.StdEncoding.EncodeToString(a.Data)})
		}
		if err := conn.client.SendMail(ctx, pm); err != nil {
			return fmt.Errorf("Pocket Mail: %w", err)
		}
		return nil
	case "smtp":
		msg := mailer.Message{To: m.To, Subject: m.Subject, Body: m.Text, HTML: m.HTML}
		for _, a := range m.Attachments {
			msg.Attachments = append(msg.Attachments, mailer.Attachment{Filename: a.Name, ContentType: a.MIME, Data: a.Data})
		}
		return mailer.Send(s.smtpConfig(ctx, uid, st), msg)
	}
	return errEmailOff
}

// smtpConfig is a person's own SMTP server.
func (s *Server) smtpConfig(ctx context.Context, uid int64, st store.Settings) mailer.Config {
	return mailer.Config{Host: st.SMTPHost, Port: st.SMTPPort, User: st.SMTPUser, Password: st.SMTPPassword,
		From: firstNonEmpty(st.SMTPFrom, st.SMTPUser), FromName: firstNonEmpty(st.SMTPFromName, s.senderOf(ctx, uid)), TLS: st.SMTPTLS}
}

// senderOf is how a person appears in the emails (senderName in signing.go).
func (s *Server) senderOf(ctx context.Context, uid int64) string {
	n, _ := s.senderName(ctx, uid)
	return n
}

// ---- the emails ----

// mailBody is the content of one email; render turns it into HTML + text.
type mailBody struct {
	Heading string
	Lines   []string // paragraphs, plain text
	Quote   string   // the sender's own words
	Code    string
	Button  string
	URL     string
	After   []string // paragraphs after the button
	Footer  string
}

const mailAccent = "#33449a"

func (b mailBody) render() (htmlOut, text string) {
	var h, t strings.Builder
	esc := html.EscapeString
	para := func(s string) string { return strings.ReplaceAll(esc(s), "\n", "<br>") }
	h.WriteString(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"></head>`)
	h.WriteString(`<body style="margin:0;padding:0;background:#f5f6f8;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#1f2433">`)
	h.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f5f6f8;padding:24px 12px"><tr><td align="center">`)
	h.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px;background:#ffffff;border-radius:14px;border:1px solid #e3e6ee;padding:28px">`)
	h.WriteString(`<tr><td style="font-size:20px;line-height:1.3;font-weight:650;padding-bottom:14px">` + esc(b.Heading) + `</td></tr>`)
	t.WriteString(b.Heading + "\n\n")
	for _, l := range b.Lines {
		h.WriteString(`<tr><td style="font-size:15px;line-height:1.55;padding-bottom:12px">` + para(l) + `</td></tr>`)
		t.WriteString(l + "\n\n")
	}
	if strings.TrimSpace(b.Quote) != "" {
		h.WriteString(`<tr><td style="padding-bottom:14px"><div style="border-left:3px solid ` + mailAccent + `;background:#f1f3fa;border-radius:6px;padding:10px 14px;font-size:15px;line-height:1.55">` + para(strings.TrimSpace(b.Quote)) + `</div></td></tr>`)
		for _, l := range strings.Split(strings.TrimSpace(b.Quote), "\n") {
			t.WriteString("> " + l + "\n")
		}
		t.WriteString("\n")
	}
	if b.Code != "" {
		h.WriteString(`<tr><td align="center" style="padding:6px 0 18px"><div style="display:inline-block;font-size:30px;letter-spacing:6px;font-weight:700;font-family:ui-monospace,Menlo,Consolas,monospace;background:#f1f3fa;border-radius:10px;padding:12px 20px;color:` + mailAccent + `">` + esc(b.Code) + `</div></td></tr>`)
		t.WriteString("    " + b.Code + "\n\n")
	}
	if b.Button != "" && b.URL != "" {
		h.WriteString(`<tr><td align="center" style="padding:8px 0 18px"><a href="` + esc(b.URL) + `" style="display:inline-block;background:` + mailAccent + `;color:#ffffff;text-decoration:none;font-weight:600;font-size:16px;padding:12px 26px;border-radius:10px">` + esc(b.Button) + `</a></td></tr>`)
		h.WriteString(`<tr><td style="font-size:12px;line-height:1.5;color:#6b7183;padding-bottom:14px;word-break:break-all">Or open this address: <a href="` + esc(b.URL) + `" style="color:` + mailAccent + `">` + esc(b.URL) + `</a></td></tr>`)
		t.WriteString(b.Button + ": " + b.URL + "\n\n")
	}
	for _, l := range b.After {
		h.WriteString(`<tr><td style="font-size:14px;line-height:1.55;color:#4a5064;padding-bottom:10px">` + para(l) + `</td></tr>`)
		t.WriteString(l + "\n\n")
	}
	if b.Footer != "" {
		h.WriteString(`<tr><td style="font-size:12px;line-height:1.5;color:#8a90a2;border-top:1px solid #eceef3;padding-top:14px">` + para(b.Footer) + `</td></tr>`)
		t.WriteString("—\n" + b.Footer + "\n")
	}
	h.WriteString(`</table></td></tr></table></body></html>`)
	return h.String(), t.String()
}

// whenText is a deadline in words: "5 December 2026".
func whenText(rfc string) string {
	if rfc == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, rfc)
	if err != nil {
		return ""
	}
	return t.Local().Format("2 January 2006")
}

// roleWords is what a person is asked to do.
func roleWords(role string) (verb, button string) {
	switch role {
	case "approver":
		return "approve", "Review and approve"
	case "viewer":
		return "read", "Open the document"
	}
	return "sign", "Review and sign"
}

func footerFor(sender string) string {
	return "Sent with Pocket Sign for " + sender + ". If you were not expecting this, you can ignore the email — nothing happens unless you open the link and sign."
}

// inviteMail is the invitation (or reminder) for one person.
func (s *Server) inviteMail(ctx context.Context, d *store.Document, r *store.Recipient, reminder bool) outMail {
	sender := s.senderOf(ctx, d.UserID)
	verb, button := roleWords(r.Role)
	title := firstNonEmpty(d.Title, "a document")
	b := mailBody{Button: button, URL: s.recipientLink(r), Footer: footerFor(sender)}
	subject := ""
	switch {
	case reminder && r.Role == "signer":
		subject = "Reminder: " + title + " is waiting for your signature"
		b.Heading = title + " is still waiting for your signature"
		b.Lines = []string{sender + " sent you “" + title + "” to sign and is still waiting for it."}
	case reminder:
		subject = "Reminder: " + title + " is waiting for you"
		b.Heading = title + " is still waiting for you"
		b.Lines = []string{sender + " sent you “" + title + "” to " + verb + " and is still waiting for it."}
	default:
		subject = "Please " + verb + ": " + title
		b.Heading = sender + " sent you a document to " + verb
		b.Lines = []string{"“" + title + "” is waiting for you. It takes a minute and works on any phone or computer — no account needed."}
		b.Quote = d.Message
	}
	if when := whenText(d.ExpiresAt); when != "" {
		b.After = append(b.After, "Please do it by "+when+". After that the link stops working.")
	}
	if r.VerifyEmail {
		b.After = append(b.After, "When you open it we will email you a short code to make sure it is you.")
	} else if r.AccessCode != "" {
		b.After = append(b.After, "You will need the code "+sender+" gave you to open it.")
	}
	h, t := b.render()
	return outMail{To: []string{r.Email}, ToName: r.Name, Subject: subject, HTML: h, Text: t}
}

// codeMail carries the code that unlocks a link.
func (s *Server) codeMail(ctx context.Context, d *store.Document, r *store.Recipient, code string) outMail {
	sender := s.senderOf(ctx, d.UserID)
	title := firstNonEmpty(d.Title, "the document")
	shown := code
	if len(code) == 6 {
		shown = code[:3] + " " + code[3:]
	}
	b := mailBody{Heading: "Your code for " + title, Code: shown,
		Lines:  []string{"Type this code on the signing page to open “" + title + "”, sent by " + sender + "."},
		After:  []string{"The code works for 15 minutes. If you did not ask for it, someone may have your link — you can ignore this email."},
		Footer: footerFor(sender)}
	h, t := b.render()
	return outMail{To: []string{r.Email}, ToName: r.Name, Subject: "Your code for " + title, HTML: h, Text: t}
}

// downloadLink is where a person gets the signed PDF from their own link.
func (s *Server) downloadLink(r *store.Recipient) string {
	link := s.recipientLink(r)
	if i := strings.Index(link, "/s/"); i >= 0 {
		return link[:i] + "/api/v1/public/sign/" + link[i+3:] + "/download"
	}
	return link
}

// completedMail goes to one person (r) or the owner (r == nil) with the signed PDF.
func (s *Server) completedMail(ctx context.Context, d *store.Document, r *store.Recipient, pdf []byte, pdfName string) outMail {
	st, _ := s.store.GetSettings(ctx, d.UserID)
	sender := s.senderOf(ctx, d.UserID)
	title := firstNonEmpty(d.Title, "The document")
	attach := st.AttachSigned && len(pdf) > 0 && len(pdf) <= maxAttach
	copyLine := " The signed PDF is attached."
	if !attach {
		copyLine = " Download the signed PDF with the button below."
	}
	b := mailBody{Heading: "Everyone has signed " + title}
	var to, name string
	if r == nil {
		if u, err := s.store.GetUser(ctx, d.UserID); err == nil {
			to, name = u.Email, u.Name
		}
		b.Lines = []string{"“" + title + "” is complete: everybody signed." + copyLine + " It ends with the certificate of who signed when."}
		b.Button, b.URL = "Open in Pocket Sign", s.documentPage(d)
		b.Footer = "Pocket Sign"
	} else {
		to, name = r.Email, r.Name
		if r.Role == "cc" {
			b.Lines = []string{sender + " asked us to send you a copy of “" + title + "”, now that everyone has signed it." + copyLine}
		} else {
			b.Lines = []string{"Thank you. “" + title + "” from " + sender + " is now signed by everyone." + copyLine}
		}
		b.Button, b.URL = "Download the signed PDF", s.downloadLink(r)
		b.Footer = footerFor(sender)
	}
	b.After = []string{"The PDF is sealed: if anyone changes it, PDF readers show the seal as broken."}
	h, t := b.render()
	m := outMail{To: []string{to}, ToName: name, Subject: "Signed: " + firstNonEmpty(d.Title, "your document"), HTML: h, Text: t}
	if attach {
		m.Attachments = []mailAttachment{{Name: pdfName, MIME: "application/pdf", Data: pdf}}
	}
	return m
}

// declinedMail tells the owner someone declined.
func (s *Server) declinedMail(ctx context.Context, d *store.Document, r *store.Recipient) outMail {
	who := firstNonEmpty(r.Name, r.Email)
	title := firstNonEmpty(d.Title, "your document")
	b := mailBody{Heading: who + " declined " + title,
		Lines:  []string{who + " (" + r.Email + ") will not sign “" + title + "”. Nobody else can sign it now."},
		Button: "Open in Pocket Sign", URL: s.documentPage(d),
		After: []string{"You can make a copy, change what is needed and send it again."}, Footer: "Pocket Sign"}
	if strings.TrimSpace(r.DeclineReason) != "" {
		b.Lines = append(b.Lines, "Their reason:")
		b.Quote = r.DeclineReason
	}
	h, t := b.render()
	m := outMail{Subject: who + " declined " + title, HTML: h, Text: t}
	if u, err := s.store.GetUser(ctx, d.UserID); err == nil {
		m.To, m.ToName = []string{u.Email}, u.Name
	}
	return m
}

// cancelledMail tells a person there is nothing to sign any more.
func (s *Server) cancelledMail(ctx context.Context, d *store.Document, r *store.Recipient) outMail {
	sender := s.senderOf(ctx, d.UserID)
	title := firstNonEmpty(d.Title, "the document")
	b := mailBody{Heading: title + " was cancelled",
		Lines: []string{sender + " cancelled “" + title + "”. There is nothing for you to sign any more, and the link no longer works."}, Footer: footerFor(sender)}
	if strings.TrimSpace(d.VoidReason) != "" {
		b.Lines = append(b.Lines, "Their reason:")
		b.Quote = d.VoidReason
	}
	h, t := b.render()
	return outMail{To: []string{r.Email}, ToName: r.Name, Subject: "Cancelled: " + title, HTML: h, Text: t}
}

// ---- sending with history ----

// mailFor sends one email about document d and writes the history line
// (emailed / email_failed) plus the person's last email error. "Email is
// off" is not a failure and leaves no line.
func (s *Server) mailFor(ctx context.Context, d *store.Document, r *store.Recipient, what string, m outMail) error {
	err := s.mailer(ctx, d.UserID, m)
	if errors.Is(err, errEmailOff) {
		return err
	}
	ev := &store.AuditEvent{UserID: d.UserID, DocumentID: d.ID, Actor: "Pocket Sign"}
	to := strings.Join(m.To, ", ")
	if r != nil {
		rid := r.ID
		ev.RecipientID = &rid
	}
	if err != nil {
		ev.Action, ev.Detail = "email_failed", what+" to "+to+": "+err.Error()
		s.log.Warn("email failed", "document", d.ID, "what", what, "err", err)
	} else {
		ev.Action, ev.Detail = "emailed", what+" to "+to
	}
	if aerr := s.store.AddAudit(ctx, ev); aerr != nil {
		s.log.Warn("history line", "document", d.ID, "err", aerr)
	}
	if r != nil {
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		_ = s.store.SetEmailError(ctx, d.UserID, r.ID, msg)
	}
	return err
}

// ---- POST /email/test ----

func (s *Server) handleEmailTest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	st, _ := s.store.GetSettings(ctx, u.ID)
	b := mailBody{Heading: "Email from Pocket Sign works",
		Lines:  []string{"This is a test. Invitations to sign, reminders and the signed PDFs will go out like this one."},
		Button: "Open Pocket Sign", URL: firstNonEmpty(s.cfg.BaseURL, "https://example.com"), Footer: "Pocket Sign"}
	h, t := b.render()
	err := s.mailer(ctx, u.ID, outMail{To: []string{u.Email}, ToName: u.Name, Subject: "Pocket Sign: test email", HTML: h, Text: t})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	how := map[string]string{"mail": " through Pocket Mail", "smtp": " through your mail server"}[s.emailVia(st)]
	if s.cfg.DemoData {
		how = " (demo mode: nothing really leaves the app)"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Sent to " + u.Email + how})
}
