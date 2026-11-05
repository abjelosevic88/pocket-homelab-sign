package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeSiblings is one server playing Pocket Mail, Tasks, Documents and Files.
type fakeSiblings struct {
	mu       sync.Mutex
	mails    []map[string]any
	tasks    []map[string]any
	done     []string
	uploads  []string
	docForms []string
}

func (f *fakeSiblings) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok","version":"9.9"}`))
		case r.URL.Path == "/api/v1/auth/me":
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/api/v1/send":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			f.mails = append(f.mails, m)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"status":"queued"}`))
		case r.URL.Path == "/api/v1/tasks" && r.Method == "POST":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			f.tasks = append(f.tasks, m)
			_, _ = w.Write([]byte(`{"id":77,"title":"x"}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/tasks/") && strings.HasSuffix(r.URL.Path, "/complete"):
			f.done = append(f.done, r.URL.Path)
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/api/v1/tags" && r.Method == "GET":
			_, _ = w.Write([]byte(`{"results":[{"id":5,"name":"signed"}]}`))
		case r.URL.Path == "/api/v1/documents" && r.Method == "POST":
			_ = r.ParseMultipartForm(32 << 20)
			f.docForms = append(f.docForms, r.FormValue("title")+"|"+r.FormValue("tags")+"|"+r.FormValue("external_id"))
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":501}`))
		case r.URL.Path == "/api/v1/fs/upload":
			b, _ := io.ReadAll(r.Body)
			p := r.URL.Query().Get("path") + "|" + r.URL.Query().Get("name")
			f.uploads = append(f.uploads, p)
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "x.pdf", "path": "/" + r.URL.Query().Get("name"), "size": len(b)})
		case r.URL.Path == "/api/v1/documents" && r.Method == "GET":
			_, _ = w.Write([]byte(`{"results":[{"id":3,"title":"Lease","original_name":"lease.pdf","mime":"application/pdf"},{"id":4,"title":"Photo","original_name":"a.jpg","mime":"image/jpeg"}],"count":2}`))
		case r.URL.Path == "/api/v1/documents/3":
			_, _ = w.Write([]byte(`{"document":{"id":3,"title":"Lease 2027","original_name":"lease.pdf","mime":"application/pdf"}}`))
		case r.URL.Path == "/api/v1/documents/3/download":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write(demoPDFs()["rent"].PDF)
		case r.URL.Path == "/api/v1/fs/list":
			_, _ = w.Write([]byte(`{"entries":[{"name":"b.pdf","path":"/In/b.pdf","is_dir":false,"size":10},{"name":"notes.txt","path":"/In/notes.txt"},{"name":"Old","path":"/In/Old","is_dir":true}]}`))
		case r.URL.Path == "/api/v1/fs/raw":
			_, _ = w.Write(demoPDFs()["consent"].PDF)
		case r.URL.Path == "/api/v1/invoices":
			_, _ = w.Write([]byte(`{"items":[{"id":9,"number":"INV-9","client_name":"Acme","status":"sent","issue_date":"2026-11-01","currency":"EUR","total":120.5}],"total":1}`))
		case r.URL.Path == "/api/v1/invoices/9":
			_, _ = w.Write([]byte(`{"id":9,"number":"INV-9","client_name":"Acme"}`))
		case r.URL.Path == "/api/v1/invoices/9/pdf":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"this Pocket Core link does not cover GET /api/v1/invoices/9/pdf"}`))
		default:
			http.NotFound(w, r)
		}
	})
}

func TestSiblingSideEffects(t *testing.T) {
	a := newBE2App(t, nil)
	a.s.mailer = a.s.sendMail // the real way: through "Pocket Mail"
	fs := &fakeSiblings{}
	srv := httptest.NewServer(fs.handler(t))
	t.Cleanup(srv.Close)
	direct := func(tok string, extra map[string]any) {
		body := map[string]any{"email_via": "mail", "mail_mode": "direct", "mail_url": srv.URL, "mail_token": "t",
			"tasks_mode": "direct", "tasks_url": srv.URL, "tasks_token": "t", "documents_mode": "direct", "documents_url": srv.URL, "documents_token": "t",
			"files_mode": "direct", "files_url": srv.URL, "files_token": "t"}
		for k, v := range extra {
			body[k] = v
		}
		if code := a.do(tok, "PUT", "/api/v1/settings", body, nil); code != 200 {
			t.Fatalf("settings %d", code)
		}
	}
	direct(a.alice, map[string]any{"documents_auto": true, "files_auto": true, "files_folder": "Contracts"})
	direct(a.bob, map[string]any{"tasks_inbox": true})
	ctx := context.Background()
	alice := a.ids["Alice"]
	d, rs := a.sentDoc(alice, "nda", "NDA — Bob", demoPerson{"Bob", "bob@example.com"}, demoPerson{"Ana", "ana@example.com"})
	fs.mu.Lock()
	if len(fs.mails) != 2 || len(fs.tasks) != 1 || fs.tasks[0]["title"] != "Sign: NDA — Bob" {
		t.Fatalf("mails %d tasks %+v", len(fs.mails), fs.tasks)
	}
	to := fs.mails[0]["to"].([]any)[0].(map[string]any)
	if to["addr"] == "" || !strings.HasPrefix(fs.mails[0]["subject"].(string), "Please sign") {
		t.Fatalf("mail %+v", fs.mails[0])
	}
	fs.mu.Unlock()
	if r, _ := a.st.GetRecipient(ctx, alice, rs[0].ID); r.TaskID == nil || *r.TaskID != 77 {
		t.Fatalf("task not kept on the recipient: %+v", r.TaskID)
	}
	a.signAll(d, rs)
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.done) == 0 || fs.done[0] != "/api/v1/tasks/77/complete" {
		t.Fatalf("task not ticked: %v", fs.done)
	}
	if len(fs.docForms) != 1 || !strings.HasPrefix(fs.docForms[0], "NDA — Bob|5|sign:") {
		t.Fatalf("filed in documents: %v", fs.docForms)
	}
	if len(fs.uploads) != 1 || !strings.HasPrefix(fs.uploads[0], "/|Contracts/NDA — Bob - signed.pdf") {
		t.Fatalf("saved in files: %v", fs.uploads)
	}
	signed := 0
	for _, m := range fs.mails {
		if strings.HasPrefix(m["subject"].(string), "Signed: ") {
			signed++
			if atts, _ := m["attachments"].([]any); len(atts) != 1 {
				t.Fatalf("signed copy without the PDF: %+v", m["attachments"])
			}
		}
	}
	if signed != 3 { // Bob, Ana and Alice's own copy
		t.Fatalf("signed copies %d", signed)
	}
	d, _ = a.st.GetDocument(ctx, alice, d.ID)
	f := parseFiled(d.Filed)
	if f.Documents == nil || f.Documents.ID != 501 || f.Files == nil || f.Files.Path != "/Contracts/NDA — Bob - signed.pdf" {
		t.Fatalf("filed %s", d.Filed)
	}
}

func TestPickersAndImport(t *testing.T) {
	a := newBE2App(t, nil)
	fs := &fakeSiblings{}
	srv := httptest.NewServer(fs.handler(t))
	t.Cleanup(srv.Close)
	// not connected yet: a picker says so instead of failing
	var pick struct {
		Connected bool             `json:"connected"`
		Items     []map[string]any `json:"items"`
		Error     string           `json:"error"`
	}
	if code := a.do(a.bob, "GET", "/api/v1/links/documents", nil, &pick); code != 200 || pick.Connected || pick.Error == "" {
		t.Fatalf("unconnected picker %d %+v", code, pick)
	}
	body := map[string]any{}
	for _, app := range []string{"documents", "files", "invoicing"} {
		body[app+"_mode"], body[app+"_url"], body[app+"_token"] = "direct", srv.URL, "t"
	}
	a.do(a.bob, "PUT", "/api/v1/settings", body, nil)
	if code := a.do(a.bob, "GET", "/api/v1/links/documents?q=lease", nil, &pick); code != 200 || !pick.Connected || len(pick.Items) != 1 || pick.Items[0]["title"] != "Lease" {
		t.Fatalf("documents picker %d %+v", code, pick)
	}
	if code := a.do(a.bob, "GET", "/api/v1/links/files?path=/In", nil, &pick); code != 200 || len(pick.Items) != 2 || pick.Items[0]["dir"] != true {
		t.Fatalf("files picker %d %+v", code, pick)
	}
	if code := a.do(a.bob, "GET", "/api/v1/links/invoicing", nil, &pick); code != 200 || len(pick.Items) != 1 || pick.Items[0]["number"] != "INV-9" {
		t.Fatalf("invoicing picker %d %+v", code, pick)
	}
	var doc map[string]any
	if code := a.do(a.bob, "POST", "/api/v1/documents/import", map[string]any{"app": "documents", "id": 3}, &doc); code != 201 || doc["title"] != "Lease 2027" || doc["status"] != "draft" {
		t.Fatalf("import from documents %d %v", code, doc["title"])
	}
	if code := a.do(a.bob, "POST", "/api/v1/documents/import", map[string]any{"app": "files", "path": "/In/b.pdf", "self_sign": true}, &doc); code != 201 || doc["title"] != "b" || doc["self_sign"] != true {
		t.Fatalf("import from files %d %v %v", code, doc["title"], doc["self_sign"])
	}
	var e map[string]any
	if code := a.do(a.bob, "POST", "/api/v1/documents/import", map[string]any{"app": "invoicing", "id": 9}, &e); code != 409 || !strings.Contains(e["error"].(string), "update Pocket Invoicing") {
		t.Fatalf("import from invoicing %d %v", code, e)
	}
	// people: who I sent to, accounts here
	var people []map[string]any
	a.do(a.bob, "GET", "/api/v1/people?q=ali", nil, &people)
	if len(people) != 1 || people[0]["email"] != "alice@example.com" || people[0]["source"] != "box" {
		t.Fatalf("people %+v", people)
	}
}
