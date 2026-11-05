package server

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- DEMO_DATA ----
//
// Three months of made-up documents in the owner's account, in every state,
// made by the real signing flow (so the signed PDFs are real, sealed and
// with certificates) and then moved back in time. Demo mode never sends
// email and never calls another app (email.go, siblings.go, hooks.go).

// demoPerson is someone in the made-up documents.
type demoPerson struct{ name, email string }

var (
	demoSanja  = demoPerson{"Sanja Bjelošević", "sanja@example.com"}
	demoJonas  = demoPerson{"Jonas Weber", "jonas.weber@northwind-labs.example"}
	demoEmina  = demoPerson{"Emina Hadžić", "emina.hadzic@example.com"}
	demoDjordj = demoPerson{"Đorđe Čavić", "djordje.cavic@example.com"}
	demoLejla  = demoPerson{"Lejla Mujić", "lejla@lejlamujic.example"}
	demoAmra   = demoPerson{"Amra Kovačević", "amra@racunovodstvo-kovacevic.example"}
	demoMirza  = demoPerson{"Mirza Kurtović", "mirza@sarajevocoffee.example"}
	demoDino   = demoPerson{"Dino Alić", "dino.alic@sarajevocoffee.example"}
	demoKenan  = demoPerson{"Kenan Mehić", "kenan.mehic@example.com"}
	demoPetra  = demoPerson{"Petra Novak", "petra.novak@northwind-labs.example"}
	demoAida   = demoPerson{"Aida Softić", "aida@bosniadigital.example"}
	demoSelma  = demoPerson{"Selma Begić", "selma.begic@example.com"}
	demoHaris  = demoPerson{"Haris Delić", "haris.delic@example.com"}
	demoNermin = demoPerson{"Nermin Hodžić", "nermin.hodzic@example.com"}
)

// demoStep is one thing that happens to a sent document, hours after it went out.
type demoStep struct {
	who    int     // index into the document's people
	after  float64 // hours after sending
	action string  // open | sign | decline
	reason string
}

// demoSeed is one made-up document.
type demoSeed struct {
	pdf, title, message string
	people              []demoPerson // in signing order
	roles               []string     // per person: signer (default) | approver | viewer | cc
	parties             []int        // per person: which party's boxes on the PDF are theirs (-1 = none)
	order               string
	daysAgo             float64 // when it was sent (or made, for drafts)
	draft, selfSign     bool
	steps               []demoStep
	void                string  // cancelled with this reason, after the steps
	expireDays          float64 // the deadline, days after sending (0 = 30)
	expire              bool    // let it run out
	reminded            int
	from                int64 // owner id when someone else sent it (Sanja)
}

