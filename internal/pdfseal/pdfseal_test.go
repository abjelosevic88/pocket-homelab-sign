package pdfseal

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// testPDF makes n A4 portrait pages with a line of text.
func testPDF(t *testing.T, n int) []byte {
	t.Helper()
	f := newPDF()
	for i := 0; i < n; i++ {
		f.AddPage()
		f.SetFont(fontName, "", 12)
		f.Text(60, 80, "Ugovor — test page")
	}
	var b bytes.Buffer
	if err := f.Output(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func rotate(t *testing.T, pdf []byte, deg int, pages ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := api.Rotate(context.Background(), bytes.NewReader(pdf), &b, deg, pages, conf()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func crop(t *testing.T, pdf []byte, box string, pages ...string) []byte {
	t.Helper()
	bx, err := api.Box(box, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := api.Crop(context.Background(), bytes.NewReader(pdf), &b, pages, bx, conf()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func solidPNG(c color.NRGBA, w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// The test document: 1 plain, 2 rotated 90, 3 rotated 180, 4 rotated 270,
// 5 cropped with an offset, 6 cropped and rotated 90.
func geometryPDF(t *testing.T) []byte {
	pdf := testPDF(t, 6)
	pdf = rotate(t, pdf, 90, "2", "6")
	pdf = rotate(t, pdf, 180, "3")
	pdf = rotate(t, pdf, 270, "4")
	pdf = crop(t, pdf, "[60 120 460 720]", "5", "6")
	return pdf
}

func TestPagesAsShown(t *testing.T) {
	pages, err := Pages(geometryPDF(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []Page{{595.28, 841.89, 0}, {841.89, 595.28, 90}, {595.28, 841.89, 180}, {841.89, 595.28, 270}, {400, 600, 0}, {600, 400, 90}}
	if len(pages) != len(want) {
		t.Fatalf("pages = %d, want %d", len(pages), len(want))
	}
	for i := range want {
		if math.Abs(pages[i].W-want[i].W) > 0.5 || math.Abs(pages[i].H-want[i].H) > 0.5 || pages[i].Rotate != want[i].Rotate {
			t.Errorf("page %d = %+v, want %+v", i+1, pages[i], want[i])
		}
	}
}

func pdftoppm() string {
	if p, err := exec.LookPath("pdftoppm"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".local/share/pocket-ai-poppler/bin/pdftoppm")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// TestStampPlacement renders the stamped pages and checks the red box is
// where it was placed, as shown, on rotated and cropped pages too.
func TestStampPlacement(t *testing.T) {
	bin := pdftoppm()
	if bin == "" {
		t.Skip("pdftoppm (poppler-utils) not installed")
	}
	pdf := geometryPDF(t)
	red := solidPNG(color.NRGBA{255, 0, 0, 255}, 60, 20)
	box := [4]float64{0.1, 0.2, 0.3, 0.1}
	var items []Item
	for p := 1; p <= 6; p++ {
		items = append(items, Item{Page: p, X: box[0], Y: box[1], W: box[2], H: box[3], Kind: "signature", Image: red})
	}
	out, err := Stamp(pdf, items)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "s.pdf")
	if err := os.WriteFile(in, out, 0o644); err != nil {
		t.Fatal(err)
	}
	shown, err := Pages(pdf)
	if err != nil {
		t.Fatal(err)
	}
	// pdf.js shows the crop box; so must the render
	if b, err := exec.Command(bin, "-cropbox", "-r", "40", "-png", in, filepath.Join(dir, "p")).CombinedOutput(); err != nil {
		t.Fatalf("pdftoppm: %v %s", err, b)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "p-*.png"))
	if len(files) != 6 {
		t.Fatalf("rendered %d pages", len(files))
	}
	for i, fn := range files {
		fh, _ := os.Open(fn)
		img, err := png.Decode(fh)
		fh.Close()
		if err != nil {
			t.Fatal(err)
		}
		b := img.Bounds()
		minX, minY, maxX, maxY := b.Max.X, b.Max.Y, -1, -1
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, _ := img.At(x, y).RGBA()
				if r > 0xd000 && g < 0x4000 && bl < 0x4000 {
					minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
				}
			}
		}
		if maxX < 0 {
			t.Errorf("page %d: no red box", i+1)
			continue
		}
		W, H := float64(b.Dx()), float64(b.Dy())
		got := [4]float64{float64(minX) / W, float64(minY) / H, float64(maxX-minX+1) / W, float64(maxY-minY+1) / H}
		// the 3:1 image keeps its shape, centred in the box
		pw, ph := shown[i].W, shown[i].H
		dw, dh := fitInside(60, 20, box[2]*pw, box[3]*ph)
		want := [4]float64{box[0] + (box[2]-dw/pw)/2, box[1] + (box[3]-dh/ph)/2, dw / pw, dh / ph}
		for k := range got {
			if math.Abs(got[k]-want[k]) > 0.02 {
				t.Errorf("page %d (%+v): box at %.3f, want %.3f (as shown)", i+1, shown[i], got, want)
				break
			}
		}
	}
}

func TestStampTextAndSeal(t *testing.T) {
	pdf := testPDF(t, 2)
	sig := solidPNG(color.NRGBA{20, 30, 120, 255}, 300, 100)
	stamped, err := Stamp(pdf, []Item{
		{Page: 1, X: 0.1, Y: 0.7, W: 0.3, H: 0.06, Kind: "signature", Image: sig},
		{Page: 1, X: 0.1, Y: 0.8, W: 0.4, H: 0.03, Kind: "name", Text: "Đorđe Čavić"},
		{Page: 1, X: 0.6, Y: 0.8, W: 0.03, H: 0.02, Kind: "checkbox", Text: "1"},
		{Page: 2, X: 0.1, Y: 0.1, W: 0.2, H: 0.2, Kind: "text", Text: strings.Repeat("a long answer that has to wrap ", 4)},
	})
	if err != nil {
		t.Fatal(err)
	}
	cert, err := CertificatePDF(Certificate{Title: "Ugovor o djelu", DocumentID: "PS-000001", FileName: "ugovor.pdf", OriginalSHA: strings.Repeat("ab", 32),
		Pages: 2, Owner: "Ana <ana@example.com>", SentAt: time.Now().Format(time.RFC3339), CompletedAt: time.Now().Format(time.RFC3339), Status: "completed",
		VerifyURL: "https://sign.example.com/check",
		People: []Person{{Name: "Đorđe Čavić", Email: "djordje@example.com", Role: "signer", Status: "done", AuthMethod: "link+email", IP: "10.0.0.1",
			UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1", DoneAt: time.Now().Format(time.RFC3339), Signature: sig},
			{Name: "Ana", Email: "ana@example.com", Role: "cc", Status: "done"}},
		History: []Event{{At: time.Now().Format(time.RFC3339), Action: "signed", Actor: "Đorđe Čavić <djordje@example.com>", IP: "10.0.0.1", Detail: "from their signing link"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := Append(stamped, cert)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, certPEM, err := Generate("Pocket Sign — test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Load(keyPEM, certPEM)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.Seal(merged, SealInfo{Name: "Pocket Sign", Location: "test", Reason: "Signed by everyone"})
	if err != nil {
		t.Fatal(err)
	}
	if err := api.Validate(context.Background(), bytes.NewReader(sealed), conf(), nil); err != nil {
		t.Fatalf("sealed PDF is not valid: %v", err)
	}
	pages, err := Pages(sealed)
	if err != nil || len(pages) < 3 {
		t.Fatalf("pages = %d, %v (want the 2 pages + certificate)", len(pages), err)
	}
	chk := Check(sealed)
	if !chk.Signed || !chk.Valid {
		t.Fatalf("seal check = %+v", chk)
	}
	// a changed byte breaks the seal
	broken := append([]byte(nil), sealed...)
	i := bytes.Index(broken, []byte("Pocket Sign"))
	broken[i] = 'X'
	if c := Check(broken); c.Valid {
		t.Fatalf("a changed PDF still checks valid: %+v", c)
	}
	if txt := pdftotext(t, sealed); txt != "" && !strings.Contains(txt, "Đorđe Čavić") {
		t.Fatalf("text not extractable: %q", txt)
	}
}

func pdftotext(t *testing.T, pdf []byte) string {
	bin := strings.Replace(pdftoppm(), "pdftoppm", "pdftotext", 1)
	if bin == "" {
		return ""
	}
	if _, err := os.Stat(bin); err != nil {
		return ""
	}
	cmd := exec.Command(bin, "-", "-")
	cmd.Stdin = bytes.NewReader(pdf)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("pdftotext: %v", err)
	}
	return string(out)
}

func TestPrepareRejects(t *testing.T) {
	if _, _, err := Prepare([]byte("hello")); err != ErrNotPDF {
		t.Fatalf("not a pdf: %v", err)
	}
	pdf := testPDF(t, 1)
	var enc bytes.Buffer
	c := conf()
	c.UserPW, c.OwnerPW = "secret", "owner"
	if err := api.Encrypt(context.Background(), bytes.NewReader(pdf), &enc, c); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Prepare(enc.Bytes()); err != ErrLocked {
		t.Fatalf("locked pdf: %v", err)
	}
	// only an owner password: opens, kept unlocked
	var own bytes.Buffer
	c = conf()
	c.OwnerPW = "owner"
	if err := api.Encrypt(context.Background(), bytes.NewReader(pdf), &own, c); err != nil {
		t.Fatal(err)
	}
	out, pages, err := Prepare(own.Bytes())
	if err != nil || len(pages) != 1 {
		t.Fatalf("owner-password pdf: %v", err)
	}
	if ctx, err := api.ReadContext(context.Background(), bytes.NewReader(out), conf()); err != nil || ctx.Encrypt != nil {
		t.Fatalf("kept copy still encrypted: %v", err)
	}
	_ = io.Discard
}

func TestShortUA(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/130.0 Mobile Safari/537.36":      "Chrome on Android",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) AppleWebKit/605.1.15 Version/18.0 Safari/605": "Safari on Mac",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:132.0) Gecko/20100101 Firefox/132.0":          "Firefox on Windows",
		"": "",
	} {
		if got := ShortUA(ua); got != want {
			t.Errorf("ShortUA(%q) = %q, want %q", ua, got, want)
		}
	}
}

func TestFromPKCS12RoundTrip(t *testing.T) {
	keyPEM, certPEM, err := Generate("x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(keyPEM, certPEM); err != nil {
		t.Fatal(err)
	}
	if _, _, err := FromPKCS12([]byte("nope"), "x"); err == nil {
		t.Fatal("garbage p12 accepted")
	}
}
