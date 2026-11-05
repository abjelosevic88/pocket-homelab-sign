package pdfseal

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // uploaded signatures may be JPEG
	"image/png"
	"math"
	"strings"

	"github.com/go-pdf/fpdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font/gofont/goregular"
)

// Item is one filled box to put on a page.
type Item struct {
	Page       int     // 1-based
	X, Y, W, H float64 // fractions of the page as shown, origin top left
	Kind       string  // signature | initials | checkbox | anything else = text
	Text       string  // text boxes; checkbox: "1" = ticked
	Image      []byte  // PNG for signature / initials
}

const fontName = "goregular"

func newPDF() *fpdf.Fpdf {
	f := fpdf.New("P", "pt", "A4", "")
	f.SetCompression(true)
	f.SetCreator("Pocket Sign", true)
	f.SetProducer("Pocket Sign", true)
	f.AddUTF8FontFromBytes(fontName, "", goregular.TTF)
	f.SetAutoPageBreak(false, 0)
	f.SetMargins(0, 0, 0)
	return f
}

// Stamp puts the items onto the pages of pdf. Pages without items are left
// as they are.
func Stamp(pdf []byte, items []Item) ([]byte, error) {
	if len(items) == 0 {
		return normalize(pdf)
	}
	pages, err := Pages(pdf)
	if err != nil {
		return nil, err
	}
	ov := newPDF()
	imgN := 0
	for i, p := range pages {
		ov.AddPageFormat("P", fpdf.SizeType{Wd: p.W, Ht: p.H})
		for _, it := range items {
			if it.Page != i+1 {
				continue
			}
			x, y, w, h := it.X*p.W, it.Y*p.H, it.W*p.W, it.H*p.H
			if w <= 0 || h <= 0 {
				continue
			}
			switch it.Kind {
			case "signature", "initials":
				if len(it.Image) == 0 {
					continue
				}
				img, err := CleanPNG(it.Image)
				if err != nil {
					return nil, fmt.Errorf("signature on page %d: %w", it.Page, err)
				}
				imgN++
				name := fmt.Sprintf("img%d", imgN)
				info := ov.RegisterImageOptionsReader(name, fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(img))
				if ov.Err() {
					return nil, ov.Error()
				}
				iw, ih := info.Extent()
				dw, dh := fitInside(iw, ih, w, h)
				ov.ImageOptions(name, x+(w-dw)/2, y+(h-dh)/2, dw, dh, false, fpdf.ImageOptions{}, 0, "")
			case "checkbox":
				if it.Text != "1" && it.Text != "true" {
					continue
				}
				drawTick(ov, x, y, w, h)
			default:
				drawText(ov, strings.TrimSpace(it.Text), x, y, w, h)
			}
		}
	}
	if ov.Err() {
		return nil, ov.Error()
	}
	var ob bytes.Buffer
	if err := ov.Output(&ob); err != nil {
		return nil, err
	}
	// One stamp per page that has boxes, each from its own overlay page (a
	// multi-page stamp would size every page like the first).
	used := map[int]bool{}
	for _, it := range items {
		if it.Page >= 1 && it.Page <= len(pages) {
			used[it.Page] = true
		}
	}
	m := map[int]*model.Watermark{}
	for p := range used {
		wm, err := api.PDFWatermarkForReadSeeker(context.Background(), bytes.NewReader(ob.Bytes()), p, "scale:1 abs, pos:bl, rot:0", true, false, types.POINTS)
		if err != nil {
			return nil, fmt.Errorf("prepare the boxes: %w", err)
		}
		m[p] = wm
	}
	if len(m) == 0 {
		return normalize(pdf)
	}
	var out bytes.Buffer
	if err := api.AddWatermarksMap(context.Background(), bytes.NewReader(pdf), &out, m, conf()); err != nil {
		return nil, fmt.Errorf("put the boxes on the pages: %w", err)
	}
	return out.Bytes(), nil
}

func fitInside(iw, ih, w, h float64) (float64, float64) {
	if iw <= 0 || ih <= 0 {
		return w, h
	}
	s := math.Min(w/iw, h/ih)
	return iw * s, ih * s
}

func drawTick(f *fpdf.Fpdf, x, y, w, h float64) {
	s := math.Min(w, h)
	cx, cy := x+w/2, y+h/2
	f.SetDrawColor(17, 24, 39)
	f.SetLineWidth(math.Max(0.8, s*0.12))
	f.SetLineCapStyle("round")
	f.SetLineJoinStyle("round")
	f.Line(cx-s*0.32, cy+s*0.02, cx-s*0.08, cy+s*0.27)
	f.Line(cx-s*0.08, cy+s*0.27, cx+s*0.34, cy-s*0.28)
}

// drawText writes one line shrunk to fit the box (wrapped when even the
// smallest size is too wide and the box is tall enough).
func drawText(f *fpdf.Fpdf, text string, x, y, w, h float64) {
	if text == "" {
		return
	}
	f.SetTextColor(17, 24, 39)
	pad := math.Min(2, w*0.04)
	size := math.Min(h*0.62, 13)
	f.SetFont(fontName, "", size)
	for size > 6 && f.GetStringWidth(text) > w-2*pad {
		size -= 0.5
		f.SetFont(fontName, "", size)
	}
	if f.GetStringWidth(text) <= w-2*pad || h < size*2.4 {
		// one line, vertically centred (clipped to the box if still too long)
		f.ClipRect(x, y, w, h, false)
		f.Text(x+pad, y+h/2+size*0.35, text)
		f.ClipEnd()
		return
	}
	// wrap: the biggest size whose lines fit the height
	for size = math.Min(h*0.5, 11); size >= 5; size -= 0.5 {
		f.SetFont(fontName, "", size)
		lines := f.SplitText(text, w-2*pad)
		if float64(len(lines))*size*1.2 <= h {
			f.ClipRect(x, y, w, h, false)
			top := y + (h-float64(len(lines))*size*1.2)/2
			for i, l := range lines {
				f.Text(x+pad, top+size*(float64(i)+0.9)*1.2, l)
			}
			f.ClipEnd()
			return
		}
	}
	f.SetFont(fontName, "", 5)
	f.ClipRect(x, y, w, h, false)
	f.Text(x+pad, y+h/2+2, text)
	f.ClipEnd()
}

// CleanPNG decodes an image (PNG or JPEG), keeps it at most 1200 px wide
// and writes it again as a plain 8-bit RGBA PNG (no interlacing, no 16-bit
// channels, which the PDF writer cannot take).
func CleanPNG(b []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("not an image: %w", err)
	}
	r := src.Bounds()
	if r.Dx() < 1 || r.Dy() < 1 || r.Dx() > 10000 || r.Dy() > 10000 {
		return nil, fmt.Errorf("image size %dx%d is not usable", r.Dx(), r.Dy())
	}
	w, h := r.Dx(), r.Dy()
	if w > 1200 {
		h = h * 1200 / w
		w = 1200
		if h < 1 {
			h = 1
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	if w == r.Dx() {
		draw.Draw(dst, dst.Bounds(), src, r.Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, r, draw.Src, nil)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
