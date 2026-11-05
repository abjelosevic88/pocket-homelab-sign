package server

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"strings"

	"github.com/go-pdf/fpdf"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
)

// ---- made-up PDFs and signatures for DEMO_DATA ----

const a4W, a4H = 595.28, 841.89

// demoAnchor is where a box goes on a demo PDF (fractions of the page, top
// left), for which party (0, 1, …).
type demoAnchor struct {
	Kind       string
	Party      int
	Page       int
	X, Y, W, H float64
}

// demoPDF is one made-up document.
type demoPDF struct {
	Title   string
	File    string
	PDF     []byte
	Text    string
	Anchors []demoAnchor
}

type pdfBuilder struct {
	f       *fpdf.Fpdf
	anchors []demoAnchor
	text    strings.Builder
}

func newDemoPDF(title string) *pdfBuilder {
	f := fpdf.New("P", "pt", "A4", "")
	f.AddUTF8FontFromBytes("go", "", goregular.TTF)
	f.AddUTF8FontFromBytes("go", "B", gobold.TTF)
	f.SetMargins(64, 64, 64)
	f.SetAutoPageBreak(true, 72)
	f.SetTitle(title, true)
	f.SetCreator("Pocket Sign demo", true)
	b := &pdfBuilder{f: f}
	f.SetFooterFunc(func() {
		f.SetY(a4H - 44)
		f.SetFont("go", "", 8)
		f.SetTextColor(140, 140, 150)
		f.CellFormat(0, 10, title, "", 0, "L", false, 0, "")
		f.CellFormat(0, 10, "", "", 0, "R", false, 0, "")
		f.SetTextColor(0, 0, 0)
	})
	f.AddPage()
	return b
}

func (b *pdfBuilder) h1(s string) {
	b.f.SetFont("go", "B", 18)
	b.f.MultiCell(0, 24, s, "", "C", false)
	b.f.Ln(10)
	b.text.WriteString(s + "\n\n")
}

func (b *pdfBuilder) h2(s string) {
	b.f.Ln(6)
	b.f.SetFont("go", "B", 11.5)
	b.f.MultiCell(0, 16, s, "", "L", false)
	b.f.Ln(2)
	b.text.WriteString(s + "\n")
}

func (b *pdfBuilder) p(s string) {
	b.f.SetFont("go", "", 10.5)
	b.f.MultiCell(0, 15, s, "", "J", false)
	b.f.Ln(5)
	b.text.WriteString(s + "\n")
}

func (b *pdfBuilder) small(s string) {
	b.f.SetFont("go", "", 9)
	b.f.SetTextColor(90, 90, 100)
	b.f.MultiCell(0, 12, s, "", "L", false)
	b.f.SetTextColor(0, 0, 0)
	b.f.Ln(4)
	b.text.WriteString(s + "\n")
}

func (b *pdfBuilder) anchor(kind string, party int, x, y, w, h float64) {
	b.anchors = append(b.anchors, demoAnchor{Kind: kind, Party: party, Page: b.f.PageNo(), X: x / a4W, Y: y / a4H, W: w / a4W, H: h / a4H})
}

// need starts a new page when less than h points are left.
func (b *pdfBuilder) need(h float64) {
	if b.f.GetY()+h > a4H-80 {
		b.f.AddPage()
	}
}

// checkbox draws a box with a line of text and anchors a checkbox for party.
func (b *pdfBuilder) checkbox(party int, s string) {
	b.need(24)
	y := b.f.GetY()
	b.f.SetDrawColor(60, 60, 70)
	b.f.SetLineWidth(0.8)
	b.f.Rect(66, y+2, 11, 11, "D")
	b.anchor("checkbox", party, 64.5, y+0.5, 14, 14)
	b.f.SetXY(86, y)
	b.f.SetFont("go", "", 10.5)
	b.f.MultiCell(0, 15, s, "", "L", false)
	b.f.Ln(4)
	b.text.WriteString("☐ " + s + "\n")
}

