package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// What Pocket Search, Pocket Day and Pocket Hub ask Sign (the capabilities
// value in links.go): one route each, in the shape every Pocket app answers
// in. They read what the Documents list, the To sign list, the overview and
// /day read, as the request's person, and change nothing: nothing here sends,
// reminds, cancels or signs. Addresses open the owner's page of a document
// (/documents/{id}), a template's page (/templates/{id}/edit) or the person's
// own signing page in the app (/inbox/{recipient}), never a public signing link.

func docPath(id int64) string      { return "/documents/" + strconv.FormatInt(id, 10) }
func templatePath(id int64) string { return "/templates/" + strconv.FormatInt(id, 10) + "/edit" }
func inboxPath(rid int64) string   { return "/inbox/" + strconv.FormatInt(rid, 10) }

// countOf says a number with its word: "1 document", "3 documents".
func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// dots joins the parts of a line that are there: "Waiting for Ana · sent 3 Nov".
func dots(parts ...string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// names says who, shortly: "Ana", "Ana and Marko", "Ana, Marko and 2 more".
func names(list []string) string {
	switch len(list) {
	case 0:
		return ""
	case 1:
		return list[0]
	case 2:
		return list[0] + " and " + list[1]
	}
	return fmt.Sprintf("%s, %s and %d more", list[0], list[1], len(list)-2)
}

// people are the ones a document went to, as the list shows them (copies left out).
func people(rs []store.Recipient) []string {
	var out []string
	for _, r := range rs {
		if r.Acts() {
			out = append(out, firstNonEmpty(r.Name, r.Email))
		}
	}
	return out
}

// shortDate is "3 Nov", or "3 Nov 2025" in another year.
func shortDate(stamp string, now time.Time) string {
	t, ok := parseStamp(stamp)
	if !ok {
		return ""
	}
	t = t.In(now.Location())
	if t.Year() == now.Year() {
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 2006")
}

// agoWords is "today", "yesterday", "3 days ago", "2 weeks ago" or "on 3 Nov".
func agoWords(stamp string, now time.Time) string {
	t, ok := parseStamp(stamp)
	if !ok {
		return ""
	}
	t = t.In(now.Location())
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, time.UTC) }
	days := int(day(now).Sub(day(t)).Hours() / 24)
	switch {
	case days <= 0:
		return "today"
	case days == 1:
		return "yesterday"
	case days < 14:
		return strconv.Itoa(days) + " days ago"
	case days < 60:
		return strconv.Itoa(days/7) + " weeks ago"
	}
	return "on " + shortDate(stamp, now)
}

// statusWords says where one of the person's own documents stands, in the
// words of the Documents list: "Waiting for 2 of 3 · sent 3 Nov".
func statusWords(d *store.Document, rs []store.Recipient, now time.Time) string {
	sent := ""
	if d.SentAt != "" && !d.SelfSign {
		sent = "sent " + shortDate(d.SentAt, now)
	}
	switch d.Status {
	case "draft":
		if d.SelfSign {
			return "Not signed yet"
		}
		return "Not sent yet"
	case "pending":
		if d.SelfSign {
			return "To sign by you"
		}
		p := progressOf(rs)
		if next := waitingFor(d, rs); p.Total <= 1 && next != "" {
			return dots("Waiting for "+next, sent)
		}
		return dots(fmt.Sprintf("Waiting for %d of %d", p.Total-p.Done, p.Total), sent)
	case "completed":
		if d.SelfSign {
			return dots("Signed by you", shortDate(d.CompletedAt, now))
		}
		return dots("Signed", sent)
	case "declined":
		return dots("Declined", sent)
	case "voided":
		return dots("Cancelled", sent)
	case "expired":
		return dots("Expired", sent)
	}
	return ""
}

