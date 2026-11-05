package pdfseal

import (
	"bytes"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-pdf/fpdf"
)

// Certificate is what the signing certificate pages say.
type Certificate struct {
	AppName      string // "Pocket Sign" (or the box's title)
	Title        string
	DocumentID   string // "PS-000042"
	FileName     string
	OriginalSHA  string
	Pages        int
	Owner        string // "Aleksandar <a@example.com>"
	SentAt       string // RFC 3339
	CompletedAt  string
	Status       string // completed | pending | declined | voided | expired
	VerifyURL    string // where anyone can check the signed PDF
	People       []Person
	History      []Event
	GeneratedFor string // "" = part of the signed PDF; else a note ("Certificate only, made …")
}

// Person is one recipient on the certificate.
type Person struct {
	Name, Email, Role, Status string
	AuthMethod                string // link | link+code | link+email | account
	IP, UserAgent             string
	SentAt, OpenedAt, DoneAt  string
	DeclinedAt, DeclineReason string
	Signature                 []byte // PNG of their signature, if they drew/typed one
}

// Event is one history line.
type Event struct {
	At, Action, Actor, IP, Detail string
}

var imgSeq atomic.Int64

const (
	margin  = 48.0
	pageW   = 595.28
	pageH   = 841.89
	content = pageW - 2*margin
)