// signBlock is one party's lines at the end: who, signature, name, date.
// Two parties sit side by side.
func (b *pdfBuilder) signBlocks(parties []string, sigWord, nameWord, dateWord string) {
	b.need(150)
	b.f.Ln(14)
	top := b.f.GetY()
	colW := (a4W - 128 - 30) / 2
	for i, who := range parties {
		x := 64 + float64(i%2)*(colW+30)
		y := top + float64(i/2)*150
		f := b.f
		f.SetFont("go", "B", 10.5)
		f.SetXY(x, y)
		f.CellFormat(colW, 14, who, "", 0, "L", false, 0, "")
		f.SetFont("go", "", 9.5)
		f.SetDrawColor(80, 80, 90)
		f.SetLineWidth(0.6)
		// signature line
		ly := y + 62
		f.Line(x, ly, x+colW, ly)
		f.SetXY(x, ly+3)
		f.CellFormat(colW, 12, sigWord, "", 0, "L", false, 0, "")
		b.anchor("signature", i, x+4, ly-42, colW*0.8, 40)
		// name line
		ly2 := ly + 40
		f.Line(x, ly2, x+colW*0.62, ly2)
		f.SetXY(x, ly2+3)
		f.CellFormat(colW*0.62, 12, nameWord, "", 0, "L", false, 0, "")
		b.anchor("name", i, x+2, ly2-17, colW*0.6, 16)
		// date line
		dx := x + colW*0.68
		f.Line(dx, ly2, x+colW, ly2)
		f.SetXY(dx, ly2+3)
		f.CellFormat(colW*0.32, 12, dateWord, "", 0, "L", false, 0, "")
		b.anchor("date", i, dx+2, ly2-17, colW*0.3, 16)
		b.text.WriteString(who + "\n" + sigWord + ": ____________\n" + nameWord + ": ________  " + dateWord + ": ________\n")
	}
	rows := (len(parties) + 1) / 2
	b.f.SetY(top + float64(rows)*150)
}

func (b *pdfBuilder) done(title, file string) demoPDF {
	var out bytes.Buffer
	_ = b.f.Output(&out)
	return demoPDF{Title: title, File: file, PDF: out.Bytes(), Text: b.text.String(), Anchors: b.anchors}
}

