package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/config"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// be2App is a Sign with Alice (admin) and Bob (member), each with an API token.
type be2App struct {
	t          *testing.T
	s          *Server
	st         *store.Store
	url        string
	alice, bob string
	ids        map[string]int64
	sent       []outMail
}

func newBE2App(t *testing.T, tweak func(*config.Config)) *be2App {
	t.Helper()
	cfg := testConfig(t.TempDir())
	cfg.BaseURL = "http://sign.test"
	cfg.MaxBodyBytes = 64 << 20
	cfg.MaxUploadBytes = 40 << 20
	if tweak != nil {
		tweak(cfg)
	}
	st := openTestStore(t, cfg)
	ctx := context.Background()
	a := &be2App{t: t, st: st, ids: map[string]int64{}}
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
	ctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	a.s = New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	a.s.mailer = func(_ context.Context, _ int64, m outMail) error {
		a.sent = append(a.sent, m)
		return nil
	}
	if err := a.s.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(a.s.Router())
	t.Cleanup(ts.Close)
	a.url = ts.URL
	return a
}

func (a *be2App) do(tok, method, path string, body any, out any) int {
	a.t.Helper()
	var rd io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, a.url+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if out != nil && len(b) > 0 {
		_ = json.Unmarshal(b, out)
	}
	return res.StatusCode
}

func TestSettingsArePerPerson(t *testing.T) {
	a := newBE2App(t, nil)
	var got map[string]any
	if code := a.do(a.alice, "PUT", "/api/v1/settings", map[string]any{
		"email_via": "smtp", "smtp_host": "mail.example.com", "smtp_password": "hunter22", "smtp_from": "alice@example.com",
		"tasks_followup": true, "default_expiry_days": 14, "default_order": "sequential", "files_folder": "/Contracts/Signed/",
		"title": "Our Sign", "seal_name": "Alice & Co",
	}, &got); code != 200 {
		t.Fatalf("alice put: %d %v", code, got)
	}
	if got["email_via"] != "smtp" || got["smtp_password"] == "hunter22" || !strings.Contains(got["smtp_password"].(string), "••") ||
		got["files_folder"] != "Contracts/Signed" || got["default_order"] != "sequential" || got["seal_name"] != "Alice & Co" {
		t.Fatalf("alice settings %v", got)
	}
	// a masked secret sent back keeps the saved one
	a.do(a.alice, "PUT", "/api/v1/settings", map[string]any{"smtp_password": got["smtp_password"]}, nil)
	if st, _ := a.st.GetSettings(context.Background(), a.ids["Alice"]); st.SMTPPassword != "hunter22" {
		t.Fatalf("masked password replaced the saved one: %q", st.SMTPPassword)
	}
	var bob map[string]any
	a.do(a.bob, "GET", "/api/v1/settings", nil, &bob)
	if bob["email_via"] != "none" || bob["smtp_host"] != "" || bob["tasks_followup"] != false || bob["default_expiry_days"].(float64) != 30 || bob["title"] != "Our Sign" {
		t.Fatalf("bob sees alice's settings: %v", bob)
	}
	// box settings only from an admin
	a.do(a.bob, "PUT", "/api/v1/settings", map[string]any{"title": "Bob's", "seal_name": "Bob"}, &bob)
	if bob["title"] != "Our Sign" || bob["seal_name"] != "Alice & Co" {
		t.Fatalf("a member changed box settings: %v", bob)
	}
	if code := a.do(a.bob, "PUT", "/api/v1/settings", map[string]any{"default_order": "random"}, nil); code != 400 {
		t.Fatalf("bad order: %d", code)
	}
	if code := a.do(a.bob, "PUT", "/api/v1/settings", map[string]any{"email_via": "pigeon"}, nil); code != 400 {
		t.Fatalf("bad email_via: %d", code)
	}
}

func TestEmailTestUsesTheMailer(t *testing.T) {
	a := newBE2App(t, nil)
	var out map[string]any
	if code := a.do(a.bob, "POST", "/api/v1/email/test", nil, &out); code != 200 || out["ok"] != true {
		t.Fatalf("email test: %d %v", code, out)
	}
	if len(a.sent) != 1 || a.sent[0].To[0] != "bob@example.com" || !strings.Contains(a.sent[0].HTML, "works") {
		t.Fatalf("sent %+v", a.sent)
	}
}

func TestMailBodyEscapes(t *testing.T) {
	h, txt := mailBody{Heading: "<b>NDA</b>", Lines: []string{"Hi & <script>"}, Quote: "line1\nline2", Button: "Sign", URL: "https://x.test/s/a?b=1&c=2"}.render()
	if strings.Contains(h, "<b>NDA</b>") || strings.Contains(h, "<script>") || !strings.Contains(h, "&lt;script&gt;") || !strings.Contains(h, "line1<br>line2") ||
		!strings.Contains(h, `href="https://x.test/s/a?b=1&amp;c=2"`) {
		t.Fatalf("html %s", h)
	}
	if !strings.Contains(txt, "> line1\n> line2") || !strings.Contains(txt, "Sign: https://x.test/s/a?b=1&c=2") {
		t.Fatalf("text %s", txt)
	}
}
