package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/ai"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// aiFor is the person's AI: Pocket AI through Core, their own
// OpenAI-compatible key, or nil with why.
func (s *Server) aiFor(ctx context.Context, uid int64, st store.Settings) (*ai.Client, string, string) {
	email := ""
	if u, err := s.store.GetUser(ctx, uid); err == nil {
		email = u.Email
	}
	pocket, status := s.core.SelectAI(ctx, email, st.AIProvider, st.OpenAIKey != "")
	if pocket != nil {
		if !status.Ready {
			return nil, "", "Pocket AI: " + status.Detail
		}
		c := ai.New("", "", "", 150*time.Second)
		c.Pocket = pocket.WithModel(st.AIPocketModel)
		return c, "pocket", ""
	}
	if st.OpenAIKey == "" {
		return nil, "", status.Detail
	}
	return ai.New(st.OpenAIBaseURL, st.OpenAIKey, st.OpenAIModel, 150*time.Second), "openai", ""
}

func (s *Server) handleAIStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, _ := s.store.GetSettings(ctx, actorID(ctx))
	cl, used, why := s.aiFor(ctx, actorID(ctx), st)
	writeJSON(w, http.StatusOK, map[string]any{"ready": cl != nil, "provider": used, "detail": why})
}

func (s *Server) handleAIModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, status := s.core.SelectAI(ctx, userFrom(ctx).Email, "pocket", false)
	if c == nil || !status.Ready {
		writeErr(w, http.StatusServiceUnavailable, status.Detail)
		return
	}
	models, err := c.Models(ctx)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, models)
}

func validAIProvider(v string) bool { return core.ValidAIProvider(v) }

func validPocketModel(v string) bool { return core.ValidInferenceModel(v) }

// ---- AI for documents ----
//
// The AI reads the words of the PDF (documents.text, taken by pdf.js in the
// editor) — never the file itself. Each person uses their own AI: the
// sender for summaries, boxes and messages, the person about to sign for
// "what am I agreeing to".

// docSummary is the AI's plain-language summary (design.md "Summary").
type docSummary struct {
	Overview string   `json:"overview"`
	Parties  []string `json:"parties"`
	Money    []string `json:"money"`
	Dates    []string `json:"dates"`
	Duties   []string `json:"duties"`
	WatchOut []string `json:"watch_out"`
	MadeAt   string   `json:"made_at"`
	Model    string   `json:"model"`
}

// aiTextLimit is how much of a document the AI reads.
const aiTextLimit = 24000

func aiClip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "\n[…the rest of the document is cut off…]"
}

const summaryVoice = `You read a document someone is about to send for signature or to sign, and explain it in plain, everyday words for a person who is not a lawyer. Answer JSON only:
{"overview":"","parties":[],"money":[],"dates":[],"duties":[],"watch_out":[]}
- overview: 2–3 short sentences: what this document is and what signing it means.
- parties: who is involved and in what role ("Ana Kovač — tenant").
- money: every amount, fee, deposit, penalty or price, with what it is for. Empty list when there is none.
- dates: start, end, deadlines, notice periods, renewals, with what they mean.
- duties: what each side promises to do, one line each.
- watch_out: things worth a second look before signing — automatic renewal, penalties, giving up rights, unusual or one-sided terms, blanks left to fill in. Only what the text says; empty list when nothing stands out.
Write in the language the document is written in. Never invent anything that is not in the text; leave a list empty rather than guess. No legal advice, no "consult a lawyer" filler.`

const explainVoice = summaryVoice + `
The reader is the person ASKED TO SIGN: address them as "you" and say what they agree to, what they must pay or do, and by when.`

// summarize asks person uid's AI to explain a document's text.
func (s *Server) summarize(ctx context.Context, uid int64, title, text string, forSigner bool) (*docSummary, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errNoText
	}
	st, _ := s.store.GetSettings(ctx, uid)
	cl, used, why := s.aiFor(ctx, uid, st)
	if cl == nil {
		return nil, &notConnected{"AI is not set up: " + firstNonEmpty(why, "choose Pocket AI or add an OpenAI key in Settings → AI")}
	}
	voice := summaryVoice
	if forSigner {
		voice = explainVoice
	}
	var out docSummary
	if err := cl.JSON(ctx, voice, "Title: "+title+"\n\n"+aiClip(text, aiTextLimit), &out); err != nil {
		return nil, fmt.Errorf("the AI did not answer: %w", err)
	}
	clean := func(xs []string) []string {
		res := []string{}
		for _, x := range xs {
			if x = strings.TrimSpace(x); x != "" {
				res = append(res, x)
			}
		}
		return res
	}
	out.Parties, out.Money, out.Dates, out.Duties, out.WatchOut = clean(out.Parties), clean(out.Money), clean(out.Dates), clean(out.Duties), clean(out.WatchOut)
	out.Overview = strings.TrimSpace(out.Overview)
	out.MadeAt = store.Now()
	out.Model = used
	if used == "pocket" && st.AIPocketModel != "" {
		out.Model = "pocket:" + st.AIPocketModel
	} else if used == "openai" {
		out.Model = "openai:" + firstNonEmpty(st.OpenAIModel, ai.DefaultModel)
	}
	return &out, nil
}