// demoPDFs are the made-up documents the demo sends around.
func demoPDFs() map[string]demoPDF {
	out := map[string]demoPDF{}

	b := newDemoPDF("Mutual Non-Disclosure Agreement")
	b.h1("Mutual Non-Disclosure Agreement")
	b.p("This agreement is made between Bjelke Studio, Zmaja od Bosne 12, 71000 Sarajevo (\"Bjelke\") and Northwind Labs GmbH, Torstraße 140, 10119 Berlin (\"Northwind\"), together the parties.")
	b.h2("1. Purpose")
	b.p("The parties want to talk about building a booking app together. To do that each will share information that is not public: plans, designs, prices, source code and customer data (\"Confidential Information\").")
	b.h2("2. What each party promises")
	b.p("Each party will use the other's Confidential Information only to decide whether to work together, keep it at least as safe as its own, and share it only with employees and advisers who need it and are bound by the same duty.")
	b.h2("3. What is not confidential")
	b.p("Information that was already public, that the receiving party already knew, that it got lawfully from someone else, or that it built on its own without using the other's information.")
	b.h2("4. How long")
	b.p("This agreement starts on the day both parties sign and lasts two (2) years. The duty to keep information confidential lasts three (3) years after it ends. Either party may end it with thirty (30) days written notice.")
	b.h2("5. Breach")
	b.p("A party that breaks this agreement pays the other's direct damages, at most EUR 25,000. Either party may also ask a court to stop the breach.")
	b.h2("6. Law")
	b.p("German law applies. Courts in Berlin decide any dispute.")
	b.signBlocks([]string{"For Bjelke Studio", "For Northwind Labs GmbH"}, "Signature", "Name", "Date")
	out["nda"] = b.done("Mutual NDA — Northwind Labs", "Mutual NDA - Northwind Labs.pdf")

	b = newDemoPDF("Ugovor o zakupu stana")
	b.h1("Ugovor o zakupu stana")
	b.p("Zaključen u Sarajevu između: Emina Hadžić, Ferhadija 7, Sarajevo (u daljem tekstu: zakupodavac) i Đorđe Čavić, Titova 22, Sarajevo (u daljem tekstu: zakupac).")
	b.h2("Član 1. Predmet zakupa")
	b.p("Zakupodavac daje u zakup dvosoban stan površine 58 m², na trećem spratu zgrade u ulici Ferhadija 7, Sarajevo, sa namještajem prema popisu u prilogu.")
	b.h2("Član 2. Trajanje")
	b.p("Ugovor se zaključuje na period od 12 mjeseci, od 1. decembra 2026. do 30. novembra 2027. godine, uz mogućnost produženja aneksom.")
	b.h2("Član 3. Zakupnina i depozit")
	b.p("Mjesečna zakupnina iznosi 750 KM i plaća se do 5. u mjesecu na račun zakupodavca. Zakupac pri potpisivanju plaća depozit od 750 KM koji se vraća po isteku ugovora, umanjen za eventualnu štetu.")
	b.h2("Član 4. Režije")
	b.p("Zakupac plaća struju, vodu, grijanje, internet i održavanje zgrade prema stvarnoj potrošnji. Porez na imovinu plaća zakupodavac.")
	b.h2("Član 5. Obaveze zakupca")
	b.p("Zakupac će stan koristiti samo za stanovanje, čuvati ga pažnjom dobrog domaćina, neće ga izdavati trećim licima niti vršiti prepravke bez pisane saglasnosti zakupodavca. Kućni ljubimci su dozvoljeni uz prethodni dogovor.")
	b.h2("Član 6. Otkaz")
	b.p("Svaka strana može otkazati ugovor uz otkazni rok od 30 dana, pisanim putem. Ako zakupac kasni sa plaćanjem duže od 15 dana, zakupodavac može raskinuti ugovor bez otkaznog roka.")
	b.h2("Član 7. Završne odredbe")
	b.p("Za sporove je nadležan Općinski sud u Sarajevu. Ugovor je sačinjen u dva istovjetna primjerka, po jedan za svaku stranu.")
	b.signBlocks([]string{"Zakupodavac", "Zakupac"}, "Potpis", "Ime i prezime", "Datum")
	out["rent"] = b.done("Ugovor o zakupu stana — Ferhadija 7", "Ugovor o zakupu - Ferhadija 7.pdf")

	b = newDemoPDF("Freelance Services Agreement")
	b.h1("Freelance Services Agreement")
	b.p("Between Bjelke Studio (\"Client\") and Lejla Mujić, independent illustrator, Sarajevo (\"Contractor\").")
	b.h2("1. The work")
	b.p("The Contractor draws 24 illustrations for the Client's children's book \"The Fox and the Bridge\": 12 full-page colour pictures and 12 small black-and-white drawings, as described in the brief of 20 October 2026.")
	b.h2("2. Schedule")
	b.p("Sketches by 30 November 2026, final files by 31 January 2027. Two rounds of changes are included; more are billed at EUR 40 per hour.")
	b.h2("3. Fee")
	b.p("EUR 3,600 in total: 30% when this agreement is signed, 40% when the sketches are approved and 30% on delivery of the final files. Invoices are due within 15 days.")
	b.h2("4. Rights")
	b.p("When paid in full, the Client gets exclusive rights to print and publish the illustrations in the book and its marketing, worldwide and without time limit. The Contractor may show them in her portfolio.")
	b.h2("5. Ending early")
	b.p("Either side may end this agreement with 14 days notice. The Client then pays for the work done so far.")
	b.signBlocks([]string{"Client — Bjelke Studio", "Contractor — Lejla Mujić"}, "Signature", "Name", "Date")
	out["freelance"] = b.done("Illustration agreement — Lejla Mujić", "Illustration agreement - Lejla Mujic.pdf")

	b = newDemoPDF("Saglasnost roditelja")
	b.h1("Saglasnost roditelja za školsku ekskurziju")
	b.p("OŠ \"Mehmedalija Mak Dizdar\", Sarajevo — ekskurzija učenika petih razreda u Mostar i Blagaj, 14. i 15. maja 2027.")
	b.p("Ja, roditelj/staratelj učenika, svojim potpisom potvrđujem sljedeće:")
	b.checkbox(0, "Saglasan/saglasna sam da moje dijete ide na ekskurziju i noći jednu noć u hotelu u Mostaru.")
	b.checkbox(0, "Upoznat/a sam s programom puta i cijenom od 180 KM, koju plaćam do 30. aprila 2027.")
	b.checkbox(0, "Dozvoljavam da se fotografije s ekskurzije objave na web stranici škole.")
	b.checkbox(0, "Moje dijete nema alergija niti zdravstvenih poteškoća o kojima nastavnici trebaju znati (ako ima, navesti ispod).")
	b.f.Ln(6)
	b.f.SetFont("go", "", 10.5)
	y := b.f.GetY()
	b.f.SetXY(64, y)
	b.f.CellFormat(0, 14, "Napomena / alergije:", "", 0, "L", false, 0, "")
	b.f.Line(170, y+14, a4W-64, y+14)
	b.anchor("text", 0, 172, y-2, a4W-64-176, 15)
	b.f.SetY(y + 26)
	b.text.WriteString("Napomena / alergije: ________\n")
	b.signBlocks([]string{"Roditelj / staratelj"}, "Potpis", "Ime i prezime", "Datum")
	out["consent"] = b.done("Saglasnost za ekskurziju — Mostar", "Saglasnost - ekskurzija Mostar.pdf")

	out["quote"] = demoQuote("Q-2026-041", "Website redesign", "15 December 2026", [][3]string{{"Discovery workshop and site map", "1", "450.00"},
		{"Design of 6 page templates", "6", "1,680.00"}, {"Build on the new shop platform", "1", "2,400.00"}, {"Moving 120 products and photos", "1", "360.00"},
		{"Training (2 hours)", "2", "120.00"}}, "5,010.00")
	out["quote038"] = demoQuote("Q-2026-038", "Shop photos", "31 October 2026", [][3]string{{"Product photo day in the studio", "1", "640.00"},
		{"Editing and cut-outs, 120 photos", "120", "480.00"}, {"Lifestyle shoot at the roastery", "1", "520.00"}}, "1,640.00")
	out["quote044"] = demoQuote("Q-2026-044", "Logo refresh", "20 December 2026", [][3]string{{"Logo redraw in three weights", "1", "780.00"},
		{"Colour palette and type pairing", "1", "320.00"}, {"Brand sheet (PDF)", "1", "180.00"}}, "1,280.00")
	return out
}

