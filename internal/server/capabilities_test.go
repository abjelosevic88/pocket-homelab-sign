package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// newCapApp is a be1App joined to a fake Pocket Core that vouches for link
// tokens pcx_<alice|bob>_<search|day|widget|capture|read|write> from Pocket
// Hub and remembers the manifest Sign registers with.
func newCapApp(t *testing.T) (*be1App, *fakeLinkCore) {
	t.Helper()
	fc := &fakeLinkCore{}
	scopes := map[string]string{"search": core.ScopeSearch, "day": core.ScopeDay, "widget": core.ScopeWidget, "capture": core.ScopeCapture,
		"read": "signing:read", "write": "signing:write"}
	coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/apps/register":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			fc.mu.Lock()
			fc.manifest = m
			fc.mu.Unlock()
			_, _ = w.Write([]byte(`{"app":{},"token":"pca_sign"}`))
		case "/api/v1/auth/introspect":
			var in struct{ Token string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			parts := strings.Split(in.Token, "_")
			if len(parts) != 3 || parts[0] != "pcx" || scopes[parts[2]] == "" {
				_, _ = w.Write([]byte(`{"active":false}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"active": true, "kind": "delegated", "audience": "sign", "scope": scopes[parts[2]],
				"user": map[string]any{"id": len(parts[1]), "sub": parts[1] + "@example.com", "email": parts[1] + "@example.com", "name": titleCase(parts[1])},
				"app":  map[string]any{"id": 9, "slug": "hub", "name": "Pocket Hub"}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(coreSrv.Close)

	cfg := testConfig(t.TempDir())
	cfg.BaseURL, cfg.CoreURL, cfg.CoreRegistrationKey, cfg.CoreAppURL = "http://sign.test", coreSrv.URL, "pcreg_x", "http://sign"
	cfg.MaxBodyBytes, cfg.MaxUploadBytes = 64<<20, 40<<20
	st := openTestStore(t, cfg)
	a := &be1App{t: t, st: st, ids: map[string]int64{}}
	ctx := context.Background()
	for _, u := range []*store.User{{Email: "alice@example.com", Name: "Alice", Role: "admin"}, {Email: "bob@example.com", Name: "Bob", Role: "member"}} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		tok, _, _ := st.CreateAPIToken(ctx, u.ID, "t")
		a.ids[u.Name] = u.ID
		if u.Name == "Alice" {
			a.alice = tok
		} else {
			a.bob = tok
		}
	}
	a.s = New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	a.s.mailer = func(_ context.Context, _ int64, m outMail) error {
		a.mu.Lock()
		a.mails = append(a.mails, m)
		a.mu.Unlock()
		return nil
	}
	bctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	if err := a.s.Bootstrap(bctx); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(a.s.Router())
	t.Cleanup(ts.Close)
	t.Cleanup(hookWG.Wait)
	a.url = ts.URL
	return a, fc
}

// sendAs makes a one-page document of the person uid with these signers (a
// signature box each) and sends it.
func (a *be1App) sendAs(uid int64, title string, people ...demoPerson) (*store.Document, []store.Recipient) {
	a.t.Helper()
	ctx := context.Background()
	d, err := a.s.createDraftFromPDF(ctx, uid, title, "x.pdf", be1PDF(a.t, 1), false, "", "", "")
	if err != nil {
		a.t.Fatal(err)
	}
	var rs []store.Recipient
	for i, p := range people {
		rs = append(rs, store.Recipient{Name: p.name, Email: p.email, Role: "signer", Position: i + 1})
	}
	if rs, err = a.st.ReplaceRecipients(ctx, uid, d.ID, rs); err != nil {
		a.t.Fatal(err)
	}
	var fs []store.Field
	for i, r := range rs {
		fs = append(fs, store.Field{RecipientID: r.ID, Kind: "signature", Page: 1, X: 0.1, Y: 0.5 + 0.1*float64(i), W: 0.3, H: 0.06, Required: true})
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

// signOne has one person sign their boxes.
func (a *be1App) signOne(d *store.Document, r store.Recipient, how string) {
	a.t.Helper()
	ctx := context.Background()
	d, _ = a.st.GetDocument(ctx, d.UserID, d.ID)
	fs, _ := a.st.ListFields(ctx, d.UserID, d.ID)
	vals := map[int64]string{}
	for _, f := range fs {
		if f.RecipientID == r.ID {
			vals[f.ID] = be1Sig()
		}
	}
	if err := a.s.signAs(ctx, d, &r, vals, signMeta{IP: "10.0.0.1", UserAgent: "test", AuthMethod: how, At: time.Now()}); err != nil {
		a.t.Fatal(err)
	}
	hookWG.Wait()
}

// selfSigned makes a document of Alice's that only she signs, sent to herself.
func (a *be1App) selfSigned(title string) *store.Document {
	a.t.Helper()
	ctx := context.Background()
	uid := a.ids["Alice"]
	d, err := a.s.createDraftFromPDF(ctx, uid, title, "x.pdf", be1PDF(a.t, 1), true, "", "", "")
	if err != nil {
		a.t.Fatal(err)
	}
	rs, _ := a.st.ListRecipients(ctx, uid, d.ID)
	if _, err := a.st.ReplaceFields(ctx, uid, d.ID, []store.Field{{RecipientID: rs[0].ID, Kind: "signature", Page: 1, X: 0.1, Y: 0.8, W: 0.3, H: 0.06, Required: true}}); err != nil {
		a.t.Fatal(err)
	}
	if d, _, err = a.s.sendDocument(ctx, uid, d.ID, ""); err != nil {
		a.t.Fatal(err)
	}
	hookWG.Wait()
	return d
}

// get calls a route and decodes the JSON answer.
func (a *be1App) get(tok, path string) map[string]any {
	a.t.Helper()
	var m map[string]any
	a.must(200, tok, "GET", path, nil, &m)
	return m
}

// rowsOf are the items of a capability answer.
func rowsOf(t *testing.T, m map[string]any) []map[string]any {
	t.Helper()
	l, ok := m["items"].([]any)
	if !ok {
		t.Fatalf("no items list in %v", m)
	}
	out := []map[string]any{}
	for _, v := range l {
		out = append(out, v.(map[string]any))
	}
	return out
}

// rowTitled finds the row with that title (and sub or detail, when given).
func rowTitled(t *testing.T, m map[string]any, title string, kind ...string) map[string]any {
	t.Helper()
	for _, it := range rowsOf(t, m) {
		if it["title"] == title && (len(kind) == 0 || it["kind"] == kind[0]) {
			return it
		}
	}
	t.Fatalf("no %q %v in %v", title, kind, m["items"])
	return nil
}

var (
	capAna   = demoPerson{"Ana", "ana@example.com"}
	capMarko = demoPerson{"Marko", "marko@example.com"}
	capAlice = demoPerson{"Alice", "alice@example.com"}
)

// capSeed: Alice sent a lease to Ana and Marko (nobody signed) and a consent
// form to Ana (signed), keeps a draft and a template; Bob sent Alice a quote
// and someone else an NDA.
func capSeed(a *be1App) map[string]int64 {
	a.t.Helper()
	alice, bob := a.ids["Alice"], a.ids["Bob"]
	lease, _ := a.sendAs(alice, "Lease Sarajevo", capAna, capMarko)
	consent, crs := a.sendAs(alice, "Consent form", capAna)
	a.signOne(consent, crs[0], "link")
	if _, err := a.s.createDraftFromPDF(context.Background(), alice, "Draft offer", "x.pdf", be1PDF(a.t, 1), false, "", "", ""); err != nil {
		a.t.Fatal(err)
	}
	code, tpl := a.upload(a.alice, "/api/v1/templates", be1PDF(a.t, 1), map[string]string{"title": "Rental agreement"})
	if code != 201 {
		a.t.Fatalf("template: %d", code)
	}
	quote, qrs := a.sendAs(bob, "Bob's quote", capAlice)
	a.sendAs(bob, "Bob's NDA", capMarko)
	return map[string]int64{"lease": lease.ID, "consent": consent.ID, "template": tpl.ID, "quote": quote.ID, "quote_rid": qrs[0].ID}
}

func TestPocketSearch(t *testing.T) {
	a := newBE1App(t)
	ids := capSeed(a)
	sent := "sent " + time.Now().Format("2 Jan")
	search := func(tok, q string) []map[string]any {
		return rowsOf(t, a.get(tok, "/api/v1/pocket/search?q="+url.QueryEscape(q)))
	}

	got := search(a.alice, "lease")
	if len(got) != 1 || got[0]["id"] != itoa(ids["lease"]) || got[0]["kind"] != "document" || got[0]["url"] != "/documents/"+itoa(ids["lease"]) ||
		got[0]["snippet"] != "Waiting for 2 of 2 · "+sent || got[0]["date"] == nil {
		t.Fatalf("by title: %v", got)
	}
	// by the people it went to
	if got := search(a.alice, "marko"); len(got) != 1 || got[0]["title"] != "Lease Sarajevo" {
		t.Fatalf("by signer: %v", got)
	}
	if got := search(a.alice, "ana@example.com"); len(got) != 2 {
		t.Fatalf("by email: %v", got)
	}
	if got := search(a.alice, "consent"); len(got) != 1 || got[0]["snippet"] != "Signed · "+sent {
		t.Fatalf("signed: %v", got)
	}
	if got := search(a.alice, "draft offer"); len(got) != 1 || got[0]["snippet"] != "Not sent yet" {
		t.Fatalf("draft: %v", got)
	}
	if got := search(a.alice, "rental"); len(got) != 1 || got[0]["kind"] != "template" || got[0]["id"] != itoa(ids["template"]) ||
		got[0]["url"] != "/templates/"+itoa(ids["template"])+"/edit" || got[0]["snippet"] != "Template" {
		t.Fatalf("template: %v", got)
	}
	// what Bob sent Alice opens her own signing page, never the public link
	quote := search(a.alice, "quote")
	if len(quote) != 1 || quote[0]["id"] != itoa(ids["quote"]) || quote[0]["url"] != "/inbox/"+itoa(ids["quote_rid"]) ||
		quote[0]["snippet"] != "To sign by you · from Bob · "+sent {
		t.Fatalf("to sign: %v", quote)
	}
	// by who sent it, but not by the others it went to: the To sign list does not show them
	if got := search(a.alice, "bob"); len(got) != 1 || got[0]["title"] != "Bob's quote" {
		t.Fatalf("by sender: %v", got)
	}
	// a title match comes before a person match
	a.sendAs(a.ids["Alice"], "Notes for Marko", capAna)
	if got := search(a.alice, "marko"); len(got) != 2 || got[0]["title"] != "Notes for Marko" {
		t.Fatalf("order: %v", got)
	}
	if got := rowsOf(t, a.get(a.alice, "/api/v1/pocket/search?q=a&limit=2")); len(got) != 2 {
		t.Fatalf("limit: %v", got)
	}
	for _, q := range []string{"", "??", "%", "*"} {
		if got := search(a.alice, q); len(got) != 0 {
			t.Fatalf("%q finds %v", q, got)
		}
	}
	// another person's documents never appear; Bob finds his own quote as the sender
	for _, q := range []string{"lease", "consent", "rental", "ana", "draft"} {
		if got := search(a.bob, q); len(got) != 0 {
			t.Fatalf("bob finds alice's %q: %v", q, got)
		}
	}
	if got := search(a.bob, "quote"); len(got) != 1 || got[0]["url"] != "/documents/"+itoa(ids["quote"]) || got[0]["snippet"] != "Waiting for Alice · "+sent {
		t.Fatalf("bob's own quote: %v", got)
	}
	if got := search(a.alice, "nda"); len(got) != 0 {
		t.Fatalf("alice finds an NDA sent to somebody else: %v", got)
	}
	// once signed, it says so
	ctx := context.Background()
	qd, _ := a.st.GetDocument(ctx, a.ids["Bob"], ids["quote"])
	qrs, _ := a.st.ListRecipients(ctx, a.ids["Bob"], ids["quote"])
	a.signOne(qd, qrs[0], "account")
	if got := search(a.alice, "quote"); len(got) != 1 || got[0]["snippet"] != "Signed by you · from Bob · "+sent {
		t.Fatalf("signed by alice: %v", got)
	}
	a.must(401, "", "GET", "/api/v1/pocket/search?q=lease", nil, nil)
}

func TestPocketDay(t *testing.T) {
	a := newBE1App(t)
	ids := capSeed(a)
	ctx := context.Background()
	today := time.Now().Format("2006-01-02")
	// the lease's last day to sign is today; Alice signs Bob's quote
	if _, err := a.st.DB.ExecContext(ctx, `UPDATE documents SET expires_at = ? WHERE id = ?`, endOfDay(time.Now()).UTC().Format(time.RFC3339), ids["lease"]); err != nil {
		t.Fatal(err)
	}
	qd, _ := a.st.GetDocument(ctx, a.ids["Bob"], ids["quote"])
	qrs, _ := a.st.ListRecipients(ctx, a.ids["Bob"], ids["quote"])
	a.signOne(qd, qrs[0], "account")

	day := a.get(a.alice, "/api/v1/pocket/day/"+today)
	if day["date"] != today || day["summary"] != "Ana signed Consent form; you signed Bob's quote; 1 document completed; 2 documents sent for signing; 1 document due" {
		t.Fatalf("summary: %v", day["summary"])
	}
	if it := rowTitled(t, day, "Lease Sarajevo", "sent"); it["sub"] != "Sent to Ana and Marko" || it["url"] != "/documents/"+itoa(ids["lease"]) || it["time"] == nil {
		t.Fatalf("sent: %v", it)
	}
	if it := rowTitled(t, day, "Lease Sarajevo", "due"); it["sub"] != "Last day to sign · waiting for Ana, Marko" || it["time"] != nil {
		t.Fatalf("due: %v", it)
	}
	if it := rowTitled(t, day, "Consent form", "signed"); it["sub"] != "Ana signed" || it["url"] != "/documents/"+itoa(ids["consent"]) {
		t.Fatalf("signed: %v", it)
	}
	if it := rowTitled(t, day, "Consent form", "completed"); it["sub"] != "Everyone signed" || it["done"] != true {
		t.Fatalf("completed: %v", it)
	}
	if it := rowTitled(t, day, "Bob's quote", "signed"); it["sub"] != "You signed · from Bob" || it["url"] != "/inbox/"+itoa(ids["quote_rid"]) || it["done"] != true {
		t.Fatalf("signed by alice: %v", it)
	}
	if n := len(rowsOf(t, day)); n != 6 {
		t.Fatalf("items: %v", day["items"])
	}
	// Bob's day: his two sends, Alice's signature, his quote completed; nothing of Alice's
	bob := a.get(a.bob, "/api/v1/pocket/day/"+today+"?tz=Europe/Sarajevo")
	if bob["summary"] != "Alice signed Bob's quote; 1 document completed; 2 documents sent for signing" {
		t.Fatalf("bob's day: %v", bob)
	}
	for _, it := range rowsOf(t, bob) {
		if strings.HasPrefix(it["title"].(string), "Lease") || it["title"] == "Consent form" {
			t.Fatalf("bob sees alice's %v", it)
		}
	}
	// the last day for Alice to sign something Bob sent her
	lastDay, lrs := a.sendAs(a.ids["Bob"], "Bob's order", capAlice)
	if _, err := a.st.DB.ExecContext(ctx, `UPDATE documents SET expires_at = ? WHERE id = ?`, endOfDay(time.Now()).UTC().Format(time.RFC3339), lastDay.ID); err != nil {
		t.Fatal(err)
	}
	day = a.get(a.alice, "/api/v1/pocket/day/"+today)
	if it := rowTitled(t, day, "Bob's order", "due"); it["sub"] != "Your last day to sign · from Bob" || it["url"] != "/inbox/"+itoa(lrs[0].ID) {
		t.Fatalf("alice's last day: %v", it)
	}
	if !strings.HasSuffix(day["summary"].(string), "; 2 documents due") {
		t.Fatalf("summary with two due: %v", day["summary"])
	}
	// signing it yourself: one line, not "sent" and "you signed" as well
	self := a.selfSigned("My own form")
	rs, _ := a.st.ListRecipients(ctx, self.UserID, self.ID)
	a.signOne(self, rs[0], "account")
	day = a.get(a.alice, "/api/v1/pocket/day/"+today)
	var mine []map[string]any
	for _, it := range rowsOf(t, day) {
		if it["title"] == "My own form" {
			mine = append(mine, it)
		}
	}
	if len(mine) != 1 || mine[0]["kind"] != "completed" || mine[0]["sub"] != "Signed by you" {
		t.Fatalf("self-signed: %v", mine)
	}
	// the caller's time zone decides the day
	for _, zone := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago"} {
		loc, _ := time.LoadLocation(zone)
		d := a.get(a.alice, "/api/v1/pocket/day/"+time.Now().In(loc).Format("2006-01-02")+"?tz="+zone)
		rowTitled(t, d, "Lease Sarajevo", "sent")
		other := a.get(a.alice, "/api/v1/pocket/day/"+time.Now().In(loc).AddDate(0, 0, -1).Format("2006-01-02")+"?tz="+zone)
		for _, it := range rowsOf(t, other) {
			if it["kind"] == "sent" {
				t.Fatalf("%s: sent the day before: %v", zone, it)
			}
		}
	}
	// a day with nothing
	if d := a.get(a.alice, "/api/v1/pocket/day/2019-03-04"); d["summary"] != nil || len(rowsOf(t, d)) != 0 {
		t.Fatalf("an empty day: %v", d)
	}
	a.must(400, a.alice, "GET", "/api/v1/pocket/day/yesterday", nil, nil)
	// the old route still answers as before
	old := a.get(a.alice, "/api/v1/day/"+today)
	for _, k := range []string{"date", "sent", "completed", "signed", "signed_by_me"} {
		if _, ok := old[k]; !ok || len(old) != 5 {
			t.Fatalf("/day changed: %v", old)
		}
	}
}

func TestPocketWidget(t *testing.T) {
	a := newBE1App(t)
	// nothing yet: nothing to show
	if w := a.get(a.bob, "/api/v1/pocket/widget"); w["line"] != nil || w["metrics"] != nil || len(rowsOf(t, w)) != 0 {
		t.Fatalf("empty: %v", w)
	}
	ids := capSeed(a)
	a.selfSigned("My own form")
	quote, _ := a.st.GetDocument(context.Background(), a.ids["Bob"], ids["quote"])
	if quote.ExpiresAt == "" {
		t.Fatal("the quote has no last day to sign")
	}
	w := a.get(a.alice, "/api/v1/pocket/widget")
	if w["line"] != "2 to sign, 1 waiting on others" || w["url"] != "/documents?status=to_sign" {
		t.Fatalf("widget: %v", w)
	}
	ms, _ := json.Marshal(w["metrics"])
	if string(ms) != `[{"label":"To sign","value":"2"},{"label":"Waiting on others","value":"1"},{"label":"Drafts","value":"1"}]` {
		t.Fatalf("metrics: %s", ms)
	}
	rows := rowsOf(t, w)
	if len(rows) != 4 {
		t.Fatalf("rows: %v", rows)
	}
	// to sign first (newest first, as the To sign list), then waiting on others, then lately ended
	if rows[0]["title"] != "My own form" || rows[0]["detail"] != "only you sign" ||
		rows[1]["title"] != "Bob's quote" || rows[1]["detail"] != "from Bob · sent today · by "+shortDate(quote.ExpiresAt, time.Now()) || rows[1]["url"] != "/inbox/"+itoa(ids["quote_rid"]) ||
		rows[2]["title"] != "Lease Sarajevo" || rows[2]["detail"] != "waiting for Ana, Marko · sent today" || rows[2]["url"] != "/documents/"+itoa(ids["lease"]) ||
		rows[3]["title"] != "Consent form" || rows[3]["detail"] != "everyone signed · today" || rows[3]["done"] != true {
		t.Fatalf("rows: %v", rows)
	}
	// Bob's widget: his own sends only
	b := a.get(a.bob, "/api/v1/pocket/widget")
	if b["line"] != "2 waiting on others" || b["url"] != "/documents?status=pending" {
		t.Fatalf("bob: %v", b)
	}
	for _, it := range rowsOf(t, b) {
		if it["title"] != "Bob's quote" && it["title"] != "Bob's NDA" {
			t.Fatalf("bob sees %v", it)
		}
	}
	if agoWords(time.Now().AddDate(0, 0, -3).UTC().Format(time.RFC3339Nano), time.Now()) != "3 days ago" {
		t.Fatal("ago words")
	}
}

// A link token with one pocket:* scope reaches its one route and nothing else.
func TestPocketLinkTokens(t *testing.T) {
	a, _ := newCapApp(t)
	ids := capSeed(a)
	today := time.Now().Format("2006-01-02")
	doc := "/api/v1/documents/" + itoa(ids["lease"])
	for _, c := range []struct {
		tok, method, path string
		want              int
	}{
		{"pcx_alice_search", "GET", "/api/v1/pocket/search?q=lease", 200},
		{"pcx_alice_day", "GET", "/api/v1/pocket/day/" + today, 200},
		{"pcx_alice_widget", "GET", "/api/v1/pocket/widget", 200},
		{"pcx_alice_widget", "GET", "/api/v1/auth/me", 200},
		// another capability's route
		{"pcx_alice_search", "GET", "/api/v1/pocket/day/" + today, 403},
		{"pcx_alice_search", "GET", "/api/v1/pocket/widget", 403},
		{"pcx_alice_day", "GET", "/api/v1/pocket/search?q=lease", 403},
		{"pcx_alice_day", "GET", "/api/v1/pocket/widget", 403},
		{"pcx_alice_widget", "GET", "/api/v1/pocket/search?q=lease", 403},
		{"pcx_alice_widget", "GET", "/api/v1/pocket/day/" + today, 403},
		// nothing can be kept here: there is no such route
		{"pcx_alice_capture", "POST", "/api/v1/pocket/capture", 404},
		{"pcx_alice_search", "POST", "/api/v1/pocket/capture", 404},
		// the rest of the app
		{"pcx_alice_widget", "GET", "/api/v1/overview", 403},
		{"pcx_alice_widget", "GET", "/api/v1/inbox", 403},
		{"pcx_alice_search", "GET", "/api/v1/search?q=lease", 403},
		{"pcx_alice_search", "GET", "/api/v1/documents", 403},
		{"pcx_alice_search", "GET", doc, 403},
		{"pcx_alice_day", "GET", "/api/v1/day/" + today, 403},
		{"pcx_alice_day", "GET", "/api/v1/activity", 403},
		{"pcx_alice_widget", "POST", doc + "/remind", 403},
		{"pcx_alice_widget", "POST", doc + "/void", 403},
		{"pcx_alice_search", "POST", doc + "/send", 403},
		{"pcx_alice_day", "POST", "/api/v1/documents", 403},
		{"pcx_alice_widget", "GET", "/api/v1/settings", 403},
		// the app's own scopes do not open the new routes
		{"pcx_alice_read", "GET", "/api/v1/pocket/search?q=lease", 403},
		{"pcx_alice_read", "GET", "/api/v1/pocket/day/" + today, 403},
		{"pcx_alice_read", "GET", "/api/v1/pocket/widget", 403},
		{"pcx_alice_write", "GET", "/api/v1/pocket/widget", 403},
		{"pcx_alice_read", "GET", "/api/v1/search?q=lease", 200},
		{"pcx_nobody", "GET", "/api/v1/pocket/widget", 401},
	} {
		if code := a.do(c.tok, c.method, c.path, map[string]any{"request_id": "req-0000000000000001", "text": "x"}, nil); code != c.want {
			t.Errorf("%s %s %s → %d, want %d", c.tok, c.method, c.path, code, c.want)
		}
	}
	// the token acts for its person only
	if got := rowsOf(t, a.get("pcx_alice_search", "/api/v1/pocket/search?q=lease")); len(got) != 1 || got[0]["title"] != "Lease Sarajevo" {
		t.Fatalf("alice through the link: %v", got)
	}
	if got := rowsOf(t, a.get("pcx_bob_search", "/api/v1/pocket/search?q=lease")); len(got) != 0 {
		t.Fatalf("bob through the link finds alice's lease: %v", got)
	}
	if w := a.get("pcx_bob_widget", "/api/v1/pocket/widget"); w["line"] != "2 waiting on others" {
		t.Fatalf("bob's widget through the link: %v", w)
	}
	for _, it := range rowsOf(t, a.get("pcx_bob_day", "/api/v1/pocket/day/"+today)) {
		if it["title"] == "Lease Sarajevo" || it["title"] == "Consent form" {
			t.Fatalf("bob's day through the link: %v", it)
		}
	}
	// reading changed nothing: nobody was reminded, nothing was cancelled
	var lease documentView
	a.must(200, a.alice, "GET", "/api/v1/documents/"+itoa(ids["lease"]), nil, &lease)
	if lease.Status != "pending" || lease.Recipients[0].Reminders != 0 {
		t.Fatalf("lease after reading: %s %d", lease.Status, lease.Recipients[0].Reminders)
	}
}

func TestPocketLinkScopes(t *testing.T) {
	req := func(m, p string) *http.Request { return httptest.NewRequest(m, p, nil) }
	for _, c := range []struct {
		scope string
		r     *http.Request
		want  bool
	}{
		{core.ScopeSearch, req("GET", "/api/v1/pocket/search?q=x"), true},
		{core.ScopeDay, req("GET", "/api/v1/pocket/day/2026-01-02"), true},
		{core.ScopeWidget, req("GET", "/api/v1/pocket/widget"), true},
		{core.ScopeWidget, req("GET", "/api/v1/auth/me"), true},
		{core.ScopeCapture, req("POST", "/api/v1/pocket/capture"), false},
		{core.ScopeSearch, req("POST", "/api/v1/pocket/search"), false},
		{core.ScopeDay, req("GET", "/api/v1/pocket/day/today"), false},
		{core.ScopeDay, req("GET", "/api/v1/day/2026-01-02"), false},
		{core.ScopeWidget, req("GET", "/api/v1/overview"), false},
		{core.ScopeSearch, req("GET", "/api/v1/search"), false},
		{"signing:read", req("GET", "/api/v1/pocket/widget"), false},
		{"signing:write", req("GET", "/api/v1/pocket/search"), false},
	} {
		if got := linkAllows([]string{c.scope}, c.r); got != c.want {
			t.Errorf("%s %s %s = %v, want %v", c.scope, c.r.Method, c.r.URL.Path, got, c.want)
		}
	}
}

// Sign tells Core what it can do, so Search, Day and Hub find it on their own.
func TestManifestCapabilities(t *testing.T) {
	a, fc := newCapApp(t)
	if err := a.s.registerWithCore(context.Background()); err != nil {
		t.Fatal(err)
	}
	fc.mu.Lock()
	m := fc.manifest
	fc.mu.Unlock()
	if m["slug"] != "sign" || m["category"] != "Work" {
		t.Fatalf("manifest: %v %v", m["slug"], m["category"])
	}
	search, _ := m["search"].(map[string]any)
	day, _ := m["day"].(map[string]any)
	widget, _ := m["widget"].(map[string]any)
	if search == nil || day == nil || widget == nil || m["capture"] != nil {
		t.Fatalf("capabilities: %v %v %v %v", search, day, widget, m["capture"])
	}
	if b, _ := json.Marshal(search["bangs"]); string(b) != `["sign","contract"]` {
		t.Fatalf("bangs: %s", b)
	}
	if k, _ := json.Marshal(search["kinds"]); string(k) != `["document","template"]` {
		t.Fatalf("kinds: %s", k)
	}
	if day["label"] != "Sign" || day["one"] != "document" || day["many"] != "documents" || widget["title"] != "Signatures" {
		t.Fatalf("day %v widget %v", day, widget)
	}
	offered := map[string]bool{}
	for _, o := range m["offers"].([]any) {
		offered[o.(map[string]any)["scope"].(string)] = true
	}
	for _, sc := range []string{"signing:read", "signing:write", core.ScopeSearch, core.ScopeDay, core.ScopeWidget} {
		if !offered[sc] {
			t.Errorf("%s is not offered", sc)
		}
	}
	if offered[core.ScopeCapture] {
		t.Error("pocket:capture is offered")
	}
}
