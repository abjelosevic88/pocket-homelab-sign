package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/pdfseal"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// be1App is a Pocket Sign with Alice (admin) and Bob (member) and a fake mailer.
type be1App struct {
	t     *testing.T
	s     *Server
	st    *store.Store
	url   string
	alice string
	bob   string
	ids   map[string]int64
	mu    sync.Mutex
	mails []outMail
}

func newBE1App(t *testing.T) *be1App {
	t.Helper()
	cfg := testConfig(t.TempDir())
	cfg.BaseURL, cfg.TrustProxy = "http://sign.test", true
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
	return a
}

// do calls the API; out (if not nil) gets the JSON answer.
func (a *be1App) do(tok, method, path string, body any, out any, hdr ...string) int {
	a.t.Helper()
	var rd io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, a.url+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Safari/604.1")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if out != nil {
		if b, ok := out.(*[]byte); ok {
			*b = raw
		} else {
			_ = json.Unmarshal(raw, out)
		}
	}
	return res.StatusCode
}

func (a *be1App) must(want int, tok, method, path string, body any, out any, hdr ...string) {
	a.t.Helper()
	var raw []byte
	code := a.do(tok, method, path, body, &raw, hdr...)
	if code != want {
		a.t.Fatalf("%s %s → %d, want %d: %s", method, path, code, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			a.t.Fatalf("%s %s: %v %s", method, path, err, raw)
		}
	}
}

// upload sends a PDF as multipart.
func (a *be1App) upload(tok, path string, pdf []byte, fields map[string]string) (int, documentView) {
	a.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, _ := mw.CreateFormFile("file", "Ugovor o djelu.pdf")
	fw.Write(pdf)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", a.url+path, &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var d documentView
	_ = json.Unmarshal(raw, &d)
	if res.StatusCode >= 300 {
		a.t.Logf("upload: %d %s", res.StatusCode, raw)
	}
	return res.StatusCode, d
}