// demoQuote is a one-page quote for Sarajevo Coffee Roasters.
func demoQuote(number, what, validUntil string, rows [][3]string, total string) demoPDF {
	title := "Quote " + number + " — " + what
	b := newDemoPDF("Quote " + number)
	b.h1(title)
	b.p("From Bjelke Studio to Sarajevo Coffee Roasters d.o.o., valid until " + validUntil + ".")
	b.f.SetFont("go", "B", 10)
	b.f.SetFillColor(238, 240, 247)
	b.f.CellFormat(300, 18, "Item", "1", 0, "L", true, 0, "")
	b.f.CellFormat(60, 18, "Qty", "1", 0, "C", true, 0, "")
	b.f.CellFormat(107, 18, "Amount (EUR)", "1", 1, "R", true, 0, "")
	b.f.SetFont("go", "", 10)
	for _, r := range rows {
		b.f.CellFormat(300, 18, r[0], "1", 0, "L", false, 0, "")
		b.f.CellFormat(60, 18, r[1], "1", 0, "C", false, 0, "")
		b.f.CellFormat(107, 18, r[2], "1", 1, "R", false, 0, "")
		b.text.WriteString(r[0] + " " + r[1] + " " + r[2] + "\n")
	}
	b.f.SetFont("go", "B", 10)
	b.f.CellFormat(360, 18, "Total (VAT not included)", "1", 0, "R", false, 0, "")
	b.f.CellFormat(107, 18, total, "1", 1, "R", false, 0, "")
	b.f.Ln(12)
	b.text.WriteString("Total EUR " + total + "\n")
	b.p("Payment: 40% when the quote is accepted, 60% on delivery. The work starts within 10 working days of acceptance.")
	b.p("By signing below you accept this quote and the terms above.")
	b.signBlocks([]string{"Accepted by — Sarajevo Coffee Roasters"}, "Signature", "Name", "Date")
	return b.done(title, "Quote "+number+".pdf")
}