// inboxWords says where a document someone sent the person stands for them:
// "To sign by you · from Alice · sent 3 Nov".
func inboxWords(ir *store.InboxRow, now time.Time) string {
	r, d := &ir.Recipient, &ir.Document
	from := ""
	if sender := firstNonEmpty(ir.SenderName, ir.SenderEmail); sender != "" {
		from = "from " + sender
	}
	sent := ""
	if r.SentAt != "" {
		sent = "sent " + shortDate(r.SentAt, now)
	}
	verb, _ := roleWords(r.Role)
	switch {
	case r.Status == "sent" || r.Status == "opened":
		if d.Status == "pending" {
			return dots("To "+verb+" by you", from, sent)
		}
	case r.Status == "done":
		return dots(titleCase(pastTense(r.Role))+" by you", from, sent)
	case r.Status == "declined":
		return dots("Declined by you", from, sent)
	}
	switch d.Status {
	case "completed":
		return dots("Signed", from, sent)
	case "voided":
		return dots("Cancelled", from, sent)
	case "expired":
		return dots("Expired", from, sent)
	case "declined":
		return dots("Declined", from, sent)
	}
	return dots(from, sent)
}

// ---------- search ----------

// hasWord: a query of only signs (??, *) finds nothing here, though the
// app's own list would match every document with it.
func hasWord(q string) bool {
	return strings.IndexFunc(q, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) >= 0
}

