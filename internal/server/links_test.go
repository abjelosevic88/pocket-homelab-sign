package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeLinkCore answers registration and introspection like Pocket Core does
// for app links: pcx_ tokens are delegated, for the "sign" audience only.
type fakeLinkCore struct {
	mu       sync.Mutex
	manifest map[string]any
}

func (f *fakeLinkCore) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/apps/register":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			f.mu.Lock()
			f.manifest = m
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{"app":{},"token":"pca_sign"}`))
		case "/api/v1/auth/introspect":
			var in struct {
				Token string `json:"token"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			link := map[string][2]string{
				"pcx_invoicing": {"signing:read signing:write", "invoicing"},
				"pcx_projects":  {"signing:write", "projects"},
				"pcx_day":       {"signing:read", "day"},
			}[in.Token]
			if link[0] == "" {
				_, _ = w.Write([]byte(`{"active":false}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"active": true, "kind": "delegated", "scope": link[0], "audience": "sign",
				"user": map[string]any{"id": 1, "email": "owner@example.com", "name": "Owner"},
				"app":  map[string]any{"id": 7, "slug": link[1], "name": "Pocket " + link[1]}})
		default:
			http.NotFound(w, r)
		}
	})
}

type linkPeer struct {
	t     *testing.T
	base  string
	token string
}

func (p *linkPeer) call(method, path string, body any, out any) (int, string) {
	p.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, p.base+path, rd)
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if out != nil {
		_ = json.Unmarshal(raw, out)
	}
	return res.StatusCode, string(raw)
}

// docID reads the id of a created document ({id} or {document: {id}}).
func docID(raw string) int64 {
	var v struct {
		ID       int64 `json:"id"`
		Document struct {
			ID int64 `json:"id"`
		} `json:"document"`
	}
	_ = json.Unmarshal([]byte(raw), &v)
	if v.ID != 0 {
		return v.ID
	}
	return v.Document.ID
}

func TestCoreLinkScopesAndSource(t *testing.T) {
	fc := &fakeLinkCore{}
	coreSrv := httptest.NewServer(fc.handler())
	t.Cleanup(coreSrv.Close)
	cfg := testConfig(t.TempDir())
	cfg.BaseURL, cfg.CoreURL, cfg.CoreRegistrationKey, cfg.CoreAppURL = "http://sign.test", coreSrv.URL, "pcreg_x", "http://sign"
	cfg.MaxUploadBytes, cfg.MaxBodyBytes = 40<<20, 64<<20
	st := openTestStore(t, cfg)
	s := New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	var mu sync.Mutex
	var sent []outMail
	s.mailer = func(_ context.Context, _ int64, m outMail) error {
		mu.Lock()
		sent = append(sent, m)
		mu.Unlock()
		return nil
	}
	ctx := context.Background()
	owner, err := s.firstOrSystemUser(ctx, "owner@example.com", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.registerWithCore(ctx); err != nil {
		t.Fatal(err)
	}
	fc.mu.Lock()
	offers, _ := json.Marshal(fc.manifest["offers"])
	uses, _ := json.Marshal(fc.manifest["uses"])
	fc.mu.Unlock()
	for _, want := range []string{`"signing:read"`, `"signing:write"`} {
		if !strings.Contains(string(offers), want) {
			t.Fatalf("manifest offers %s", offers)
		}
	}
	for _, want := range []string{`"contacts:read"`, `"mail:send"`, `"documents:write"`, `"files:write"`, `"tasks:write"`, `"invoices:read"`} {
		if !strings.Contains(string(uses), want) {
			t.Fatalf("manifest uses %s (missing %s)", uses, want)
		}
	}
	ts := httptest.NewServer(s.Router())
	t.Cleanup(ts.Close)
	otok, _, _ := st.CreateAPIToken(ctx, owner.ID, "test")
	me := &linkPeer{t, ts.URL, otok}
	invoicing := &linkPeer{t, ts.URL, "pcx_invoicing"}
	projects := &linkPeer{t, ts.URL, "pcx_projects"}
	day := &linkPeer{t, ts.URL, "pcx_day"}

	pdf := base64.StdEncoding.EncodeToString(demoPDFs()["quote"].PDF)
	body := func(title string) map[string]any {
		return map[string]any{"title": title, "pdf_base64": pdf, "auto_fields": true, "send": true,
			"recipients": []map[string]any{{"name": "Mirza Kurtović", "email": "mirza@example.com", "role": "signer"}}}
	}
	code, raw := me.call("POST", "/api/v1/documents", body("Mine"), nil)
	if code != 201 {
		t.Fatalf("owner create: %d %s", code, raw)
	}
	mine := docID(raw)
	code, raw = invoicing.call("POST", "/api/v1/documents", body("Invoice INV-7"), nil)
	if code != 201 {
		t.Fatalf("link create: %d %s", code, raw)
	}
	theirs := docID(raw)
	if !strings.Contains(raw, `"source":"invoicing"`) {
		t.Fatalf("a link-made document carries its app: %s", raw)
	}
	hookWG.Wait()

	// read link: reads, never writes, never settings
	for _, p := range []string{"/api/v1/overview", "/api/v1/summary", "/api/v1/documents", "/api/v1/templates", "/api/v1/inbox", "/api/v1/auth/me",
		"/api/v1/documents/" + itoa(mine), "/api/v1/documents/" + itoa(mine) + "/audit", "/api/v1/day/" + time.Now().Format("2006-01-02")} {
		if code, raw := day.call("GET", p, nil, nil); code != 200 {
			t.Fatalf("read link GET %s: %d %s", p, code, raw)
		}
	}
	for _, c := range []struct{ m, p string }{{"POST", "/api/v1/documents"}, {"GET", "/api/v1/settings"}, {"GET", "/api/v1/tokens"},
		{"POST", "/api/v1/documents/" + itoa(theirs) + "/void"}, {"GET", "/api/v1/export.json"}} {
		if code, _ := day.call(c.m, c.p, body("x"), nil); code != 403 {
			t.Fatalf("read link %s %s: %d, want 403", c.m, c.p, code)
		}
	}
	// write links: never edit, delete or touch settings
	for _, c := range []struct{ m, p string }{{"PUT", "/api/v1/documents/" + itoa(theirs)}, {"DELETE", "/api/v1/documents/" + itoa(theirs)},
		{"PUT", "/api/v1/settings"}, {"POST", "/api/v1/documents/" + itoa(theirs) + "/duplicate"}} {
		if code, _ := invoicing.call(c.m, c.p, map[string]any{"title": "x"}, nil); code != 403 {
			t.Fatalf("write link %s %s: %d, want 403", c.m, c.p, code)
		}
	}
	if code, _ := projects.call("GET", "/api/v1/documents", nil, nil); code != 403 {
		t.Fatalf("a write-only link reads: %d", code)
	}
	// source: a link changes only what its own app sent
	if code, raw := invoicing.call("POST", "/api/v1/documents/"+itoa(mine)+"/void", map[string]any{"reason": "x"}, nil); code != 403 {
		t.Fatalf("link voids the owner's document: %d %s", code, raw)
	}
	if code, raw := projects.call("POST", "/api/v1/documents/"+itoa(theirs)+"/remind", map[string]any{}, nil); code != 403 {
		t.Fatalf("projects reminds invoicing's document: %d %s", code, raw)
	}
	if code, raw := invoicing.call("POST", "/api/v1/documents/"+itoa(theirs)+"/remind", map[string]any{}, nil); code != 200 {
		t.Fatalf("invoicing reminds its own: %d %s", code, raw)
	}
	if code, raw := invoicing.call("POST", "/api/v1/documents/"+itoa(theirs)+"/void", map[string]any{"reason": "paid by bank"}, nil); code != 200 {
		t.Fatalf("invoicing voids its own: %d %s", code, raw)
	}
	hookWG.Wait()
	var d struct {
		Status string `json:"status"`
	}
	me.call("GET", "/api/v1/documents/"+itoa(theirs), nil, &d)
	if d.Status != "voided" {
		t.Fatalf("status %q", d.Status)
	}
	// the people got their invitation, reminder and cancellation
	mu.Lock()
	defer mu.Unlock()
	subjects := []string{}
	for _, m := range sent {
		subjects = append(subjects, m.Subject)
	}
	all := strings.Join(subjects, " | ")
	for _, want := range []string{"Please sign: Invoice INV-7", "Reminder: Invoice INV-7", "Cancelled: Invoice INV-7"} {
		if !strings.Contains(all, want) {
			t.Fatalf("emails %q (missing %q)", all, want)
		}
	}
	// the history says who did it
	audit, _ := st.ListAudit(ctx, owner.ID, theirs)
	var actions []string
	for _, a := range audit {
		actions = append(actions, a.Action)
	}
	if j := strings.Join(actions, " "); !strings.Contains(j, "emailed") || !strings.Contains(j, "voided") || !strings.Contains(j, "reminded") {
		t.Fatalf("history %s", j)
	}
}