// demoScribble draws a made-up handwritten signature (transparent PNG data URL).
func demoScribble(rng *rand.Rand, name string, initials bool) string {
	w, h := 600, 180
	if initials {
		w, h = 240, 160
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	ink := color.NRGBA{R: 28, G: 40, B: 110, A: 255}
	dot := func(cx, cy, r float64) {
		for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
			for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
				if x < 0 || y < 0 || x >= w || y >= h {
					continue
				}
				d := math.Hypot(float64(x)-cx, float64(y)-cy)
				a := r + 0.6 - d
				if a <= 0 {
					continue
				}
				if a > 1 {
					a = 1
				}
				old := img.NRGBAAt(x, y)
				na := uint8(math.Max(float64(old.A), a*255))
				img.SetNRGBA(x, y, color.NRGBA{ink.R, ink.G, ink.B, na})
			}
		}
	}
	letters := len([]rune(strings.ReplaceAll(name, " ", "")))
	if initials {
		letters = 2
	}
	if letters < 4 {
		letters = 4
	}
	if letters > 11 {
		letters = 11
	}
	W, H := float64(w), float64(h)
	base := H * 0.66
	// control points: a capital loop, cursive humps (some tall), a flourish
	type pt struct{ x, y float64 }
	pts := []pt{{W * 0.06, base}, {W * 0.1, H * 0.12}, {W * 0.13, base + H*0.08}, {W * 0.08, H * 0.42}, {W * 0.17, H * 0.38}}
	x := W * 0.19
	step := (W * 0.68) / float64(letters*2)
	if initials {
		pts = []pt{{W * 0.1, base}, {W * 0.22, H * 0.1}, {W * 0.3, base + H*0.05}, {W * 0.2, H * 0.4}, {W * 0.4, H * 0.35}}
		x, step = W*0.44, W*0.075
	}
	for i := 0; i < letters*2; i++ {
		y := base - H*(0.08+rng.Float64()*0.22)
		if i%2 == 1 {
			y = base + H*(rng.Float64()*0.04)
		} else if rng.Float64() < 0.22 {
			y = base - H*(0.45+rng.Float64()*0.15) // an ascender
		}
		pts = append(pts, pt{x, y})
		x += step * (0.8 + rng.Float64()*0.4)
	}
	if !initials {
		pts = append(pts, pt{x + step, base + H*0.12}, pt{x - W*0.3, base + H*0.2}, pt{W * 0.12, base + H*0.18})
	}
	// slant and draw a Catmull-Rom curve through the points
	for i := range pts {
		pts[i].x += (base - pts[i].y) * 0.22
	}
	at := func(i int) pt {
		if i < 0 {
			return pts[0]
		}
		if i >= len(pts) {
			return pts[len(pts)-1]
		}
		return pts[i]
	}
	for i := 0; i < len(pts)-1; i++ {
		p0, p1, p2, p3 := at(i-1), at(i), at(i+1), at(i+2)
		dt := 1 / math.Max(20, math.Hypot(p2.x-p1.x, p2.y-p1.y)*1.5)
		for t := 0.0; t <= 1; t += dt {
			t2, t3 := t*t, t*t*t
			px := 0.5 * (2*p1.x + (-p0.x+p2.x)*t + (2*p0.x-5*p1.x+4*p2.x-p3.x)*t2 + (-p0.x+3*p1.x-3*p2.x+p3.x)*t3)
			py := 0.5 * (2*p1.y + (-p0.y+p2.y)*t + (2*p0.y-5*p1.y+4*p2.y-p3.y)*t2 + (-p0.y+3*p1.y-3*p2.y+p3.y)*t3)
			dot(px, py, 2.1+0.8*math.Sin(float64(i)+t*3))
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}