func (s *Server) seedDemo(ctx context.Context, owner int64) error {
	ctx = context.WithoutCancel(ctx)
	if s.store.DemoSeeded(ctx, owner) {
		return nil
	}
	u, err := s.store.GetUser(ctx, owner)
	if err != nil {
		return err
	}
	if s.cfg.AuthMode == "none" && (u.Name == "" || strings.EqualFold(u.Name, "admin")) {
		// the made-up account of a no-login demo gets a person's name
		u.Name = "Aleksandar Bjelošević"
		_ = s.store.UpdateUser(ctx, u)
	}
	me := demoPerson{firstNonEmpty(u.Name, u.Email), u.Email}
	sanja, err := s.store.GetUserByEmail(ctx, demoSanja.email)
	if err != nil {
		sanja = &store.User{Email: demoSanja.email, Name: demoSanja.name, Role: "member"}
		if err := s.store.CreateUser(ctx, sanja); err != nil {
			return err
		}
	}
	rng := rand.New(rand.NewSource(42))
	pdfs := demoPDFs()

	// the owner's saved signature and initials
	_ = s.store.CreateSignature(ctx, &store.SavedSignature{UserID: owner, Kind: "signature", Method: "draw", Data: demoScribble(rng, me.name, false)})
	_ = s.store.CreateSignature(ctx, &store.SavedSignature{UserID: owner, Kind: "initials", Method: "draw", Data: demoScribble(rng, "AB", true)})

	// templates
	if _, err := s.demoTemplate(ctx, owner, pdfs["nda"], "Mutual NDA", "Our standard NDA before we share plans with a new partner.",
		[]demoPerson{me, {}}, []string{"Bjelke Studio", "The other company"}, false); err != nil {
		return err
	}
	if _, err := s.demoTemplate(ctx, owner, pdfs["consent"], "Saglasnost roditelja — ekskurzija", "Roditelji popunjavaju i potpisuju saglasnost za ekskurziju.",
		[]demoPerson{{}}, []string{"Roditelj"}, true); err != nil {
		return err
	}

	seeds := []demoSeed{
		{pdf: "nda", title: "Mutual NDA — Northwind Labs", message: "Hi Jonas, here is the NDA we talked about. Once it is signed we can share the designs.",
			people: []demoPerson{me, demoJonas}, parties: []int{0, 1}, daysAgo: 58,
			steps: []demoStep{{0, 0.2, "sign", ""}, {1, 5, "open", ""}, {1, 26, "sign", ""}}},
		{pdf: "freelance", title: "Illustration agreement — Lejla Mujić", message: "Lejla, the agreement for the book illustrations. Amra gets a copy for the books.",
			people: []demoPerson{demoLejla, me, demoAmra}, roles: []string{"signer", "signer", "cc"}, parties: []int{1, 0, -1}, daysAgo: 24,
			steps: []demoStep{{0, 2, "open", ""}, {0, 3.5, "sign", ""}, {1, 4, "sign", ""}}},
		{pdf: "quote038", title: "Quote Q-2026-038 — Shop photos", message: "The quote for the product photos, as discussed.",
			people: []demoPerson{demoDino, demoMirza}, roles: []string{"approver", "signer"}, parties: []int{-1, 0}, order: "sequential", daysAgo: 37,
			steps: []demoStep{{0, 1, "open", ""}, {0, 1.5, "sign", ""}, {1, 20, "open", ""}, {1, 44, "sign", ""}}},
		{pdf: "nda", title: "Mutual NDA — Bosnia Digital", message: "Aida, our NDA before the workshop.",
			people: []demoPerson{me, demoAida}, parties: []int{0, 1}, daysAgo: 15,
			steps: []demoStep{{0, 0.1, "sign", ""}, {1, 30, "open", ""}}, void: "We signed it on paper at the meeting instead."},
		{pdf: "rent", title: "Ugovor o zakupu stana — Titova 5", message: "Kenane, ugovor za stan u Titovoj, molim potpis do kraja mjeseca.",
			people: []demoPerson{me, demoKenan}, parties: []int{0, 1}, daysAgo: 44, expireDays: 30, expire: true, reminded: 3,
			steps: []demoStep{{0, 0.3, "sign", ""}, {1, 50, "open", ""}}},
		{pdf: "quote", title: "Quote Q-2026-041 — Website redesign", message: "Mirza, here is the quote for the new website. Happy to adjust anything.",
			people: []demoPerson{demoMirza}, parties: []int{0}, daysAgo: 11,
			steps: []demoStep{{0, 3, "open", ""}, {0, 30, "decline", "We need the shop live before Christmas — could you split it into two phases?"}}},
		{pdf: "freelance", title: "Illustration agreement — my signed copy", selfSign: true, people: []demoPerson{me}, parties: []int{1}, daysAgo: 6,
			steps: []demoStep{{0, 0.2, "sign", ""}}},
		{pdf: "rent", title: "Ugovor o zakupu stana — Ferhadija 7", message: "Poštovani, u prilogu je ugovor o zakupu. Prvo potpisuje zakupodavac, zatim zakupac.",
			people: []demoPerson{demoEmina, demoDjordj}, parties: []int{0, 1}, order: "sequential", daysAgo: 3,
			steps: []demoStep{{0, 4, "open", ""}, {0, 6, "sign", ""}, {1, 30, "open", ""}}},
		{pdf: "nda", title: "Mutual NDA — Northwind Labs, dashboard team", message: "Petra, the NDA before we start on the dashboard.",
			people: []demoPerson{me, demoPetra}, parties: []int{0, 1}, daysAgo: 7, reminded: 1,
			steps: []demoStep{{0, 0.1, "sign", ""}}},
		{pdf: "consent", title: "Saglasnost za ekskurziju — Selma Begić", people: []demoPerson{demoSelma}, parties: []int{0}, daysAgo: 9,
			steps: []demoStep{{0, 2, "open", ""}, {0, 2.2, "sign", ""}}},
		{pdf: "consent", title: "Saglasnost za ekskurziju — Haris Delić", people: []demoPerson{demoHaris}, parties: []int{0}, daysAgo: 9,
			steps: []demoStep{{0, 26, "open", ""}, {0, 26.3, "sign", ""}}},
		{pdf: "consent", title: "Saglasnost za ekskurziju — Nermin Hodžić", people: []demoPerson{demoNermin}, parties: []int{0}, daysAgo: 9, reminded: 2,
			steps: []demoStep{{0, 70, "open", ""}}},
		{pdf: "quote044", title: "Quote Q-2026-044 — Logo refresh", message: "Mirza, the quote for the logo refresh.",
			people: []demoPerson{demoMirza}, parties: []int{0}, daysAgo: 1, draft: true},
		{pdf: "freelance", title: "Illustration agreement — cover art", message: "Lejla, the agreement for the cover art, same terms as the book.",
			people: []demoPerson{me, demoLejla}, parties: []int{0, 1}, daysAgo: 0.1, draft: true},
		// sent to the owner by Sanja (another account here): one to sign now, one signed
		{pdf: "rent", title: "Ugovor o zakupu garaže — Ferhadija 7", message: "Treba i tvoj potpis kao suvlasnika, hvala!",
			people: []demoPerson{demoSanja, me}, parties: []int{0, 1}, daysAgo: 1, from: sanja.ID,
			steps: []demoStep{{0, 0.1, "sign", ""}}},
		{pdf: "consent", title: "Saglasnost — ekskurzija Lana", message: "Potpiši i ti, škola traži oba roditelja.",
			people: []demoPerson{me}, parties: []int{0}, daysAgo: 16, from: sanja.ID,
			steps: []demoStep{{0, 3, "open", ""}, {0, 3.1, "sign", ""}}},
	}
	for i, sd := range seeds {
		if err := s.demoDocument(ctx, owner, rng, pdfs[sd.pdf], sd); err != nil {
			return fmt.Errorf("demo document %d (%s): %w", i, sd.title, err)
		}
	}
	hookWG.Wait()
	return nil
}

