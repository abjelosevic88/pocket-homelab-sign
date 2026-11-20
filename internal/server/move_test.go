package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/config"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// moveApp is a Sign behind a fake Core whose pcx_<who>_<export|import|read>
// tokens are Pocket Move links acting for alice@ or bob@ (both members to Core).
func moveApp(t *testing.T) *be2App {
	t.Helper()
	coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/auth/introspect" {
			io.WriteString(w, `{}`)
			return
		}
		var in struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		parts := strings.SplitN(strings.TrimPrefix(in.Token, "pcx_"), "_", 2)
		if len(parts) != 2 {
			io.WriteString(w, `{"active":false}`)
			return
		}
		scope := map[string]string{"export": core.ScopeMoveExport, "import": core.ScopeMoveImport, "read": "sign:read"}[parts[1]]
		email := parts[0] + "@example.com"
		fmt.Fprintf(w, `{"active":true,"kind":"delegated","scope":%q,"audience":"sign","user":{"id":1,"sub":%q,"email":%q,"name":%q,"role":"member"},"app":{"id":7,"slug":"move","name":"Pocket Move"}}`, scope, email, email, parts[0])
	}))
	t.Cleanup(coreSrv.Close)
	return newBE2App(t, func(c *config.Config) { c.CoreURL = coreSrv.URL })
}

func (a *be2App) moveRaw(tok, method, path, ctype string, body []byte) (int, []byte) {
	a.t.Helper()
	req, _ := http.NewRequest(method, a.url+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func TestMoveLinkScopes(t *testing.T) {
	a := moveApp(t)
	exp, imp, read := "pcx_bob_export", "pcx_bob_import", "pcx_bob_read"
	for _, c := range []struct {
		tok, method, path string
		want              int
	}{
		{exp, "GET", core.PortablePath, 200},
		{exp, "GET", "/api/v1/export.json", 200},
		{exp, "GET", "/api/v1/export.csv", 200},
		{exp, "POST", "/api/v1/import", 403},
		{exp, "GET", "/api/v1/documents", 403},
		{exp, "GET", "/api/v1/settings", 403},
		{exp, "GET", "/api/v1/backup", 403},
		{imp, "GET", core.PortablePath, 200},
		{imp, "GET", "/api/v1/export.json", 403},
		{imp, "POST", "/api/v1/documents", 403},
		{imp, "POST", "/api/v1/documents/import", 403},
		{imp, "PUT", "/api/v1/settings", 403},
		{read, "GET", core.PortablePath, 403},
		{read, "GET", "/api/v1/export.json", 403},
	} {
		if code, body := a.moveRaw(c.tok, c.method, c.path, "application/json", []byte("{}")); code != c.want {
			t.Errorf("%s %s %s → %d, want %d (%s)", c.tok, c.method, c.path, code, c.want, body)
		}
	}
	_, body := a.moveRaw(exp, "GET", core.PortablePath, "", nil)
	var p core.Portable
	if err := json.Unmarshal(body, &p); err != nil || len(p.Exports) != 2 || len(p.Imports) != 1 || p.Exports[0].Kind != core.KindPocket {
		t.Fatalf("portable: %s", body)
	}
}

// Move brings Alice's signed records to Bob: the signed PDF arrives byte for
// byte, a document still out for signatures comes in voided, nobody is
// emailed, a second run adds nothing, and Alice's data stays hers.
func TestMoveImportsAddOnce(t *testing.T) {
	a := moveApp(t)
	ctx := context.Background()
	alice := a.ids["Alice"]
	d, rs := a.sentDoc(alice, "nda", "NDA — Move", demoPerson{"Ana", "ana@example.com"})
	a.signAll(d, rs)
	a.sentDoc(alice, "rent", "Still out", demoPerson{"Kenan", "kenan@example.com"})
	code, export := a.moveRaw("pcx_alice_export", "GET", "/api/v1/export.json", "", nil)
	var exp exportDoc
	if err := json.Unmarshal(export, &exp); code != 200 || err != nil || len(exp.Documents) != 2 {
		t.Fatalf("alice's export: %d %v", code, err)
	}
	var sealed string
	for _, e := range exp.Documents {
		if e.Sealed != nil {
			sealed = e.Sealed.SHA256
		}
	}
	if sealed == "" {
		t.Fatal("the export has no signed PDF")
	}
	if _, bob := a.moveRaw("pcx_bob_export", "GET", "/api/v1/export.json", "", nil); strings.Contains(string(bob), "NDA — Move") {
		t.Fatal("bob's export holds alice's documents")
	}
	mails := len(a.sent)
	imp := func() map[string]any {
		code, out := a.moveRaw("pcx_bob_import", "POST", "/api/v1/import", "application/json", export)
		if code != 200 {
			t.Fatalf("import: %d %s", code, out)
		}
		var m map[string]any
		_ = json.Unmarshal(out, &m)
		return m
	}
	if first := imp(); first["documents"] != 2.0 {
		t.Fatalf("first import: %v", first)
	}
	if second := imp(); second["documents"] != 0.0 || second["templates"] != 0.0 || second["signatures"] != 0.0 {
		t.Fatalf("second import: %v", second)
	}
	if len(a.sent) != mails {
		t.Fatalf("the import sent %d emails", len(a.sent)-mails)
	}
	ds, total, _ := a.st.ListDocuments(ctx, a.ids["Bob"], store.DocFilter{Limit: 50})
	if total != 2 {
		t.Fatalf("bob has %d documents", total)
	}
	for _, x := range ds {
		switch x.Status {
		case "completed":
			f, err := a.st.GetFile(ctx, a.ids["Bob"], *x.SealedFileID)
			if err != nil || f.SHA256 != sealed {
				t.Fatalf("the signed PDF changed on the way: %v %v", err, f)
			}
		case "voided":
		default:
			t.Fatalf("imported %q as %s", x.Title, x.Status)
		}
	}
	if _, total, _ := a.st.ListDocuments(ctx, alice, store.DocFilter{Limit: 50}); total != 2 {
		t.Fatalf("alice has %d documents", total)
	}
}
