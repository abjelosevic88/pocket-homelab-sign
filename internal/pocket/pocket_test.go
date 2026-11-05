package pocket

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Pocket Mail takes {from, to:[{name, addr}], subject, body_html, body_text, attachments:[{filename, mime, data}]}.
func TestSendMailShape(t *testing.T) {
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/send" || r.Header.Get("Authorization") != "Bearer tok" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"queued"}`))
	}))
	defer ts.Close()
	err := New(ts.URL, "tok", 5*time.Second).SendMail(context.Background(), Mail{To: []MailAddress{{Name: "Ana", Addr: "ana@example.com"}}, Subject: "Please sign: NDA",
		BodyHTML: "<p>x</p>", BodyText: "x", Attachments: []MailAttachment{{Filename: "a.pdf", MIME: "application/pdf", Data: "JVBERg=="}}})
	if err != nil {
		t.Fatal(err)
	}
	to := got["to"].([]any)[0].(map[string]any)
	if to["addr"] != "ana@example.com" || got["subject"] != "Please sign: NDA" || got["attachments"].([]any)[0].(map[string]any)["filename"] != "a.pdf" {
		t.Fatalf("sent %v", got)
	}
}

func TestDownloadAndForbidden(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/documents/3/download":
			if r.URL.Query().Get("original") != "1" {
				http.Error(w, "x", 400)
				return
			}
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("%PDF-1.7"))
		case "/api/v1/invoices/9/pdf":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"this Pocket Core link does not cover GET /api/v1/invoices/9/pdf"}`))
		case "/api/v1/fs/upload":
			b, _ := io.ReadAll(r.Body)
			_, _ = w.Write([]byte(`{"name":"x.pdf","path":"/Signed/x.pdf","size":` + itoa(len(b)) + `}`))
		}
	}))
	defer ts.Close()
	c := New(ts.URL, "tok", 5*time.Second)
	b, ct, err := c.DownloadDocument(context.Background(), 3, 1<<20)
	if err != nil || string(b) != "%PDF-1.7" || ct != "application/pdf" {
		t.Fatalf("download: %q %q %v", b, ct, err)
	}
	if _, err := c.InvoicePDF(context.Background(), 9, 1<<20); err == nil {
		t.Fatal("403 must be an error")
	} else if _, ok := err.(*Forbidden); !ok {
		t.Fatalf("want *Forbidden, got %T %v", err, err)
	}
	e, err := c.UploadFile(context.Background(), "", "/", "Signed/x.pdf", []byte("abc"))
	if err != nil || e.Path != "/Signed/x.pdf" || e.Size != 3 {
		t.Fatalf("upload: %+v %v", e, err)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