// demoTemplate makes a template from a demo PDF; people with no email are
// filled in when it is used.
func (s *Server) demoTemplate(ctx context.Context, owner int64, p demoPDF, title, message string, people []demoPerson, roleNames []string, direct bool) (*store.Document, error) {
	d, err := s.createFromPDF(ctx, owner, "template", title, p.File, p.PDF, false, "", "", "")
	if err != nil {
		return nil, err
	}
	d.Message, d.Text = message, p.Text
	var rs []store.Recipient
	for i, pp := range people {
		rs = append(rs, store.Recipient{Name: pp.name, Email: pp.email, Role: "signer", RoleName: roleNames[i], Position: i + 1})
	}
	rs, err = s.store.ReplaceRecipients(ctx, owner, d.ID, rs)
	if err != nil {
		return nil, err
	}
	var fs []store.Field
	for _, a := range p.Anchors {
		if a.Party < len(rs) {
			fs = append(fs, demoField(a, rs[a.Party].ID))
		}
	}
	if _, err := s.store.ReplaceFields(ctx, owner, d.ID, fs); err != nil {
		return nil, err
	}
	if direct {
		d.DirectNonce = newNonce()
		d.DirectHash = tokenHash(s.templateToken(d))
		d.Uses = 3
	}
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		return nil, err
	}
	return d, s.store.DemoShift(ctx, owner, d.ID, -70*24*time.Hour)
}