var errNoText = errors.New("the document's words are not known yet — open it in the editor once so they can be read (scanned PDFs have no words)")

// aiFail answers an AI request that went wrong.
func aiFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoText):
		writeErr(w, http.StatusConflict, err.Error())
	case isNotConnected(err):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusBadGateway, err.Error())
	}
}

// POST /documents/{id}/summary: summarise the owner's document and keep it.
func (s *Server) handleSummaryAI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	d, err := s.store.GetDocument(ctx, uid, idParam(r, "id"))
	if err != nil {
		s.fail(w, err, "document")
		return
	}
	sum, err := s.summarize(ctx, uid, d.Title, d.Text, false)
	if err != nil {
		aiFail(w, err)
		return
	}
	b, _ := json.Marshal(sum)
	if err := s.store.SetSummary(ctx, uid, d.ID, string(b)); err != nil {
		s.fail(w, err, "save summary")
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

// POST /inbox/{rid}/explain: for the person asked to sign, with their own AI.
func (s *Server) handleExplainAI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := userFrom(ctx)
	rec, err := s.store.RecipientByID(ctx, idParam(r, "rid"))
	if err != nil || me == nil || !strings.EqualFold(rec.Email, me.Email) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	d, err := s.store.GetDocument(ctx, rec.UserID, rec.DocumentID)
	if err != nil || d.Kind != "document" || d.Status == "draft" {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	sum, err := s.summarize(ctx, me.ID, d.Title, d.Text, true)
	if err != nil {
		aiFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

const messageVoice = `You write the short note that goes with a document someone sends for signature by email. 2–3 friendly, plain sentences: what the document is, what the reader should do, and a thank-you. No subject line, no greeting with a placeholder name, no signature block, no links, no markdown. Write in the language the document is written in. Answer JSON only: {"message":""}`

// POST /documents/{id}/message: an invitation note in the document's language.
func (s *Server) handleMessageAI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	d, err := s.store.GetDocument(ctx, uid, idParam(r, "id"))
	if err != nil {
		s.fail(w, err, "document")
		return
	}
	st, _ := s.store.GetSettings(ctx, uid)
	cl, _, why := s.aiFor(ctx, uid, st)
	if cl == nil {
		aiFail(w, &notConnected{"AI is not set up: " + firstNonEmpty(why, "choose Pocket AI or add an OpenAI key in Settings → AI")})
		return
	}
	rs, _ := s.store.ListRecipients(ctx, uid, d.ID)
	var who []string
	for _, rc := range rs {
		if rc.Role != "cc" && rc.Name != "" {
			who = append(who, rc.Name+" ("+rc.Role+")")
		}
	}
	prompt := "Title: " + d.Title + "\nSender: " + s.senderOf(ctx, uid) + "\nPeople: " + strings.Join(who, ", ") +
		"\n\nThe document begins:\n" + aiClip(d.Text, 4000)
	var out struct {
		Message string `json:"message"`
	}
	if err := cl.JSON(ctx, messageVoice, prompt, &out); err != nil {
		aiFail(w, fmt.Errorf("the AI did not answer: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": strings.TrimSpace(out.Message)})
}

// ---- placing boxes ----

// textRun is a run of words on a page as pdf.js reads it (fractions of the page, top left).
type textRun struct {
	Page int     `json:"page"`
	Text string  `json:"text"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
}

// placedField is a box the AI suggests (design.md "DetectedField").
type placedField struct {
	Kind           string  `json:"kind"`
	Page           int     `json:"page"`
	X              float64 `json:"x"`
	Y              float64 `json:"y"`
	W              float64 `json:"w"`
	H              float64 `json:"h"`
	Label          string  `json:"label"`
	RecipientIndex int     `json:"recipient_index"`
}

// fieldWords are the words a box may be placed next to, by kind.
var fieldWords = map[string][]string{
	"signature": {"signature", "sign here", "signed", "potpis", "potpisao", "potpisala", "unterschrift", "firma", "podpis", "x____"},
	"initials":  {"initials", "inicijali", "paraf"},
	"date":      {"date", "datum", "dated", "dana"},
	"name":      {"name", "ime", "prezime", "printed name", "full name", "naziv"},
	"email":     {"email", "e-mail", "mail"},
	"company":   {"company", "firma", "organisation", "organization", "društvo", "preduzeće", "poduzeće"},
	"title":     {"title", "position", "funkcija", "pozicija"},
	"text":      {"address", "adresa", "jmbg", "phone", "telefon", "place", "mjesto", "city", "grad", "_____"},
	"checkbox":  {"☐", "□", "[ ]", "agree", "slažem"},
}

// defaultBox is a sensible size for a kind, as a fraction of an A4 page.
func defaultBox(kind string) (w, h float64) {
	switch kind {
	case "signature":
		return 0.28, 0.06
	case "initials":
		return 0.1, 0.05
	case "checkbox":
		return 0.03, 0.022
	case "date":
		return 0.16, 0.03
	}
	return 0.26, 0.03
}

func fieldClamp(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// checkPlaced keeps only boxes on pages that exist, next to a run whose
// words fit the kind, inside the page, with a known person.
func checkPlaced(in []placedField, runs []textRun, people int) []placedField {
	pages := map[int][]textRun{}
	for _, r := range runs {
		pages[r.Page] = append(pages[r.Page], r)
	}
	out := []placedField{}
	for _, f := range in {
		words, ok := fieldWords[f.Kind]
		if !ok || len(pages[f.Page]) == 0 {
			continue
		}
		dw, dh := defaultBox(f.Kind)
		if f.W <= 0.01 || f.W > 0.8 {
			f.W = dw
		}
		if f.H <= 0.005 || f.H > 0.2 {
			f.H = dh
		}
		f.X, f.Y = fieldClamp(f.X), fieldClamp(f.Y)
		if f.X+f.W > 1 {
			f.X = 1 - f.W
		}
		if f.Y+f.H > 1 {
			f.Y = 1 - f.H
		}
		near := false
		for _, r := range pages[f.Page] {
			t := strings.ToLower(r.Text)
			hit := false
			for _, w := range words {
				if strings.Contains(t, w) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
			cy, ry := f.Y+f.H/2, r.Y+r.H/2
			if dy := cy - ry; dy > -0.09 && dy < 0.09 && f.X < r.X+r.W+0.45 && f.X+f.W > r.X-0.45 {
				near = true
				break
			}
		}
		if !near {
			continue
		}
		if f.RecipientIndex < 0 || f.RecipientIndex >= people {
			f.RecipientIndex = 0
		}
		f.Label = strings.TrimSpace(f.Label)
		out = append(out, f)
	}
	return out
}

const fieldsVoice = `You place the boxes people fill in when they sign a PDF. You get the document's text runs with their position on the page (fractions 0–1 of the page width/height, origin top left) and the people who sign, numbered from 0 in order. Find where each person should sign, write the date, their name, initials or other details — signature lines ("Signature: ______", "Potpis", "Datum", "Name/Ime", "Initials"), empty lines after such labels, and checkboxes. Put each box just right of its label, or just above the line when the label is under it. Answer JSON only:
{"fields":[{"kind":"signature|initials|name|email|date|text|checkbox|company|title","page":1,"x":0.1,"y":0.8,"w":0.28,"h":0.06,"label":"","recipient_index":0}]}
Only use pages and labels that are in the input. When the document shows which party a line belongs to (Tenant/Landlord, Zakupac/Zakupodavac, Client/Contractor), give it to the matching person by their role or order. Never invent boxes for text that is not there; an empty list is fine.`

// POST /ai/fields
func (s *Server) handleFieldsAI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DocumentID int64     `json:"document_id"`
		Items      []textRun `json:"items"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ctx := r.Context()
	uid := actorID(ctx)
	d, err := s.store.GetDocument(ctx, uid, in.DocumentID)
	if err != nil {
		s.fail(w, err, "document")
		return
	}
	if len(in.Items) == 0 {
		aiFail(w, errNoText)
		return
	}
	st, _ := s.store.GetSettings(ctx, uid)
	cl, _, why := s.aiFor(ctx, uid, st)
	if cl == nil {
		aiFail(w, &notConnected{"AI is not set up: " + firstNonEmpty(why, "choose Pocket AI or add an OpenAI key in Settings → AI")})
		return
	}
	rs, _ := s.store.ListRecipients(ctx, uid, d.ID)
	var people []string
	for _, rc := range rs {
		if rc.Role == "signer" {
			people = append(people, fmt.Sprintf("%d: %s (%s)", len(people), firstNonEmpty(rc.Name, rc.RoleName, rc.Email, "person"), firstNonEmpty(rc.RoleName, rc.Role)))
		}
	}
	if len(people) == 0 {
		people = []string{"0: the signer"}
	}
	var b strings.Builder
	n := 0
	for _, it := range in.Items {
		t := strings.TrimSpace(it.Text)
		if t == "" {
			continue
		}
		fmt.Fprintf(&b, "p%d x%.3f y%.3f w%.3f h%.3f %s\n", it.Page, it.X, it.Y, it.W, it.H, aiClip(t, 200))
		if n++; n >= 1500 {
			break
		}
	}
	var out struct {
		Fields []placedField `json:"fields"`
	}
	if err := cl.JSON(ctx, fieldsVoice, "People:\n"+strings.Join(people, "\n")+"\n\nText runs:\n"+b.String(), &out); err != nil {
		aiFail(w, fmt.Errorf("the AI did not answer: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"fields": checkPlaced(out.Fields, in.Items, len(people))})
}
