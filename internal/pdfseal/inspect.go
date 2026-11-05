// Package pdfseal turns a PDF and what people filled in into the signed PDF:
// the boxes stamped onto the pages, the signing certificate pages added and
// the whole file digitally sealed so any later change shows.
//
// Coordinates everywhere are fractions (0–1) of a page as it is shown —
// its /Rotate applied, its crop box the visible area — origin top left,
// like the web app places boxes over pdf.js.
package pdfseal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Page is one page as it is shown, in PDF points.
type Page struct {
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	Rotate int     `json:"rotate,omitempty"`
}

// ErrLocked means the PDF needs a password to open.
var ErrLocked = errors.New("this PDF is locked with a password; save an unlocked copy and try again")

// ErrNotPDF means the bytes are not a PDF this can read.
var ErrNotPDF = errors.New("this file is not a PDF that can be read; try saving it again as PDF (Print → Save as PDF)")

// MaxPages is how many pages a document may have.
const MaxPages = 500

func conf() *model.Configuration {
	c := model.NewDefaultConfiguration()
	c.ValidationMode = model.ValidationRelaxed
	return c
}

// Prepare reads an uploaded PDF and returns the bytes to keep (unchanged,
// or an unlocked copy when it was only protected against editing) and its
// pages as shown.
func Prepare(pdf []byte) ([]byte, []Page, error) {
	if !bytes.HasPrefix(bytes.TrimLeft(pdf[:min(len(pdf), 1024)], "\x00\t\r\n "), []byte("%PDF")) {
		return nil, nil, ErrNotPDF
	}
	ctx, err := api.ReadContext(context.Background(), bytes.NewReader(pdf), conf())
	if err != nil {
		if isPasswordErr(err) {
			return nil, nil, ErrLocked
		}
		return nil, nil, fmt.Errorf("%w (%v)", ErrNotPDF, err)
	}
	out := pdf
	if ctx.Encrypt != nil {
		// Opens without a password (only editing is restricted): keep an
		// unlocked copy, a sealed file cannot carry someone else's encryption.
		var b bytes.Buffer
		if err := api.Decrypt(context.Background(), bytes.NewReader(pdf), &b, conf()); err != nil {
			if isPasswordErr(err) {
				return nil, nil, ErrLocked
			}
			return nil, nil, fmt.Errorf("%w (%v)", ErrNotPDF, err)
		}
		out = b.Bytes()
		if ctx, err = api.ReadContext(context.Background(), bytes.NewReader(out), conf()); err != nil {
			return nil, nil, fmt.Errorf("%w (%v)", ErrNotPDF, err)
		}
	}
	pages, err := pagesOf(ctx)
	if err != nil {
		return nil, nil, err
	}
	return out, pages, nil
}

// Pages returns the pages of a PDF as shown.
func Pages(pdf []byte) ([]Page, error) {
	ctx, err := api.ReadContext(context.Background(), bytes.NewReader(pdf), conf())
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNotPDF, err)
	}
	return pagesOf(ctx)
}

func pagesOf(ctx *model.Context) ([]Page, error) {
	if err := ctx.EnsurePageCount(); err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNotPDF, err)
	}
	if ctx.PageCount < 1 {
		return nil, errors.New("this PDF has no pages")
	}
	if ctx.PageCount > MaxPages {
		return nil, fmt.Errorf("this PDF has %d pages; up to %d can be signed", ctx.PageCount, MaxPages)
	}
	out := make([]Page, 0, ctx.PageCount)
	for i := 1; i <= ctx.PageCount; i++ {
		_, _, attrs, err := ctx.PageDict(context.Background(), i, false)
		if err != nil || attrs == nil {
			return nil, fmt.Errorf("%w (page %d: %v)", ErrNotPDF, i, err)
		}
		box := attrs.MediaBox
		if attrs.CropBox != nil {
			box = attrs.CropBox
		}
		if box == nil {
			return nil, fmt.Errorf("%w (page %d has no size)", ErrNotPDF, i)
		}
		rot := ((attrs.Rotate % 360) + 360) % 360
		p := Page{W: round2(box.Width()), H: round2(box.Height()), Rotate: rot}
		if rot == 90 || rot == 270 {
			p.W, p.H = p.H, p.W
		}
		out = append(out, p)
	}
	return out, nil
}

func isPasswordErr(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "password") || strings.Contains(s, "encrypt")
}

func round2(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

// normalize runs a PDF through pdfcpu once (fixes small breakages, one
// consistent structure the seal can append to).
func normalize(pdf []byte) ([]byte, error) {
	ctx, err := api.ReadContext(context.Background(), bytes.NewReader(pdf), conf())
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := api.WriteContext(context.Background(), ctx, &b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Append adds the pages of extra after the pages of pdf.
func Append(pdf, extra []byte) ([]byte, error) {
	var b bytes.Buffer
	if err := api.MergeRaw(context.Background(), []io.ReadSeeker{bytes.NewReader(pdf), bytes.NewReader(extra)}, &b, false, conf()); err != nil {
		return nil, fmt.Errorf("add the certificate pages: %w", err)
	}
	return b.Bytes(), nil
}