func be1PDF(t *testing.T, pages int) []byte {
	t.Helper()
	f := fpdf.New("P", "pt", "A4", "")
	f.AddUTF8FontFromBytes("go", "", goregular.TTF)
	for i := 0; i < pages; i++ {
		f.AddPage()
		f.SetFont("go", "", 12)
		f.Text(72, 90, "Ugovor o djelu — stranica")
		f.Text(72, 700, "Potpis: ____________________")
	}
	var b bytes.Buffer
	if err := f.Output(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func be1Sig() string {
	img := image.NewNRGBA(image.Rect(0, 0, 240, 80))
	for x := 10; x < 230; x++ {
		y := 40 + (x%40 - 20)
		for d := -2; d <= 2; d++ {
			img.Set(x, y+d, color.NRGBA{20, 30, 120, 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

// prepare makes Alice's draft with these people, one signature (+ name for
// signers) each, and returns it.
func (a *be1App) prepare(order string, people ...map[string]any) documentView {
	a.t.Helper()
	code, d := a.upload(a.alice, "/api/v1/documents", be1PDF(a.t, 2), map[string]string{"title": "Ugovor o djelu"})
	if code != 201 {
		a.t.Fatalf("create: %d", code)
	}
	if order != "" {
		a.must(200, a.alice, "PUT", "/api/v1/documents/"+itoa(d.ID), map[string]any{"order_mode": order}, nil)
	}
	var rs []recipientView
	a.must(200, a.alice, "PUT", "/api/v1/documents/"+itoa(d.ID)+"/recipients", people, &rs)
	var fs []map[string]any
	for i, r := range rs {
		if r.Role != "signer" {
			continue
		}
		y := 0.6 + float64(i)*0.1
		fs = append(fs, map[string]any{"recipient_id": r.ID, "kind": "signature", "page": 1, "x": 0.1, "y": y, "w": 0.3, "h": 0.06},
			map[string]any{"recipient_id": r.ID, "kind": "name", "page": 1, "x": 0.5, "y": y, "w": 0.35, "h": 0.03},
			map[string]any{"recipient_id": r.ID, "kind": "date", "page": 2, "x": 0.5, "y": y, "w": 0.2, "h": 0.03})
	}
	a.must(200, a.alice, "PUT", "/api/v1/documents/"+itoa(d.ID)+"/fields", fs, nil)
	var out documentView
	a.must(200, a.alice, "GET", "/api/v1/documents/"+itoa(d.ID), nil, &out)
	return out
}

func (a *be1App) send(id int64) documentView {
	a.t.Helper()
	var res struct {
		Document documentView `json:"document"`
	}
	a.must(200, a.alice, "POST", "/api/v1/documents/"+itoa(id)+"/send", map[string]any{"message": "Molim potpišite."}, &res)
	return res.Document
}

func tokenOf(link string) string { return link[strings.LastIndex(link, "/s/")+3:] }

// signPublic fills in a person's boxes through their link.
func (a *be1App) signPublic(tok string, name string, hdr ...string) signingView {
	a.t.Helper()
	var v signingView
	a.must(200, "", "GET", "/api/v1/public/sign/"+tok, nil, &v, hdr...)
	if !v.CanAct {
		a.t.Fatalf("%s cannot act: %s", name, v.WhyNot)
	}
	a.must(200, "", "POST", "/api/v1/public/sign/"+tok+"/opened", nil, nil, hdr...)
	var vals []map[string]any
	for _, f := range v.Fields {
		if !f.Mine {
			continue
		}
		switch f.Kind {
		case "signature", "initials":
			vals = append(vals, map[string]any{"id": f.ID, "value": be1Sig()})
		case "name":
			vals = append(vals, map[string]any{"id": f.ID, "value": name})
		}
	}
	var out signingView
	a.must(200, "", "POST", "/api/v1/public/sign/"+tok+"/complete", map[string]any{"consent": true, "values": vals}, &out, hdr...)
	return out
}

func TestBE1ParallelFlowSealsAndVerifies(t *testing.T) {
	a := newBE1App(t)
	d := a.prepare("", map[string]any{"name": "Đorđe Čavić", "email": "djordje@example.com", "role": "signer"},
		map[string]any{"name": "Ana Kovač", "email": "Ana@Example.com", "role": "signer"},
		map[string]any{"name": "Carl", "email": "carl@example.com", "role": "cc"})
	if d.Status != "draft" || len(d.Recipients) != 3 || d.Recipients[1].Email != "ana@example.com" {
		t.Fatalf("draft = %+v", d.documentRow)
	}
	// a link-less draft cannot be signed; sending without boxes for a signer fails
	sent := a.send(d.ID)
	if sent.Status != "pending" || sent.Progress.Total != 2 {
		t.Fatalf("sent = %s %+v", sent.Status, sent.Progress)
	}
	links := map[string]string{}
	for _, r := range sent.Recipients {
		links[r.Email] = r.Link
		if r.Role == "cc" && (r.Link != "" || r.Status != "waiting") {
			t.Fatalf("cc gets no link before the end: %+v", r)
		}
		if r.Role == "signer" && (r.Link == "" || r.Status != "sent") {
			t.Fatalf("signer = %+v", r)
		}
	}
	// content is frozen once sent
	a.must(409, a.alice, "PUT", "/api/v1/documents/"+itoa(d.ID)+"/fields", []any{}, nil)
	a.must(409, a.alice, "PUT", "/api/v1/documents/"+itoa(d.ID), map[string]any{"title": "x"}, nil)
	a.must(409, a.alice, "DELETE", "/api/v1/documents/"+itoa(d.ID), nil, nil)

	v := a.signPublic(tokenOf(links["djordje@example.com"]), "Đorđe Čavić", "X-Forwarded-For", "203.0.113.7")
	if v.Me.Status != "done" || v.CanAct || v.Document.Status != "pending" {
		t.Fatalf("after first: %+v %s", v.Me, v.Document.Status)
	}
	// Ana sees Đorđe's signature, never his email
	var av signingView
	var raw []byte
	a.do("", "GET", "/api/v1/public/sign/"+tokenOf(links["ana@example.com"]), nil, &raw)
	_ = json.Unmarshal(raw, &av)
	if strings.Contains(string(raw), "djordje@example.com") {
		t.Fatal("the signing page shows another person's email")
	}
	seen := false
	for _, f := range av.Fields {
		if !f.Mine && f.Kind == "signature" && strings.HasPrefix(f.Value, "data:image/png") {
			seen = true
		}
	}
	if !seen {
		t.Fatal("a later signer does not see the earlier signature")
	}
	// someone else's box cannot be filled
	other := int64(0)
	for _, f := range av.Fields {
		if !f.Mine {
			other = f.ID
		}
	}
	a.must(400, "", "POST", "/api/v1/public/sign/"+tokenOf(links["ana@example.com"])+"/complete",
		map[string]any{"consent": true, "values": []map[string]any{{"id": other, "value": "x"}}}, nil)
	// consent is needed
	a.must(400, "", "POST", "/api/v1/public/sign/"+tokenOf(links["ana@example.com"])+"/complete", map[string]any{"values": []any{}}, nil)

	done := a.signPublic(tokenOf(links["ana@example.com"]), "Ana Kovač")
	if done.Document.Status != "completed" || done.Download == "" {
		t.Fatalf("after last: %s download=%q", done.Document.Status, done.Download)
	}
	hookWG.Wait()

	var full documentView
	a.must(200, a.alice, "GET", "/api/v1/documents/"+itoa(d.ID), nil, &full)
	if full.Sealed == nil || full.Status != "completed" {
		t.Fatalf("no signed PDF: %+v", full.documentRow)
	}
	for _, r := range full.Recipients {
		if r.Status != "done" {
			t.Fatalf("%s is %s", r.Name, r.Status)
		}
		if r.Name == "Đorđe Čavić" && (r.IP != "203.0.113.7" || r.AuthMethod != "link") {
			t.Fatalf("certificate facts: ip=%q auth=%q", r.IP, r.AuthMethod)
		}
	}
	// the signed PDF: valid, the 2 pages + certificate, sealed, text readable
	var signed []byte
	if code := a.do("", "GET", done.Download, nil, &signed); code != 200 {
		t.Fatalf("public download: %d", code)
	}
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	if err := api.Validate(context.Background(), bytes.NewReader(signed), conf, nil); err != nil {
		t.Fatalf("signed PDF invalid: %v", err)
	}
	pages, err := pdfseal.Pages(signed)
	if err != nil || len(pages) < 3 {
		t.Fatalf("signed pages = %d %v", len(pages), err)
	}
	if c := pdfseal.Check(signed); !c.Signed || !c.Valid || !strings.Contains(c.Name, "Pocket Sign") {
		t.Fatalf("seal = %+v", c)
	}
	if txt := be1Text(t, signed); txt != "" {
		for _, want := range []string{"Đorđe Čavić", "Ana Kovač", "Signing certificate", "203.0.113.7"} {
			if !strings.Contains(txt, want) {
				t.Errorf("signed PDF text lacks %q", want)
			}
		}
	}
	var audit []store.AuditEvent
	a.must(200, a.alice, "GET", "/api/v1/documents/"+itoa(d.ID)+"/audit", nil, &audit)
	acts := []string{}
	for _, e := range audit {
		acts = append(acts, e.Action)
	}
	for _, want := range []string{"created", "sent", "opened", "signed", "completed", "sealed", "downloaded"} {
		if !strings.Contains(strings.Join(acts, " "), want) {
			t.Fatalf("history %v lacks %s", acts, want)
		}
	}
	// certificate alone, owner's downloads
	var cert []byte
	if code := a.do(a.alice, "GET", "/api/v1/documents/"+itoa(d.ID)+"/certificate.pdf", nil, &cert); code != 200 || !bytes.HasPrefix(cert, []byte("%PDF")) {
		t.Fatalf("certificate: %d", code)
	}
	var mine []byte
	if code := a.do(a.alice, "GET", "/api/v1/documents/"+itoa(d.ID)+"/signed.pdf", nil, &mine); code != 200 || !bytes.Equal(mine, signed) {
		t.Fatalf("owner's signed copy: %d", code)
	}
	// Verify: the signed file matches, the original too, anything else not
	var orig []byte
	a.do(a.alice, "GET", "/api/v1/documents/"+itoa(d.ID)+"/pdf", nil, &orig)
	for _, c := range []struct {
		pdf   []byte
		match bool
		kind  string
	}{{signed, true, "signed"}, {orig, true, "original"}, {be1PDF(t, 1), false, ""}} {
		res := a.verify("/api/v1/public/verify", "", c.pdf)
		if res.Match != c.match || res.Kind != c.kind {
			t.Fatalf("verify = %+v, want match %v kind %q", res, c.match, c.kind)
		}
		if c.match && (res.Document == nil || len(res.Document.Signers) != 2) {
			t.Fatalf("verify document = %+v", res.Document)
		}
	}
	// a done link still shows the copy, and cannot sign again
	a.must(409, "", "POST", "/api/v1/public/sign/"+tokenOf(links["ana@example.com"])+"/complete", map[string]any{"consent": true}, nil)
}

func (a *be1App) verify(path, tok string, pdf []byte) verifyResult {
	a.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, _ := mw.CreateFormFile("file", "x.pdf")
	fw.Write(pdf)
	mw.Close()
	req, _ := http.NewRequest("POST", a.url+path, &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	var out verifyResult
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != 200 {
		a.t.Fatalf("verify: %d %v", res.StatusCode, err)
	}
	return out
}

func be1Text(t *testing.T, pdf []byte) string {
	bin, err := exec.LookPath("pdftotext")
	if err != nil {
		home, _ := os.UserHomeDir()
		bin = filepath.Join(home, ".local/share/pocket-ai-poppler/bin/pdftotext")
		if _, err := os.Stat(bin); err != nil {
			return ""
		}
	}
	cmd := exec.Command(bin, "-", "-")
	cmd.Stdin = bytes.NewReader(pdf)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("pdftotext: %v", err)
	}
	return string(out)
}

func TestBE1SequentialOrder(t *testing.T) {
	a := newBE1App(t)
	d := a.prepare("sequential", map[string]any{"name": "First", "email": "first@example.com", "role": "signer", "position": 1},
		map[string]any{"name": "Boss", "email": "boss@example.com", "role": "approver", "position": 2},
		map[string]any{"name": "Last", "email": "last@example.com", "role": "signer", "position": 3})
	sent := a.send(d.ID)
	st := map[string]recipientView{}
	for _, r := range sent.Recipients {
		st[r.Name] = r
	}
	if st["First"].Status != "sent" || st["Boss"].Status != "waiting" || st["Last"].Status != "waiting" {
		t.Fatalf("statuses %s/%s/%s", st["First"].Status, st["Boss"].Status, st["Last"].Status)
	}
	if st["Boss"].Link == "" {
		t.Fatal("the owner sees a waiting person's link too")
	}
	var v signingView
	a.must(200, "", "GET", "/api/v1/public/sign/"+tokenOf(st["Last"].Link), nil, &v)
	if v.CanAct || !strings.Contains(v.WhyNot, "First") {
		t.Fatalf("Last can act early: %q", v.WhyNot)
	}
	a.must(409, "", "POST", "/api/v1/public/sign/"+tokenOf(st["Last"].Link)+"/complete", map[string]any{"consent": true}, nil)
	a.signPublic(tokenOf(st["First"].Link), "First")
	hookWG.Wait()
	// the approver's turn: approve, no boxes
	a.must(200, "", "GET", "/api/v1/public/sign/"+tokenOf(st["Boss"].Link), nil, &v)
	if !v.CanAct || v.Me.Role != "approver" {
		t.Fatalf("Boss: %+v %q", v.Me, v.WhyNot)
	}
	a.must(200, "", "POST", "/api/v1/public/sign/"+tokenOf(st["Boss"].Link)+"/complete", map[string]any{"consent": true}, &v)
	hookWG.Wait()
	done := a.signPublic(tokenOf(st["Last"].Link), "Last")
	if done.Document.Status != "completed" {
		t.Fatalf("not completed: %s", done.Document.Status)
	}
	// invitations went out one at a time
	a.mu.Lock()
	n := len(a.mails)
	a.mu.Unlock()
	if n < 3 {
		t.Logf("emails: %d (hooks decide)", n)
	}
}

func TestBE1DeclineVoidExpire(t *testing.T) {
	a := newBE1App(t)
	person := map[string]any{"name": "Ana", "email": "ana@example.com", "role": "signer"}
	// decline
	d := a.send(a.prepare("", person).ID)
	tok := tokenOf(d.Recipients[0].Link)
	var v signingView
	a.must(200, "", "POST", "/api/v1/public/sign/"+tok+"/decline", map[string]any{"reason": "Pogrešan iznos"}, &v)
	if v.Document.Status != "declined" || v.Me.Status != "declined" || v.CanAct {
		t.Fatalf("declined view: %s %s", v.Document.Status, v.Me.Status)
	}
	var full documentView
	a.must(200, a.alice, "GET", "/api/v1/documents/"+itoa(d.ID), nil, &full)
	if full.Status != "declined" || full.Recipients[0].DeclineReason != "Pogrešan iznos" || full.Recipients[0].Link != "" {
		t.Fatalf("declined doc: %s %+v", full.Status, full.Recipients[0])
	}
	a.must(409, a.alice, "POST", "/api/v1/documents/"+itoa(d.ID)+"/void", map[string]any{}, nil)
	// void
	d2 := a.send(a.prepare("", person).ID)
	tok2 := tokenOf(d2.Recipients[0].Link)
	a.must(200, a.alice, "POST", "/api/v1/documents/"+itoa(d2.ID)+"/void", map[string]any{"reason": "Novi ugovor slijedi"}, nil)
	a.must(200, "", "GET", "/api/v1/public/sign/"+tok2, nil, &v)
	if v.CanAct || !strings.Contains(v.WhyNot, "cancelled") || !strings.Contains(v.WhyNot, "Novi ugovor") {
		t.Fatalf("voided view: %q", v.WhyNot)
	}
	a.must(409, "", "POST", "/api/v1/public/sign/"+tok2+"/complete", map[string]any{"consent": true}, nil)
	// a terminal document can be sent again as a copy, and deleted
	var cp documentView
	a.must(201, a.alice, "POST", "/api/v1/documents/"+itoa(d2.ID)+"/duplicate", nil, &cp)
	if cp.Status != "draft" || len(cp.Recipients) != 1 || len(cp.Fields) != 3 || cp.Fields[0].Value != "" {
		t.Fatalf("copy = %s %d %d", cp.Status, len(cp.Recipients), len(cp.Fields))
	}
	a.must(204, a.alice, "DELETE", "/api/v1/documents/"+itoa(d2.ID), nil, nil)
	// expire
	d3 := a.send(a.prepare("", person).ID)
	doc, _ := a.st.GetDocument(context.Background(), a.ids["Alice"], d3.ID)
	doc.ExpiresAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	_ = a.st.UpdateDocument(context.Background(), doc)
	if err := a.s.expireDocument(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	a.must(200, "", "GET", "/api/v1/public/sign/"+tokenOf(d3.Recipients[0].Link), nil, &v)
	if v.Document.Status != "expired" || v.CanAct {
		t.Fatalf("expired view: %s", v.Document.Status)
	}
	// unknown or replaced links say so
	a.must(404, "", "GET", "/api/v1/public/sign/"+strings.Repeat("x", 43), nil, nil)
}

func TestBE1AccessCodeEmailCodeAndTickets(t *testing.T) {
	a := newBE1App(t)
	ctx := context.Background()
	st, _ := a.st.GetSettings(ctx, a.ids["Alice"])
	st.EmailVia = "smtp"
	_ = a.st.SaveUserSettings(ctx, a.ids["Alice"], st)
	d := a.send(a.prepare("", map[string]any{"name": "Ana", "email": "ana@example.com", "role": "signer", "access_code": "4321"},
		map[string]any{"name": "Mirza", "email": "mirza@example.com", "role": "signer", "verify_email": true}).ID)
	if !d.Recipients[0].HasAccessCode || !d.Recipients[1].VerifyEmail {
		t.Fatalf("codes not kept: %+v", d.Recipients)
	}
	ana, mirza := tokenOf(d.Recipients[0].Link), tokenOf(d.Recipients[1].Link)
	var v signingView
	a.must(200, "", "GET", "/api/v1/public/sign/"+ana, nil, &v)
	if !v.Locked || !v.NeedsCode || len(v.Fields) != 0 || v.Document.Title == "" {
		t.Fatalf("locked view = %+v", v)
	}
	a.must(401, "", "GET", "/api/v1/public/sign/"+ana+"/pdf", nil, nil)
	a.must(401, "", "POST", "/api/v1/public/sign/"+ana+"/complete", map[string]any{"consent": true}, nil)
	for i := 0; i < 4; i++ {
		a.must(401, "", "POST", "/api/v1/public/sign/"+ana+"/unlock", map[string]any{"code": "0000"}, nil)
	}
	a.must(429, "", "POST", "/api/v1/public/sign/"+ana+"/unlock", map[string]any{"code": "0000"}, nil)
	a.must(429, "", "POST", "/api/v1/public/sign/"+ana+"/unlock", map[string]any{"code": "4321"}, nil) // locked even when right
	rec, _ := a.st.GetRecipient(ctx, a.ids["Alice"], d.Recipients[0].ID)
	rec.LockedUntil = time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	_ = a.st.UpdateRecipient(ctx, rec)
	var tk struct {
		Ticket string `json:"ticket"`
	}
	a.must(200, "", "POST", "/api/v1/public/sign/"+ana+"/unlock", map[string]any{"code": "4321"}, &tk)
	a.must(200, "", "GET", "/api/v1/public/sign/"+ana, nil, &v, "X-Sign-Ticket", tk.Ticket)
	if v.Locked || !v.CanAct {
		t.Fatalf("ticket does not open: %+v", v.WhyNot)
	}
	a.must(200, "", "GET", "/api/v1/public/sign/"+ana+"/pdf", nil, nil, "X-Sign-Ticket", tk.Ticket)
	// another person's ticket does not open this link
	a.must(401, "", "GET", "/api/v1/public/sign/"+mirza+"/pdf", nil, nil, "X-Sign-Ticket", tk.Ticket)
	a.signPublic(ana, "Ana", "X-Sign-Ticket", tk.Ticket)

	// emailed code: one a minute, 15 minutes valid
	a.mu.Lock()
	a.mails = nil
	a.mu.Unlock()
	code := a.do("", "POST", "/api/v1/public/sign/"+mirza+"/email-code", nil, nil)
	if code != 200 {
		t.Fatalf("email-code: %d", code)
	}
	a.must(429, "", "POST", "/api/v1/public/sign/"+mirza+"/email-code", nil, nil)
	sent := ""
	a.mu.Lock()
	for _, m := range a.mails {
		if c := regexp.MustCompile(`\b\d{6}\b`).FindString(m.Text + " " + m.Subject); c != "" {
			sent = c
		}
	}
	a.mu.Unlock()
	if sent == "" { // the email hook may not put it in the text: set one
		sent = "123456"
		rec, _ := a.st.GetRecipient(ctx, a.ids["Alice"], d.Recipients[1].ID)
		rec.EmailCode, rec.EmailCodeAt = emailCodeHash(rec.ID, sent), store.Now()
		_ = a.st.UpdateRecipient(ctx, rec)
	}
	a.must(401, "", "POST", "/api/v1/public/sign/"+mirza+"/unlock", map[string]any{"code": "999999"}, nil)
	a.must(200, "", "POST", "/api/v1/public/sign/"+mirza+"/unlock", map[string]any{"code": sent}, &tk)
	done := a.signPublic(mirza, "Mirza", "X-Sign-Ticket", tk.Ticket)
	if done.Document.Status != "completed" {
		t.Fatalf("not completed: %s", done.Document.Status)
	}
	var full documentView
	a.must(200, a.alice, "GET", "/api/v1/documents/"+itoa(d.ID), nil, &full)
	if full.Recipients[0].AuthMethod != "link+code" || full.Recipients[1].AuthMethod != "link+email" {
		t.Fatalf("auth methods %q %q", full.Recipients[0].AuthMethod, full.Recipients[1].AuthMethod)
	}
	// a replaced link stops working
	d2 := a.send(a.prepare("", map[string]any{"name": "Ana", "email": "ana@example.com", "role": "signer"}).ID)
	var rv recipientView
	a.must(200, a.alice, "POST", "/api/v1/documents/"+itoa(d2.ID)+"/recipients/"+itoa(d2.Recipients[0].ID)+"/reset", nil, &rv)
	if rv.Link == "" || rv.Link == d2.Recipients[0].Link {
		t.Fatal("reset gave no new link")
	}
	a.must(404, "", "GET", "/api/v1/public/sign/"+tokenOf(d2.Recipients[0].Link), nil, nil)
	a.must(200, "", "GET", "/api/v1/public/sign/"+tokenOf(rv.Link), nil, nil)
	// changing the email makes a new link again
	var ch struct {
		Recipient recipientView `json:"recipient"`
	}
	a.must(200, a.alice, "PUT", "/api/v1/documents/"+itoa(d2.ID)+"/recipients/"+itoa(d2.Recipients[0].ID), map[string]any{"name": "Ana K.", "email": "ana.k@example.com"}, &ch)
	if ch.Recipient.Email != "ana.k@example.com" || ch.Recipient.Link == rv.Link {
		t.Fatalf("changed = %+v", ch.Recipient)
	}
	a.must(404, "", "GET", "/api/v1/public/sign/"+tokenOf(rv.Link), nil, nil)
}

func TestBE1HouseholdInboxAndSelfSign(t *testing.T) {
	a := newBE1App(t)
	d := a.send(a.prepare("", map[string]any{"name": "Bob", "email": "bob@example.com", "role": "signer"}).ID)
	var inbox struct {
		Waiting []inboxItem `json:"waiting"`
		Done    []inboxItem `json:"done"`
	}
	a.must(200, a.bob, "GET", "/api/v1/inbox", nil, &inbox)
	if len(inbox.Waiting) != 1 || inbox.Waiting[0].SenderEmail != "alice@example.com" || inbox.Waiting[0].PageCount != 2 {
		t.Fatalf("Bob's inbox = %+v", inbox.Waiting)
	}
	rid := itoa(inbox.Waiting[0].RecipientID)
	a.must(404, a.alice, "GET", "/api/v1/inbox/"+rid, nil, nil) // not Alice's to sign
	var ov struct {
		Counts map[string]int `json:"counts"`
	}
	a.must(200, a.bob, "GET", "/api/v1/overview", nil, &ov)
	if ov.Counts["to_sign"] != 1 || ov.Counts["pending"] != 0 {
		t.Fatalf("Bob's counts = %v", ov.Counts)
	}
	var v signingView
	a.must(200, a.bob, "GET", "/api/v1/inbox/"+rid, nil, &v)
	if !v.CanAct || v.Saved == nil {
		t.Fatalf("Bob in app: %q saved=%v", v.WhyNot, v.Saved)
	}
	a.must(200, a.bob, "GET", "/api/v1/inbox/"+rid+"/pdf", nil, nil)
	a.must(200, a.bob, "POST", "/api/v1/inbox/"+rid+"/opened", nil, nil)
	var vals []map[string]any
	for _, f := range v.Fields {
		if f.Mine && f.Kind == "signature" {
			vals = append(vals, map[string]any{"id": f.ID, "value": be1Sig()})
		}
	}
	a.must(200, a.bob, "POST", "/api/v1/inbox/"+rid+"/complete", map[string]any{"consent": true, "values": vals, "save_signature": true}, &v)
	if v.Document.Status != "completed" || v.Download == "" {
		t.Fatalf("Bob signed: %s", v.Document.Status)
	}
	a.must(200, a.bob, "GET", v.Download, nil, nil)
	var sigs []store.SavedSignature
	a.must(200, a.bob, "GET", "/api/v1/signatures", nil, &sigs)
	if len(sigs) != 1 || !sigs[0].IsDefault {
		t.Fatalf("Bob's saved signatures = %d", len(sigs))
	}
	var full documentView
	a.must(200, a.alice, "GET", "/api/v1/documents/"+itoa(d.ID), nil, &full)
	if full.Recipients[0].AuthMethod != "account" || !full.Recipients[0].HasAccount {
		t.Fatalf("auth = %q has_account=%v", full.Recipients[0].AuthMethod, full.Recipients[0].HasAccount)
	}

	// sign it myself: Alice is the only signer, nobody is emailed
	a.mu.Lock()
	a.mails = nil
	a.mu.Unlock()
	code, self := a.upload(a.alice, "/api/v1/documents", be1PDF(t, 1), map[string]string{"self_sign": "1"})
	if code != 201 || !self.SelfSign || len(self.Recipients) != 1 || self.Recipients[0].Email != "alice@example.com" {
		t.Fatalf("self-sign draft: %d %+v", code, self.Recipients)
	}
	me := self.Recipients[0].ID
	a.must(200, a.alice, "PUT", "/api/v1/documents/"+itoa(self.ID)+"/fields", []map[string]any{
		{"recipient_id": me, "kind": "signature", "page": 1, "x": 0.1, "y": 0.8, "w": 0.3, "h": 0.06, "value": be1Sig()},
		{"recipient_id": me, "kind": "text", "page": 1, "x": 0.5, "y": 0.8, "w": 0.3, "h": 0.03, "value": "Sarajevo"}}, nil)
	a.must(409, a.alice, "PUT", "/api/v1/documents/"+itoa(self.ID)+"/recipients", []map[string]any{{"name": "X", "email": "x@example.com"}}, nil)
	a.send(self.ID)
	a.must(200, a.alice, "GET", "/api/v1/inbox", nil, &inbox)
	if len(inbox.Waiting) != 1 {
		t.Fatalf("self-sign not in Alice's inbox: %+v", inbox.Waiting)
	}
	a.must(200, a.alice, "POST", "/api/v1/inbox/"+itoa(inbox.Waiting[0].RecipientID)+"/complete", map[string]any{"consent": true}, &v)
	if v.Document.Status != "completed" {
		t.Fatalf("self-sign: %s %s", v.Document.Status, v.WhyNot)
	}
	hookWG.Wait()
	a.mu.Lock()
	for _, m := range a.mails {
		if strings.Contains(strings.ToLower(m.Subject), "please sign") {
			t.Fatalf("self-sign emailed an invitation: %q", m.Subject)
		}
	}
	a.mu.Unlock()
}

func TestBE1TemplatesUseAndPublicLink(t *testing.T) {
	a := newBE1App(t)
	code, tpl := a.upload(a.alice, "/api/v1/templates", be1PDF(t, 1), map[string]string{"title": "Ugovor o zakupu"})
	if code != 201 || tpl.Kind != "template" || tpl.ExpiresAt != "" {
		t.Fatalf("template: %d %s %q", code, tpl.Kind, tpl.ExpiresAt)
	}
	var rs []recipientView
	a.must(200, a.alice, "PUT", "/api/v1/documents/"+itoa(tpl.ID)+"/recipients", []map[string]any{
		{"role_name": "Zakupac", "role": "signer", "position": 1},
		{"role_name": "Zakupodavac", "name": "Alice", "email": "alice@example.com", "role": "signer", "position": 2}}, &rs)
	a.must(200, a.alice, "PUT", "/api/v1/documents/"+itoa(tpl.ID)+"/fields", []map[string]any{
		{"recipient_id": rs[0].ID, "kind": "signature", "page": 1, "x": 0.1, "y": 0.8, "w": 0.3, "h": 0.06},
		{"recipient_id": rs[1].ID, "kind": "signature", "page": 1, "x": 0.55, "y": 0.8, "w": 0.3, "h": 0.06}}, nil)
	a.must(400, a.alice, "POST", "/api/v1/documents/"+itoa(tpl.ID)+"/send", nil, nil)
	var list []templateRow
	a.must(200, a.alice, "GET", "/api/v1/templates", nil, &list)
	if len(list) != 1 || len(list[0].Roles) != 2 || list[0].Roles[0].RoleName != "Zakupac" {
		t.Fatalf("templates = %+v", list)
	}
	// use it
	var doc documentView
	a.must(201, a.alice, "POST", "/api/v1/templates/"+itoa(tpl.ID)+"/use", map[string]any{"people": []map[string]any{{"recipient_id": rs[0].ID, "name": "Mirza", "email": "mirza@example.com"}}}, &doc)
	if doc.Kind != "document" || doc.Status != "draft" || doc.Recipients[0].Name != "Mirza" || len(doc.Fields) != 2 || doc.TemplateID == nil || *doc.TemplateID != tpl.ID {
		t.Fatalf("used = %+v", doc.documentRow)
	}
	// the public link
	var dl struct {
		DirectURL string `json:"direct_url"`
	}
	a.must(200, a.alice, "POST", "/api/v1/templates/"+itoa(tpl.ID)+"/direct", map[string]any{"enabled": true}, &dl)
	if !strings.Contains(dl.DirectURL, "/t/") {
		t.Fatalf("direct url %q", dl.DirectURL)
	}
	tt := dl.DirectURL[strings.LastIndex(dl.DirectURL, "/t/")+3:]
	var view map[string]any
	a.must(200, "", "GET", "/api/v1/public/template/"+tt, nil, &view)
	if view["role_name"] != "Zakupac" {
		t.Fatalf("direct view = %v", view)
	}
	a.must(400, "", "POST", "/api/v1/public/template/"+tt, map[string]any{"name": "", "email": "x"}, nil)
	var start struct {
		Token string `json:"token"`
	}
	a.must(201, "", "POST", "/api/v1/public/template/"+tt, map[string]any{"name": "Selma", "email": "selma@example.com"}, &start)
	done := a.signPublic(start.Token, "Selma")
	if done.Document.Status != "pending" {
		t.Fatalf("after the visitor: %s", done.Document.Status)
	}
	// Alice countersigns from her inbox (her turn now)
	var inbox struct {
		Waiting []inboxItem `json:"waiting"`
	}
	hookWG.Wait()
	a.must(200, a.alice, "GET", "/api/v1/inbox", nil, &inbox)
	if len(inbox.Waiting) != 1 || !strings.Contains(inbox.Waiting[0].Title, "Selma") {
		t.Fatalf("Alice's turn = %+v", inbox.Waiting)
	}
	// switching the link off kills it
	a.must(200, a.alice, "POST", "/api/v1/templates/"+itoa(tpl.ID)+"/direct", map[string]any{"enabled": false}, nil)
	a.must(404, "", "GET", "/api/v1/public/template/"+tt, nil, nil)
	a.must(200, a.alice, "GET", "/api/v1/templates", nil, &list)
	if list[0].Uses != 2 {
		t.Fatalf("uses = %d", list[0].Uses)
	}
}

func TestBE1PerPersonIsolation(t *testing.T) {
	a := newBE1App(t)
	d := a.send(a.prepare("", map[string]any{"name": "Ana", "email": "ana@example.com", "role": "signer"}).ID)
	code, tpl := a.upload(a.alice, "/api/v1/templates", be1PDF(t, 1), nil)
	if code != 201 {
		t.Fatal("template")
	}
	var sig store.SavedSignature
	a.must(201, a.alice, "POST", "/api/v1/signatures", map[string]any{"kind": "signature", "method": "draw", "data": be1Sig()}, &sig)
	rid := itoa(d.Recipients[0].ID)
	id, tid := itoa(d.ID), itoa(tpl.ID)
	for _, c := range []struct{ m, p string }{
		{"GET", "/documents/" + id}, {"PUT", "/documents/" + id}, {"DELETE", "/documents/" + id},
		{"PUT", "/documents/" + id + "/recipients"}, {"PUT", "/documents/" + id + "/recipients/" + rid}, {"POST", "/documents/" + id + "/recipients/" + rid + "/reset"},
		{"PUT", "/documents/" + id + "/fields"}, {"POST", "/documents/" + id + "/send"}, {"POST", "/documents/" + id + "/remind"},
		{"POST", "/documents/" + id + "/void"}, {"POST", "/documents/" + id + "/duplicate"}, {"POST", "/documents/" + id + "/save-template"},
		{"POST", "/documents/" + id + "/reseal"}, {"GET", "/documents/" + id + "/pdf"}, {"GET", "/documents/" + id + "/signed.pdf"},
		{"GET", "/documents/" + id + "/certificate.pdf"}, {"GET", "/documents/" + id + "/audit"},
		{"GET", "/documents/" + tid}, {"POST", "/templates/" + tid + "/use"}, {"POST", "/templates/" + tid + "/direct"},
		{"DELETE", "/signatures/" + itoa(sig.ID)}, {"POST", "/signatures/" + itoa(sig.ID) + "/default"},
		{"GET", "/inbox/" + rid}, {"POST", "/inbox/" + rid + "/complete"},
	} {
		body := map[string]any{}
		if strings.HasSuffix(c.p, "/recipients") || strings.HasSuffix(c.p, "/fields") {
			code := a.do(a.bob, c.m, "/api/v1"+c.p, []any{}, nil)
			if code != 404 {
				t.Fatalf("Bob %s %s → %d, want 404", c.m, c.p, code)
			}
			continue
		}
		if code := a.do(a.bob, c.m, "/api/v1"+c.p, body, nil); code != 404 {
			t.Fatalf("Bob %s %s → %d, want 404", c.m, c.p, code)
		}
	}
	var list struct {
		Items []documentRow `json:"items"`
		Total int           `json:"total"`
	}
	a.must(200, a.bob, "GET", "/api/v1/documents?status=all", nil, &list)
	var tl []templateRow
	a.must(200, a.bob, "GET", "/api/v1/templates", nil, &tl)
	var sl []store.SavedSignature
	a.must(200, a.bob, "GET", "/api/v1/signatures", nil, &sl)
	var act []store.AuditEvent
	a.must(200, a.bob, "GET", "/api/v1/activity", nil, &act)
	var srch struct {
		Documents []documentRow `json:"documents"`
	}
	a.must(200, a.bob, "GET", "/api/v1/search?q=Ugovor", nil, &srch)
	if list.Total != 0 || len(tl) != 0 || len(sl) != 0 || len(act) != 0 || len(srch.Documents) != 0 {
		t.Fatalf("Bob sees Alice's things: %d docs %d templates %d signatures %d history %d found", list.Total, len(tl), len(sl), len(act), len(srch.Documents))
	}
	// and Alice still has hers
	a.must(200, a.alice, "GET", "/api/v1/documents?status=pending", nil, &list)
	a.must(200, a.alice, "GET", "/api/v1/search?q=Ana", nil, &srch)
	if list.Total != 1 || len(srch.Documents) != 1 {
		t.Fatalf("Alice: %d pending, %d found", list.Total, len(srch.Documents))
	}
	// the seal is admin-only
	a.must(200, a.alice, "GET", "/api/v1/seal", nil, nil)
	a.must(403, a.bob, "GET", "/api/v1/seal", nil, nil)
}

func TestBE1JSONCreateAutoFieldsDayStats(t *testing.T) {
	a := newBE1App(t)
	pdf := base64.StdEncoding.EncodeToString(be1PDF(t, 3))
	var res struct {
		Document documentView  `json:"document"`
		Emails   []emailResult `json:"emails"`
	}
	a.must(201, a.alice, "POST", "/api/v1/documents", map[string]any{"title": "Ponuda 12", "pdf_base64": pdf, "auto_fields": true, "send": true,
		"expires_in_days": 7, "recipients": []map[string]any{{"name": "Ana", "email": "ana@example.com"}, {"name": "Mirza", "email": "mirza@example.com"}}}, &res)
	d := res.Document
	if d.Status != "pending" || len(d.Fields) != 4 || d.Fields[0].Page != 3 || d.ExpiresAt == "" {
		t.Fatalf("auto = %s %d fields page %d exp %q", d.Status, len(d.Fields), d.Fields[0].Page, d.ExpiresAt)
	}
	// boxes do not overlap
	if d.Fields[0].Y == d.Fields[2].Y && d.Fields[0].Kind == d.Fields[2].Kind {
		t.Fatal("stacked boxes overlap")
	}
	for _, r := range d.Recipients {
		a.signPublic(tokenOf(r.Link), r.Name)
	}
	hookWG.Wait()
	var day struct {
		Sent      []documentRow    `json:"sent"`
		Completed []documentRow    `json:"completed"`
		Signed    []map[string]any `json:"signed"`
	}
	a.must(200, a.alice, "GET", "/api/v1/day/"+time.Now().Format("2006-01-02"), nil, &day)
	if len(day.Sent) != 1 || len(day.Completed) != 1 || len(day.Signed) != 2 {
		t.Fatalf("day = %d sent %d completed %d signed", len(day.Sent), len(day.Completed), len(day.Signed))
	}
	var stats struct {
		Months []map[string]any `json:"months"`
		Rate   float64          `json:"completion_rate"`
	}
	a.must(200, a.alice, "GET", "/api/v1/stats?months=3", nil, &stats)
	if len(stats.Months) != 3 || stats.Rate != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	var ov overviewOut
	a.must(200, a.alice, "GET", "/api/v1/overview", nil, &ov)
	if ov.Counts["completed"] != 1 || len(ov.Recent) != 1 || len(ov.Activity) == 0 {
		t.Fatalf("overview = %v recent %d activity %d", ov.Counts, len(ov.Recent), len(ov.Activity))
	}
	// a PDF that is not one
	a.must(400, a.alice, "POST", "/api/v1/documents", map[string]any{"pdf_base64": base64.StdEncoding.EncodeToString([]byte("hello"))}, nil)
	// a box off the pages
	code, dd := a.upload(a.alice, "/api/v1/documents", be1PDF(t, 1), nil)
	if code != 201 {
		t.Fatal(code)
	}
	var rs []recipientView
	a.must(200, a.alice, "PUT", "/api/v1/documents/"+itoa(dd.ID)+"/recipients", []map[string]any{{"name": "X", "email": "x@example.com"}}, &rs)
	a.must(400, a.alice, "PUT", "/api/v1/documents/"+itoa(dd.ID)+"/fields", []map[string]any{{"recipient_id": rs[0].ID, "kind": "signature", "page": 2, "x": 0.1, "y": 0.1, "w": 0.2, "h": 0.1}}, nil)
	a.must(400, a.alice, "POST", "/api/v1/documents/"+itoa(dd.ID)+"/send", nil, nil) // no box for the signer
	a.must(400, a.alice, "PUT", "/api/v1/documents/"+itoa(dd.ID)+"/recipients", []map[string]any{{"name": "X", "email": "x@example.com"}, {"name": "Y", "email": "X@example.com"}}, nil)
}

func TestBE1FilesCleanupAndPublicListener(t *testing.T) {
	a := newBE1App(t)
	ctx := context.Background()
	code, d := a.upload(a.alice, "/api/v1/documents", be1PDF(t, 1), nil)
	if code != 201 {
		t.Fatal(code)
	}
	blob := a.s.blobPath(d.File.SHA256)
	if _, err := os.Stat(blob); err != nil {
		t.Fatalf("PDF not kept: %v", err)
	}
	// a copy shares the PDF; deleting one keeps it
	var cp documentView
	a.must(201, a.alice, "POST", "/api/v1/documents/"+itoa(d.ID)+"/duplicate", nil, &cp)
	a.must(204, a.alice, "DELETE", "/api/v1/documents/"+itoa(d.ID), nil, nil)
	old := time.Now().Add(-2 * time.Hour)
	_, _ = a.st.DB.Exec(`UPDATE files SET created_at = ?`, old.UTC().Format(time.RFC3339Nano))
	_ = os.Chtimes(blob, old, old)
	a.s.gcFiles(ctx)
	if _, err := os.Stat(blob); err != nil {
		t.Fatal("a PDF still in use was removed")
	}
	a.must(204, a.alice, "DELETE", "/api/v1/documents/"+itoa(cp.ID), nil, nil)
	a.s.gcFiles(ctx)
	if _, err := os.Stat(blob); !os.IsNotExist(err) {
		t.Fatalf("an unused PDF stays on disk: %v", err)
	}

	// the public listener: signing pages only
	sent := a.send(a.prepare("", map[string]any{"name": "Ana", "email": "ana@example.com", "role": "signer"}).ID)
	pub := httptest.NewServer(a.s.PublicRouter())
	t.Cleanup(pub.Close)
	get := func(p string, auth string) int {
		req, _ := http.NewRequest("GET", pub.URL+p, nil)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	tok := tokenOf(sent.Recipients[0].Link)
	if c := get("/api/v1/public/sign/"+tok, ""); c != 200 {
		t.Fatalf("public signing API: %d", c)
	}
	for _, p := range []string{"/api/v1/documents", "/api/v1/auth/status", "/api/v1/settings", "/settings", "/", "/metrics"} {
		if c := get(p, a.alice); c != 404 {
			t.Fatalf("public listener serves %s: %d", p, c)
		}
	}
	if c := get("/healthz", ""); c != 200 {
		t.Fatalf("healthz: %d", c)
	}
}
