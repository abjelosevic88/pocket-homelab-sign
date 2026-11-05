package mailer

import (
	"strings"
	"testing"
)

func TestBuildKeepsHTMLNextToAttachments(t *testing.T) {
	raw := string(Build("Ana <a@example.com>", Message{To: []string{"b@example.com"}, Subject: "Signed: Ugovor — Đorđe", Body: "text", HTML: "<p>html</p>",
		Attachments: []Attachment{{Filename: "Ugovor - signed.pdf", ContentType: "application/pdf", Data: []byte("%PDF-1.7")}}}))
	for _, want := range []string{"multipart/mixed", "multipart/alternative", "text/plain; charset=utf-8", "text/html; charset=utf-8",
		"application/pdf", "=?utf-8?q?Signed:_Ugovor_", "JVBERi0xLjc="} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q in\n%s", want, raw)
		}
	}
	plain := string(Build("a@example.com", Message{To: []string{"b@example.com"}, Subject: "Hi", Body: "only text"}))
	if strings.Contains(plain, "multipart") || !strings.Contains(plain, "text/plain") {
		t.Fatalf("plain:\n%s", plain)
	}
}

func TestNotConfigured(t *testing.T) {
	if err := Send(Config{}, Message{To: []string{"b@example.com"}}); err == nil {
		t.Fatal("sent without a server")
	}
	if err := Check(Config{Host: "x"}); err == nil {
		t.Fatal("checked without a from address")
	}
}