// pocketSearch is the app's own search (GET /search: title, the people a
// document went to, the words in the PDF) over the person's documents and
// templates, plus what others on this box sent them, found by its title or
// who sent it (all the To sign list shows of it). A title that has the words
// comes first, then a person's name or email, then the rest.
func (s *Server) pocketSearch(r *http.Request, q string, limit int) ([]core.SearchItem, error) {
	if !hasWord(q) {
		return nil, nil
	}
	ctx, uid, now := r.Context(), actorID(r.Context()), time.Now()
	needle := strings.ToLower(q)
	has := func(v string) bool { return strings.Contains(strings.ToLower(v), needle) }

	docs, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Q: q, Limit: limit})
	if err != nil {
		return nil, err
	}
	tmpls, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Kind: "template", Q: q, Limit: limit})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(docs)+len(tmpls))
	for _, d := range append(docs[:len(docs):len(docs)], tmpls...) {
		ids = append(ids, d.ID)
	}
	byDoc, err := s.store.RecipientsOf(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	score := func(title string, persons ...string) float64 {
		if has(title) {
			return 3
		}
		for _, p := range persons {
			if has(p) {
				return 2
			}
		}
		return 1
	}

	var out []core.SearchItem
	// what others sent the person: waiting first, then done, as /inbox lists them
	if u := userFrom(ctx); u != nil {
		for _, waiting := range []bool{true, false} {
			n := 100
			if !waiting {
				n = 50
			}
			rows, err := s.store.Inbox(ctx, u.Email, waiting, n)
			if err != nil {
				return nil, err
			}
			for i := range rows {
				ir := &rows[i]
				if ir.Document.UserID == uid {
					continue // the person's own document: it is found below
				}
				if !has(ir.Document.Title) && !has(ir.SenderName) && !has(ir.SenderEmail) {
					continue
				}
				out = append(out, core.SearchItem{ID: strconv.FormatInt(ir.Document.ID, 10), Title: firstNonEmpty(ir.Document.Title, "Untitled"),
					Snippet: inboxWords(ir, now), Kind: "document", Date: firstNonEmpty(ir.Recipient.DoneAt, ir.Recipient.SentAt, ir.Document.SentAt),
					URL: inboxPath(ir.Recipient.ID), Score: score(ir.Document.Title, ir.SenderName, ir.SenderEmail)})
			}
		}
	}
	for i := range docs {
		d := &docs[i]
		rs := byDoc[d.ID]
		var persons []string
		for _, p := range rs {
			persons = append(persons, p.Name, p.Email)
		}
		out = append(out, core.SearchItem{ID: strconv.FormatInt(d.ID, 10), Title: firstNonEmpty(d.Title, "Untitled"), Snippet: statusWords(d, rs, now),
			Kind: "document", Date: firstNonEmpty(d.CompletedAt, d.SentAt, d.UpdatedAt), URL: docPath(d.ID), Score: score(d.Title, persons...)})
	}
	for i := range tmpls {
		t := &tmpls[i]
		var persons []string
		for _, p := range byDoc[t.ID] {
			persons = append(persons, p.Name, p.Email, p.RoleName)
		}
		snippet := "Template"
		if t.Uses > 0 {
			snippet = dots(snippet, "used "+countOf(t.Uses, "time", "times"))
		}
		out = append(out, core.SearchItem{ID: strconv.FormatInt(t.ID, 10), Title: firstNonEmpty(t.Title, "Untitled"), Snippet: snippet,
			Kind: "template", Date: t.UpdatedAt, URL: templatePath(t.ID), Score: score(t.Title, persons...)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ---------- day ----------

// actorParts splits a history line's actor ("Ana <ana@example.com>", an
// email, or a name) into a name to show and an email.
func actorParts(actor string) (name, email string) {
	actor = strings.TrimSpace(actor)
	if i := strings.Index(actor, " <"); i > 0 && strings.HasSuffix(actor, ">") {
		return actor[:i], actor[i+2 : len(actor)-1]
	}
	if strings.Contains(actor, "@") {
		return actor, actor
	}
	return actor, ""
}

// pocketDay says what happened with the person's documents on one day, from
// what /day reads: documents sent (signing one yourself is not sending it),
// each signature, approval, read or refusal from the history, documents
// everyone signed, what the person signed that others sent them, and the
// documents whose last day to sign it is. The day is the caller's time
// zone's when it said one, else the server's. Unlike /day it reads that day
// in full however long ago it was.
func (s *Server) pocketDay(r *http.Request, date string, tz *time.Location) (*core.Day, error) {
	ctx, uid := r.Context(), actorID(r.Context())
	loc := time.Local
	if tz != nil {
		loc = tz
	}
	from, err := time.ParseInLocation("2006-01-02", date, loc)
	if err != nil {
		return nil, nil
	}
	to := from.AddDate(0, 0, 1)
	// stamps are UTC RFC 3339; without a zone letter the bounds sort right
	// against both "…:00Z" and "…:00.123Z"
	fromS, toS := from.UTC().Format("2006-01-02T15:04:05"), to.UTC().Format("2006-01-02T15:04:05")
	clock := func(stamp string) string {
		if t, ok := parseStamp(stamp); ok {
			return t.In(loc).Format("15:04")
		}
		return ""
	}
	me := ""
	if u := userFrom(ctx); u != nil {
		me = strings.ToLower(u.Email)
	}

	docs, err := s.store.DocumentsOnDay(ctx, uid, fromS, toS)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(docs))
	for _, d := range docs {
		ids = append(ids, d.ID)
	}
	byDoc, err := s.store.RecipientsOf(ctx, uid, ids)
	if err != nil {
		return nil, err
	}

	day := &core.Day{Date: date}
	var signedLines, declinedLines []string
	nSent, nCompleted, nDue := 0, 0, 0
	completed := map[int64]bool{}
	for i := range docs {
		d := &docs[i]
		rs := byDoc[d.ID]
		title := firstNonEmpty(d.Title, "Untitled")
		if !d.SelfSign && inRange(d.SentAt, from, to) {
			nSent++
			sub := "Sent for signing"
			if who := names(people(rs)); who != "" {
				sub = "Sent to " + who
			}
			day.Items = append(day.Items, core.DayItem{ID: strconv.FormatInt(d.ID, 10), Time: clock(d.SentAt), Title: title, Sub: sub, Kind: "sent", URL: docPath(d.ID)})
		}
		if d.Status == "completed" && inRange(d.CompletedAt, from, to) {
			nCompleted++
			completed[d.ID] = true
			sub := "Everyone signed"
			if d.SelfSign {
				sub = "Signed by you"
			}
			day.Items = append(day.Items, core.DayItem{ID: strconv.FormatInt(d.ID, 10), Time: clock(d.CompletedAt), Title: title, Sub: sub,
				Kind: "completed", Done: true, URL: docPath(d.ID)})
		}
		if (d.Status == "pending" || d.Status == "expired") && inRange(d.ExpiresAt, from, to) {
			nDue++
			sub := "Last day to sign"
			if d.Status == "expired" {
				sub = "Last day to sign; it ran out before everyone signed"
			} else if next := waitingFor(d, rs); next != "" {
				sub = dots(sub, "waiting for "+next)
			}
			day.Items = append(day.Items, core.DayItem{ID: strconv.FormatInt(d.ID, 10), Title: title, Sub: sub, Kind: "due", URL: docPath(d.ID)})
		}
	}

	// who signed, approved, read or declined the person's documents
	es, err := s.store.RecentAudit(ctx, uid, fromS, toS, []string{"signed", "approved", "viewed", "declined"}, 500)
	if err != nil {
		return nil, err
	}
	for i := len(es) - 1; i >= 0; i-- { // oldest first
		e := es[i]
		if !inRange(e.At, from, to) {
			continue
		}
		name, email := actorParts(e.Actor)
		mine := me != "" && strings.EqualFold(email, me)
		if mine && completed[e.DocumentID] && e.Action != "declined" {
			continue // signing it yourself: "Signed by you" already says it
		}
		who := firstNonEmpty(name, "Someone")
		if mine {
			who = "You"
		}
		verb, kind := e.Action, e.Action
		if e.Action == "viewed" {
			verb, kind = "read", "read"
		}
		title := firstNonEmpty(e.DocumentTitle, "Untitled")
		line := who + " " + verb + " " + title
		if e.Action == "declined" {
			declinedLines = append(declinedLines, line)
		} else {
			signedLines = append(signedLines, line)
		}
		day.Items = append(day.Items, core.DayItem{ID: strconv.FormatInt(e.DocumentID, 10), Time: clock(e.At), Title: title, Sub: who + " " + verb,
			Kind: kind, URL: docPath(e.DocumentID)})
	}

	// what others sent the person: signed by them that day, or their last day to sign
	if me != "" {
		rows, err := s.store.InboxOnDay(ctx, me, fromS, toS)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			ir := &rows[i]
			if ir.Document.UserID == uid {
				continue // their own document: its history above says it
			}
			rec, d := &ir.Recipient, &ir.Document
			title := firstNonEmpty(d.Title, "Untitled")
			fromWho := ""
			if sender := firstNonEmpty(ir.SenderName, ir.SenderEmail); sender != "" {
				fromWho = "from " + sender
			}
			id := strconv.FormatInt(d.ID, 10)
			if rec.Status == "done" && inRange(rec.DoneAt, from, to) {
				verb := pastTense(rec.Role)
				signedLines = append(signedLines, "You "+verb+" "+title)
				day.Items = append(day.Items, core.DayItem{ID: id, Time: clock(rec.DoneAt), Title: title, Sub: dots("You "+verb, fromWho),
					Kind: verb, Done: true, URL: inboxPath(rec.ID)})
			} else if rec.Status != "done" && inRange(d.ExpiresAt, from, to) {
				nDue++
				verb, _ := roleWords(rec.Role)
				day.Items = append(day.Items, core.DayItem{ID: id, Title: title, Sub: dots("Your last day to "+verb, fromWho), Kind: "due", URL: inboxPath(rec.ID)})
			}
		}
	}
	if len(day.Items) == 0 {
		return nil, nil
	}

	var parts []string
	if len(signedLines) <= 2 {
		parts = append(parts, signedLines...)
	} else {
		parts = append(parts, countOf(len(signedLines), "signature", "signatures"))
	}
	if len(declinedLines) <= 2 {
		parts = append(parts, declinedLines...)
	} else {
		parts = append(parts, countOf(len(declinedLines), "document declined", "documents declined"))
	}
	if nCompleted > 0 {
		parts = append(parts, countOf(nCompleted, "document", "documents")+" completed")
	}
	if nSent > 0 {
		parts = append(parts, countOf(nSent, "document", "documents")+" sent for signing")
	}
	if nDue > 0 {
		parts = append(parts, countOf(nDue, "document", "documents")+" due")
	}
	for i := 1; i < len(parts); i++ {
		if strings.HasPrefix(parts[i], "You ") {
			parts[i] = "you " + parts[i][4:]
		}
	}
	day.Summary = strings.Join(parts, "; ")
	return day, nil
}

// ---------- widget ----------

// widgetRows is how many rows a widget shows.
const widgetRows = 8

// pocketWidget is the overview in a few lines: what waits for the person's
// own signature first, then what they sent that still waits on others (the
// longest waiting first), then what ended in the last 30 days. Someone with
// nothing waiting and nothing lately gets nothing to show.
func (s *Server) pocketWidget(r *http.Request) (*core.WidgetData, error) {
	ctx, uid, now := r.Context(), actorID(r.Context()), time.Now()
	counts, err := s.store.CountByStatus(ctx, uid)
	if err != nil {
		return nil, err
	}
	var toSign []store.InboxRow
	if u := userFrom(ctx); u != nil {
		if toSign, err = s.store.Inbox(ctx, u.Email, true, 100); err != nil {
			return nil, err
		}
	}
	// documents to sign yourself are pending too, but wait on nobody else
	selfPending := 0
	for _, ir := range toSign {
		if ir.Document.UserID == uid && ir.Document.SelfSign {
			selfPending++
		}
	}
	nWaiting := max(counts["pending"]-selfPending, 0)
	waiting, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Statuses: []string{"pending"}, Order: "oldest_sent", Limit: widgetRows + selfPending})
	if err != nil {
		return nil, err
	}
	month := now.AddDate(0, 0, -30).UTC().Format(time.RFC3339)
	recent, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Statuses: []string{"completed", "declined", "expired"}, Order: "completed", From: month, Limit: widgetRows})
	if err != nil {
		return nil, err
	}
	if len(toSign) == 0 && nWaiting == 0 && len(recent) == 0 && counts["draft"] == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(waiting))
	for _, d := range waiting {
		ids = append(ids, d.ID)
	}
	byDoc, err := s.store.RecipientsOf(ctx, uid, ids)
	if err != nil {
		return nil, err
	}

	w := &core.WidgetData{URL: "/"}
	var parts []string
	if len(toSign) > 0 {
		parts = append(parts, strconv.Itoa(len(toSign))+" to sign")
		w.URL = "/documents?status=to_sign"
	}
	if nWaiting > 0 {
		parts = append(parts, strconv.Itoa(nWaiting)+" waiting on others")
		if len(toSign) == 0 {
			w.URL = "/documents?status=pending"
		}
	}
	w.Line = strings.Join(parts, ", ")
	w.Metrics = []core.Metric{{Label: "To sign", Value: strconv.Itoa(len(toSign))}, {Label: "Waiting on others", Value: strconv.Itoa(nWaiting)},
		{Label: "Drafts", Value: strconv.Itoa(counts["draft"])}}

	add := func(it core.WidgetItem) {
		if len(w.Items) < widgetRows {
			w.Items = append(w.Items, it)
		}
	}
	for i := range toSign {
		ir := &toSign[i]
		rec, d := &ir.Recipient, &ir.Document
		detail := ""
		switch {
		case d.UserID == uid && d.SelfSign:
			detail = "only you sign"
		default:
			verb, _ := roleWords(rec.Role)
			if verb != "sign" {
				detail = "to " + verb
			}
			from := "from " + firstNonEmpty(ir.SenderName, ir.SenderEmail)
			if d.UserID == uid {
				from = "" // their own document, with others signing too
			}
			detail = dots(detail, from, "sent "+agoWords(rec.SentAt, now))
			if d.ExpiresAt != "" {
				detail = dots(detail, "by "+shortDate(d.ExpiresAt, now))
			}
		}
		add(core.WidgetItem{ID: strconv.FormatInt(d.ID, 10), Title: firstNonEmpty(d.Title, "Untitled"), Detail: detail, URL: inboxPath(rec.ID)})
	}
	for i := range waiting {
		d := &waiting[i]
		if d.SelfSign {
			continue
		}
		detail := "sent " + agoWords(d.SentAt, now)
		if next := waitingFor(d, byDoc[d.ID]); next != "" {
			detail = dots("waiting for "+next, detail)
		}
		add(core.WidgetItem{ID: strconv.FormatInt(d.ID, 10), Title: firstNonEmpty(d.Title, "Untitled"), Detail: detail, URL: docPath(d.ID)})
	}
	for i := range recent {
		d := &recent[i]
		detail := ""
		switch d.Status {
		case "completed":
			detail = "everyone signed"
			if d.SelfSign {
				detail = "signed by you"
			}
		case "declined":
			detail = "declined"
		case "expired":
			detail = "ran out before everyone signed"
		}
		add(core.WidgetItem{ID: strconv.FormatInt(d.ID, 10), Title: firstNonEmpty(d.Title, "Untitled"), Detail: dots(detail, agoWords(d.CompletedAt, now)),
			Done: d.Status == "completed", URL: docPath(d.ID)})
	}
	return w, nil
}