// CertificatePDF makes the certificate pages.
func CertificatePDF(c Certificate) ([]byte, error) {
	f := newPDF()
	app := firstNonEmpty(c.AppName, "Pocket Sign")
	f.SetFooterFunc(func() {
		f.SetY(pageH - 30)
		f.SetX(margin)
		f.SetFont(fontName, "", 7.5)
		f.SetTextColor(120, 124, 135)
		left := app + " · signing certificate · " + c.DocumentID
		f.CellFormat(content/2, 10, left, "", 0, "L", false, 0, "")
		f.CellFormat(content/2, 10, fmt.Sprintf("Page %d", f.PageNo()), "", 0, "R", false, 0, "")
	})
	f.AddPage()
	y := margin

	// heading
	f.SetFillColor(46, 58, 135)
	f.Rect(margin, y, 6, 30, "F")
	f.SetTextColor(17, 24, 39)
	f.SetFont(fontName, "", 20)
	f.Text(margin+16, y+15, "Signing certificate")
	f.SetFont(fontName, "", 9)
	f.SetTextColor(90, 96, 110)
	sub := "Added by " + app + " when everyone had signed."
	if c.GeneratedFor != "" {
		sub = c.GeneratedFor
	}
	f.Text(margin+16, y+29, sub)
	y += 50

	// document
	y = section(f, y, "Document")
	rows := [][2]string{
		{"Title", c.Title},
		{"Document ID", c.DocumentID},
		{"File", fmt.Sprintf("%s (%d %s)", firstNonEmpty(c.FileName, "document.pdf"), c.Pages, plural(c.Pages, "page", "pages"))},
		{"Original SHA-256", c.OriginalSHA},
		{"Sent by", c.Owner},
		{"Sent", when(c.SentAt)},
	}
	switch c.Status {
	case "completed":
		rows = append(rows, [2]string{"Completed", when(c.CompletedAt)})
	case "":
	default:
		rows = append(rows, [2]string{"Status", statusWord(c.Status)})
	}
	for _, r := range rows {
		y = kv(f, y, r[0], r[1])
	}
	y += 8

	// people
	y = section(f, y, "People")
	for _, p := range c.People {
		y = person(f, y, p)
	}

	// history
	if len(c.History) > 0 {
		y = ensure(f, y, 60)
		y = section(f, y, "History")
		y = historyHeader(f, y)
		for _, e := range c.History {
			if y > pageH-70 {
				f.AddPage()
				y = historyHeader(f, margin)
			}
			y = historyRow(f, y, e)
		}
	}
	y += 14
	y = ensure(f, y, 50)
	f.SetFont(fontName, "", 8)
	f.SetTextColor(90, 96, 110)
	note := "The signed PDF carries a digital seal: a PDF reader shows whether it was changed after signing."
	if c.VerifyURL != "" {
		note += " To check a copy, open " + c.VerifyURL + " and drop the PDF there — only the exact signed file matches."
	}
	f.SetXY(margin, y)
	f.MultiCell(content, 11, note, "", "L", false)

	if f.Err() {
		return nil, f.Error()
	}
	var b bytes.Buffer
	if err := f.Output(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func ensure(f *fpdf.Fpdf, y, need float64) float64 {
	if y+need > pageH-60 {
		f.AddPage()
		return margin
	}
	return y
}

func section(f *fpdf.Fpdf, y float64, title string) float64 {
	y = ensure(f, y, 40)
	f.SetFont(fontName, "", 11)
	f.SetTextColor(46, 58, 135)
	f.Text(margin, y+10, strings.ToUpper(title))
	f.SetDrawColor(220, 223, 230)
	f.SetLineWidth(0.6)
	f.Line(margin, y+15, pageW-margin, y+15)
	return y + 24
}

func kv(f *fpdf.Fpdf, y float64, k, v string) float64 {
	f.SetFont(fontName, "", 8.5)
	lines := f.SplitText(firstNonEmpty(v, "—"), content-120)
	y = ensure(f, y, float64(len(lines))*11+4)
	f.SetTextColor(90, 96, 110)
	f.Text(margin, y+8, k)
	f.SetTextColor(17, 24, 39)
	for i, l := range lines {
		f.Text(margin+120, y+8+float64(i)*11, l)
	}
	return y + float64(len(lines))*11 + 3
}

func person(f *fpdf.Fpdf, y float64, p Person) float64 {
	y = ensure(f, y, 104)
	top := y
	f.SetDrawColor(220, 223, 230)
	f.SetFillColor(248, 249, 251)
	sigW := 150.0
	textW := content - sigW - 24
	// name line
	f.SetFont(fontName, "", 11)
	f.SetTextColor(17, 24, 39)
	f.Text(margin+10, y+16, p.Name)
	f.SetFont(fontName, "", 8.5)
	f.SetTextColor(90, 96, 110)
	f.Text(margin+10, y+28, p.Email+" · "+roleWord(p.Role)+" · "+personStatus(p))
	yy := y + 40
	line := func(k, v string) {
		if v == "" {
			return
		}
		f.SetTextColor(90, 96, 110)
		f.Text(margin+10, yy, k)
		f.SetTextColor(17, 24, 39)
		txt := v
		for f.GetStringWidth(txt) > textW-80 && len(txt) > 4 {
			txt = txt[:len(txt)-4] + "…"
		}
		f.Text(margin+90, yy, txt)
		yy += 11
	}
	line("Identified by", authWord(p.AuthMethod))
	line("Sent", when(p.SentAt))
	line("Opened", when(p.OpenedAt))
	if p.DoneAt != "" {
		line(doneWord(p.Role), when(p.DoneAt))
	}
	if p.DeclinedAt != "" {
		line("Declined", when(p.DeclinedAt))
		line("Reason", p.DeclineReason)
	}
	line("IP address", p.IP)
	line("Browser", ShortUA(p.UserAgent))
	h := yy - top + 4
	if h < 70 {
		h = 70
	}
	f.Rect(margin, top, content, h, "D")
	// signature
	sx := margin + content - sigW - 10
	f.Rect(sx, top+8, sigW, h-16, "F")
	if len(p.Signature) > 0 {
		if img, err := CleanPNG(p.Signature); err == nil {
			name := fmt.Sprintf("cert-sig-%d", imgSeq.Add(1))
			info := f.RegisterImageOptionsReader(name, fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(img))
			if !f.Err() {
				iw, ih := info.Extent()
				dw, dh := fitInside(iw, ih, sigW-12, h-28)
				f.ImageOptions(name, sx+(sigW-dw)/2, top+8+(h-16-dh)/2, dw, dh, false, fpdf.ImageOptions{}, 0, "")
			}
		}
	} else {
		f.SetFont(fontName, "", 7.5)
		f.SetTextColor(150, 154, 165)
		msg := "no signature"
		if p.Role == "cc" {
			msg = "gets a copy"
		}
		f.Text(sx+(sigW-f.GetStringWidth(msg))/2, top+h/2+2, msg)
	}
	return top + h + 8
}

func historyHeader(f *fpdf.Fpdf, y float64) float64 {
	f.SetFont(fontName, "", 7.5)
	f.SetTextColor(90, 96, 110)
	f.Text(margin, y+8, "When (UTC)")
	f.Text(margin+96, y+8, "What")
	f.Text(margin+196, y+8, "Who")
	f.Text(margin+380, y+8, "IP address")
	f.SetDrawColor(220, 223, 230)
	f.Line(margin, y+12, pageW-margin, y+12)
	return y + 16
}

func historyRow(f *fpdf.Fpdf, y float64, e Event) float64 {
	f.SetFont(fontName, "", 7.5)
	f.SetTextColor(17, 24, 39)
	f.Text(margin, y+8, when(e.At))
	what := actionWord(e.Action)
	f.Text(margin+96, y+8, what)
	who := e.Actor
	for f.GetStringWidth(who) > 178 && len(who) > 4 {
		who = who[:len(who)-4] + "…"
	}
	f.Text(margin+196, y+8, who)
	f.Text(margin+380, y+8, e.IP)
	y += 11
	if e.Detail != "" {
		f.SetTextColor(110, 116, 128)
		for _, l := range f.SplitText(e.Detail, content-196) {
			if y > pageH-60 {
				f.AddPage()
				y = margin
			}
			f.Text(margin+196, y+7, l)
			y += 10
		}
	}
	return y + 2
}

// ---- words ----

func when(s string) string {
	if s == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format("2006-01-02 15:04:05") + " UTC"
		}
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func roleWord(r string) string {
	switch r {
	case "approver":
		return "approves"
	case "viewer":
		return "reads"
	case "cc":
		return "gets a copy"
	}
	return "signs"
}

func doneWord(r string) string {
	switch r {
	case "approver":
		return "Approved"
	case "viewer":
		return "Read"
	case "cc":
		return "Sent a copy"
	}
	return "Signed"
}

func personStatus(p Person) string {
	switch p.Status {
	case "done":
		return strings.ToLower(doneWord(p.Role))
	case "declined":
		return "declined"
	case "opened":
		return "opened, not done"
	case "sent":
		return "not opened yet"
	case "waiting":
		return "not their turn yet"
	}
	return p.Status
}

func authWord(m string) string {
	switch m {
	case "link":
		return "their own signing link"
	case "link+code":
		return "signing link and an access code"
	case "link+email":
		return "signing link and a code sent to their email"
	case "link+code+email":
		return "signing link, an access code and a code sent to their email"
	case "account":
		return "signed in to their account"
	case "direct":
		return "a public template link (name and email as they typed them)"
	}
	return m
}

func statusWord(s string) string {
	switch s {
	case "pending":
		return "waiting for signatures"
	case "voided":
		return "cancelled by the sender"
	}
	return s
}

func actionWord(a string) string {
	switch a {
	case "created":
		return "Created"
	case "sent":
		return "Sent for signing"
	case "emailed":
		return "Email sent"
	case "email_failed":
		return "Email failed"
	case "opened":
		return "Opened"
	case "code_ok":
		return "Code accepted"
	case "code_failed":
		return "Wrong code"
	case "signed":
		return "Signed"
	case "approved":
		return "Approved"
	case "viewed":
		return "Read"
	case "declined":
		return "Declined"
	case "completed":
		return "Completed"
	case "sealed":
		return "Sealed"
	case "reminded":
		return "Reminder sent"
	case "voided":
		return "Cancelled"
	case "expired":
		return "Expired"
	case "link_reset":
		return "New link made"
	case "email_changed":
		return "Email changed"
	case "downloaded":
		return "Downloaded"
	case "filed":
		return "Saved elsewhere"
	}
	return a
}

// ShortUA turns a User-Agent into "Chrome on Android".
func ShortUA(ua string) string {
	if ua == "" {
		return ""
	}
	l := strings.ToLower(ua)
	browser := ""
	switch {
	case strings.Contains(l, "edg/"):
		browser = "Edge"
	case strings.Contains(l, "opr/") || strings.Contains(l, "opera"):
		browser = "Opera"
	case strings.Contains(l, "firefox/") || strings.Contains(l, "fxios"):
		browser = "Firefox"
	case strings.Contains(l, "crios") || (strings.Contains(l, "chrome/") && !strings.Contains(l, "chromium")):
		browser = "Chrome"
	case strings.Contains(l, "safari/"):
		browser = "Safari"
	case strings.Contains(l, "curl/"):
		browser = "curl"
	case strings.Contains(l, "go-http-client"):
		browser = "a program"
	}
	os := ""
	switch {
	case strings.Contains(l, "iphone"):
		os = "iPhone"
	case strings.Contains(l, "ipad"):
		os = "iPad"
	case strings.Contains(l, "android"):
		os = "Android"
	case strings.Contains(l, "mac os x") || strings.Contains(l, "macintosh"):
		os = "Mac"
	case strings.Contains(l, "windows"):
		os = "Windows"
	case strings.Contains(l, "cros"):
		os = "ChromeOS"
	case strings.Contains(l, "linux"):
		os = "Linux"
	}
	switch {
	case browser != "" && os != "":
		return browser + " on " + os
	case browser != "":
		return browser
	case os != "":
		return os
	}
	if len(ua) > 60 {
		return ua[:60] + "…"
	}
	return ua
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
