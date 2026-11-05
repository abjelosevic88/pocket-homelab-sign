package server

import (
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/config"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// sentDoc makes a document for owner uid from a demo PDF with these people
// (signers, each with the PDF's boxes for their party) and sends it.
func (a *be2App) sentDoc(uid int64, pdfKey, title string, people ...demoPerson) (*store.Document, []store.Recipient) {
	a.t.Helper()
	ctx := context.Background()
	p := demoPDFs()[pdfKey]
	d, err := a.s.createDraftFromPDF(ctx, uid, title, p.File, p.PDF, false, "", "", "")
	if err != nil {
		a.t.Fatal(err)
	}
	var rs []store.Recipient
	for i, pp := range people {
		rs = append(rs, store.Recipient{Name: pp.name, Email: pp.email, Role: "signer", Position: i + 1})
	}
	if rs, err = a.st.ReplaceRecipients(ctx, uid, d.ID, rs); err != nil {
		a.t.Fatal(err)
	}
	var fs []store.Field
	for _, an := range p.Anchors {
		if an.Party < len(rs) {
			fs = append(fs, demoField(an, rs[an.Party].ID))
		}
	}
	if _, err := a.st.ReplaceFields(ctx, uid, d.ID, fs); err != nil {
		a.t.Fatal(err)
	}
	if d, _, err = a.s.sendDocument(ctx, uid, d.ID, "Please sign"); err != nil {
		a.t.Fatal(err)
	}
	hookWG.Wait()
	rs, _ = a.st.ListRecipients(ctx, uid, d.ID)
	return d, rs
}

// signAll has every person sign with a scribble.
func (a *be2App) signAll(d *store.Document, rs []store.Recipient) {
	a.t.Helper()
	ctx := context.Background()
	for i := range rs {
		fs, _ := a.st.ListFields(ctx, d.UserID, d.ID)
		vals := map[int64]string{}
		for _, f := range fs {
			if f.RecipientID == rs[i].ID && f.Kind == "signature" {
				vals[f.ID] = demoScribble(testRng(), rs[i].Name, false)
			}
		}
		if err := a.s.signAs(ctx, d, &rs[i], vals, signMeta{IP: "10.0.0.1", UserAgent: "test", AuthMethod: "link", At: time.Now()}); err != nil {
			a.t.Fatal(err)
		}
		hookWG.Wait()
	}
}

func TestCompletedEmailsAndPushes(t *testing.T) {
	a := newBE2App(t, nil)
	ctx := context.Background()
	alice := a.ids["Alice"]
	d, rs := a.sentDoc(alice, "nda", "NDA — Acme", demoPerson{"Ana Kovač", "ana@example.com"}, demoPerson{"Bob", "bob@example.com"})
	if len(a.sent) != 2 || !strings.HasPrefix(a.sent[0].Subject, "Please sign: NDA") || !strings.Contains(a.sent[0].HTML, "/s/") {
		t.Fatalf("invitations %+v", a.sent)
	}
	a.sent = nil
	a.signAll(d, rs)
	d, _ = a.st.GetDocument(ctx, alice, d.ID)
	if d.Status != "completed" || d.SealedFileID == nil {
		t.Fatalf("document %s", d.Status)
	}
	// both people and Alice (copy_me) get the signed PDF attached
	got := map[string]bool{}
	for _, m := range a.sent {
		if strings.HasPrefix(m.Subject, "Signed: NDA") && len(m.Attachments) == 1 && strings.HasSuffix(m.Attachments[0].Name, ".pdf") {
			got[m.To[0]] = true
		}
	}
	if !got["ana@example.com"] || !got["bob@example.com"] || !got["alice@example.com"] {
		t.Fatalf("signed copies %+v", got)
	}
	audit, _ := a.st.ListAudit(ctx, alice, d.ID)
	n := 0
	for _, e := range audit {
		if e.Action == "emailed" {
			n++
		}
	}
	if n < 5 {
		t.Fatalf("emailed lines %d", n)
	}
}

func TestRemindersAndExpiry(t *testing.T) {
	a := newBE2App(t, nil)
	ctx := context.Background()
	alice := a.ids["Alice"]
	d, rs := a.sentDoc(alice, "consent", "Saglasnost", demoPerson{"Selma Begić", "selma@example.com"})
	d.RemindEvery, d.RemindMax = 2, 2
	if err := a.st.UpdateDocument(ctx, d); err != nil {
		t.Fatal(err)
	}
	a.do(a.alice, "PUT", "/api/v1/settings", map[string]any{"email_via": "smtp"}, nil)
	a.sent = nil
	if n := a.s.remindDue(ctx, time.Now()); n != 0 || len(a.sent) != 0 {
		t.Fatalf("reminded too early: %d", n)
	}
	later := time.Now().Add(49 * time.Hour)
	if n := a.s.remindDue(ctx, later); n != 1 || len(a.sent) != 1 || !strings.HasPrefix(a.sent[0].Subject, "Reminder: Saglasnost") {
		t.Fatalf("reminder: %d %+v", n, a.sent)
	}
	if n := a.s.remindDue(ctx, time.Now().Add(time.Hour)); n != 0 {
		t.Fatalf("reminded again an hour after the reminder: %d", n)
	}
	r, _ := a.st.GetRecipient(ctx, alice, rs[0].ID)
	if r.Reminders != 1 {
		t.Fatalf("reminders %d", r.Reminders)
	}
	// email off: no reminders at all
	a.do(a.alice, "PUT", "/api/v1/settings", map[string]any{"email_via": "none"}, nil)
	if n := a.s.remindDue(ctx, later.Add(72*time.Hour)); n != 0 {
		t.Fatalf("reminded with email off: %d", n)
	}
	// the deadline passes
	if n := a.s.expireDue(ctx, time.Now()); n != 0 {
		t.Fatalf("expired early")
	}
	if n := a.s.expireDue(ctx, time.Now().AddDate(0, 0, 40)); n != 1 {
		t.Fatalf("expire: %d", n)
	}
	hookWG.Wait()
	d, _ = a.st.GetDocument(ctx, alice, d.ID)
	if d.Status != "expired" {
		t.Fatalf("status %s", d.Status)
	}
}

func TestExportImportTwiceAddsNothing(t *testing.T) {
	a := newBE2App(t, nil)
	ctx := context.Background()
	alice := a.ids["Alice"]
	d, rs := a.sentDoc(alice, "nda", "NDA — Export", demoPerson{"Ana", "ana@example.com"})
	a.signAll(d, rs)
	a.sentDoc(alice, "rent", "Pending one", demoPerson{"Kenan", "kenan@example.com"})
	_ = a.st.CreateSignature(ctx, &store.SavedSignature{UserID: alice, Kind: "signature", Method: "draw", Data: demoScribble(testRng(), "Alice", false)})

	var exp exportDoc
	if code := a.do(a.alice, "GET", "/api/v1/export.json", nil, &exp); code != 200 || len(exp.Documents) != 2 || exp.Documents[0].File == nil {
		t.Fatalf("export %d %d", code, len(exp.Documents))
	}
	var counts map[string]int
	if code := a.do(a.bob, "POST", "/api/v1/import", exp, &counts); code != 200 || counts["documents"] != 2 || counts["signatures"] != 1 {
		t.Fatalf("import %d %v", code, counts)
	}
	if code := a.do(a.bob, "POST", "/api/v1/import", exp, &counts); code != 200 || counts["documents"] != 0 || counts["signatures"] != 0 {
		t.Fatalf("second import %d %v", code, counts)
	}
	bob := a.ids["Bob"]
	ds, total, _ := a.st.ListDocuments(ctx, bob, store.DocFilter{Limit: 50})
	if total != 2 {
		t.Fatalf("bob has %d", total)
	}
	statuses := map[string]bool{}
	for _, x := range ds {
		statuses[x.Status] = true
		if x.Status == "completed" {
			req, _ := http.NewRequest("GET", a.url+"/api/v1/documents/"+itoa(x.ID)+"/signed.pdf", nil)
			req.Header.Set("Authorization", "Bearer "+a.bob)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != 200 || !strings.HasPrefix(string(b), "%PDF") {
				t.Fatalf("imported signed PDF: %d", res.StatusCode)
			}
		}
	}
	if !statuses["completed"] || !statuses["voided"] {
		t.Fatalf("imported statuses %v (a pending one becomes voided)", statuses)
	}
	// Alice's own data is untouched
	if _, total, _ := a.st.ListDocuments(ctx, alice, store.DocFilter{Limit: 50}); total != 2 {
		t.Fatalf("alice has %d", total)
	}
	// CSV: a header and one row per document
	req, _ := http.NewRequest("GET", a.url+"/api/v1/export.csv", nil)
	req.Header.Set("Authorization", "Bearer "+a.alice)
	res, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if lines := strings.Count(strings.TrimSpace(string(b)), "\n"); lines != 2 || !strings.Contains(string(b), "NDA — Export") {
		t.Fatalf("csv %q", b)
	}
}

func TestDemoSeeds(t *testing.T) {
	a := newBE2App(t, func(c *config.Config) { c.DemoData = true })
	ctx := context.Background()
	alice := a.ids["Alice"]
	counts, _ := a.st.CountByStatus(ctx, alice)
	for _, st := range []string{"draft", "pending", "completed", "declined", "voided", "expired"} {
		if counts[st] == 0 {
			t.Fatalf("no %s demo document: %v", st, counts)
		}
	}
	tpls, n, _ := a.st.ListDocuments(ctx, alice, store.DocFilter{Kind: "template", Limit: 10})
	if n != 2 {
		t.Fatalf("templates %d", n)
	}
	direct := false
	for _, tp := range tpls {
		direct = direct || tp.DirectNonce != ""
	}
	if !direct {
		t.Fatal("no template with a public link")
	}
	var inbox struct {
		Waiting []json.RawMessage `json:"waiting"`
		Done    []json.RawMessage `json:"done"`
	}
	if code := a.do(a.alice, "GET", "/api/v1/inbox", nil, &inbox); code != 200 || len(inbox.Waiting) == 0 || len(inbox.Done) == 0 {
		t.Fatalf("inbox %d %d %d", code, len(inbox.Waiting), len(inbox.Done))
	}
	ds, _, _ := a.st.ListDocuments(ctx, alice, store.DocFilter{Statuses: []string{"completed"}, Limit: 50})
	for _, d := range ds {
		f, err := a.st.GetFile(ctx, alice, *d.SealedFileID)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := a.s.fileBytes(f); err != nil || len(b) < 1000 {
			t.Fatalf("signed PDF of %s missing", d.Title)
		}
		if t0, _ := time.Parse(time.RFC3339Nano, d.CompletedAt); time.Since(t0) < time.Hour && !d.SelfSign {
			// moved back in time like the rest
			if !strings.Contains(d.Title, "dashboard team") {
				t.Fatalf("%s completed just now (%s)", d.Title, d.CompletedAt)
			}
		}
	}
	if sigs, _ := a.st.ListSignatures(ctx, alice); len(sigs) != 2 {
		t.Fatalf("saved signatures %d", len(sigs))
	}
	// seeding twice adds nothing
	before, _ := a.st.CountByStatus(ctx, alice)
	if err := a.s.seedDemo(ctx, alice); err != nil {
		t.Fatal(err)
	}
	after, _ := a.st.CountByStatus(ctx, alice)
	if before["completed"] != after["completed"] || before["draft"] != after["draft"] {
		t.Fatalf("seeded twice %v → %v", before, after)
	}
}

func testRng() *rand.Rand { return rand.New(rand.NewSource(1)) }