func demoField(a demoAnchor, rid int64) store.Field {
	required := a.Kind != "checkbox" && a.Kind != "text"
	label := ""
	if a.Kind == "text" {
		label = "Napomena / alergije"
	}
	return store.Field{RecipientID: rid, Kind: a.Kind, Page: a.Page, X: a.X, Y: a.Y, W: a.W, H: a.H, Required: required, Label: label}
}

// demoDocument makes one document through the real flow and moves it back in time.
func (s *Server) demoDocument(ctx context.Context, owner int64, rng *rand.Rand, p demoPDF, sd demoSeed) error {
	uid := owner
	if sd.from != 0 {
		uid = sd.from
	}
	d, err := s.createDraftFromPDF(ctx, uid, sd.title, p.File, p.PDF, sd.selfSign, "", "", "")
	if err != nil {
		return err
	}
	d.Message, d.Text = sd.message, p.Text
	if sd.order != "" {
		d.OrderMode = sd.order
	}
	if d.RemindEvery == 0 {
		d.RemindEvery = 3
	}
	if err := s.store.UpdateDocument(ctx, d); err != nil {
		return err
	}
	var rs []store.Recipient
	for i, pp := range sd.people {
		role := "signer"
		if i < len(sd.roles) {
			role = sd.roles[i]
		}
		rs = append(rs, store.Recipient{Name: pp.name, Email: pp.email, Role: role, Position: i + 1})
	}
	if rs, err = s.store.ReplaceRecipients(ctx, uid, d.ID, rs); err != nil {
		return err
	}
	byParty := map[int]int64{}
	for i, r := range rs {
		if i < len(sd.parties) && sd.parties[i] >= 0 && r.Role == "signer" {
			byParty[sd.parties[i]] = r.ID
		}
	}
	var fs []store.Field
	for _, a := range p.Anchors {
		if rid, ok := byParty[a.Party]; ok {
			fs = append(fs, demoField(a, rid))
		}
	}
	if len(rs) > 0 {
		if _, err := s.store.ReplaceFields(ctx, uid, d.ID, fs); err != nil {
			return err
		}
	}
	age := time.Duration(sd.daysAgo * float64(24*time.Hour))
	sent := time.Now().Add(-age)
	if sd.draft || len(rs) == 0 {
		return s.store.DemoShift(ctx, uid, d.ID, -age)
	}
	if _, _, err := s.sendDocument(ctx, uid, d.ID, ""); err != nil {
		return err
	}
	hookWG.Wait()
	if err := s.store.DemoShift(ctx, uid, d.ID, -age); err != nil {
		return err
	}
	expDays := sd.expireDays
	if expDays == 0 {
		expDays = 30
	}
	if err := s.store.DemoSetExpiry(ctx, uid, d.ID, sent.Add(time.Duration(expDays*float64(24*time.Hour)))); err != nil {
		return err
	}
	last := sent
	browsers := []string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.6 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 15_6) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.6 Safari/605.1.15",
		"Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36",
	}
	for _, st := range sd.steps {
		if st.who >= len(rs) {
			continue
		}
		at := sent.Add(time.Duration(st.after * float64(time.Hour)))
		if at.After(time.Now()) {
			at = time.Now().Add(-time.Minute)
		}
		cur, err := s.store.GetRecipient(ctx, uid, rs[st.who].ID)
		if err != nil {
			return err
		}
		doc, err := s.store.GetDocument(ctx, uid, d.ID)
		if err != nil {
			return err
		}
		stepStart := time.Now()
		method := "link"
		if s.accountFor(ctx, cur.Email) != nil {
			method = "account"
		}
		meta := signMeta{IP: fmt.Sprintf("%d.%d.%d.%d", 31+rng.Intn(60), rng.Intn(255), rng.Intn(255), 1+rng.Intn(250)),
			UserAgent: browsers[rng.Intn(len(browsers))], AuthMethod: method, At: at}
		switch st.action {
		case "open":
			s.markOpened(ctx, doc, cur, meta)
		case "sign":
			if cur.Status == "sent" {
				s.markOpened(ctx, doc, cur, signMeta{IP: meta.IP, UserAgent: meta.UserAgent, AuthMethod: method, At: at.Add(-3 * time.Minute)})
			}
			values := map[int64]string{}
			all, _ := s.store.ListFields(ctx, uid, d.ID)
			for _, f := range all {
				if f.RecipientID != cur.ID {
					continue
				}
				switch f.Kind {
				case "signature":
					values[f.ID] = demoScribble(rng, cur.Name, false)
				case "initials":
					values[f.ID] = demoScribble(rng, cur.Name, true)
				case "checkbox":
					if rng.Intn(5) > 0 {
						values[f.ID] = "1"
					}
				case "text":
					if rng.Intn(3) == 0 {
						values[f.ID] = "Alergija na orašaste plodove."
					}
				}
			}
			if err := s.signAs(ctx, doc, cur, values, meta); err != nil {
				return err
			}
		case "decline":
			if err := s.declineAs(ctx, doc, cur, st.reason, meta); err != nil {
				return err
			}
		}
		hookWG.Wait()
		if err := s.store.DemoRetime(ctx, uid, d.ID, stepStart, at); err != nil {
			return err
		}
		if at.After(last) {
			last = at
		}
	}
	for i := range rs {
		if sd.reminded > 0 && rs[i].Role != "cc" {
			if cur, err := s.store.GetRecipient(ctx, uid, rs[i].ID); err == nil && (cur.Status == "sent" || cur.Status == "opened") {
				at := sent.Add(time.Duration(sd.reminded) * 3 * 24 * time.Hour)
				if at.After(time.Now()) {
					at = time.Now().Add(-2 * time.Hour)
				}
				_ = s.store.DemoReminded(ctx, uid, cur.ID, sd.reminded, at)
				doc, _ := s.store.GetDocument(ctx, uid, d.ID)
				if doc != nil {
					_ = s.store.AddAudit(ctx, &store.AuditEvent{UserID: uid, DocumentID: d.ID, RecipientID: &cur.ID, Action: "reminded", Actor: "Pocket Sign",
						Detail: fmt.Sprintf("reminder %d to %s", sd.reminded, cur.Email), At: at.UTC().Format(time.RFC3339Nano)})
				}
			}
		}
	}
	doc, err := s.store.GetDocument(ctx, uid, d.ID)
	if err != nil {
		return err
	}
	endStart := time.Now()
	switch {
	case sd.void != "" && doc.Status == "pending":
		if err := s.voidDocument(ctx, doc, sd.void); err != nil {
			return err
		}
		hookWG.Wait()
		last = last.Add(20 * time.Hour)
	case sd.expire && doc.Status == "pending":
		end := sent.Add(time.Duration(expDays * float64(24*time.Hour)))
		if err := s.store.DemoSetExpiry(ctx, uid, d.ID, end); err != nil {
			return err
		}
		doc.ExpiresAt = end.UTC().Format(time.RFC3339)
		if err := s.expireDocument(ctx, doc); err != nil {
			return err
		}
		hookWG.Wait()
		last = end
	case doc.Status == "completed":
		// sealed while the history still said "now": seal again with the
		// history moved back, so the certificate tells the made-up story
		if err := s.store.DemoDropSealed(ctx, uid, d.ID); err != nil {
			return err
		}
		if err := s.sealDocument(ctx, doc); err != nil {
			return err
		}
		last = last.Add(time.Minute)
	}
	if last.After(time.Now()) {
		last = time.Now()
	}
	return s.store.DemoRetime(ctx, uid, d.ID, endStart, last)
}
