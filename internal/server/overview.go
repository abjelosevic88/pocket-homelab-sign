package server

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- the home screen, Pocket AI's summary, a day, the numbers ----

// activityActions are the history lines worth showing across documents.
var activityActions = []string{"sent", "opened", "signed", "approved", "viewed", "declined", "completed", "voided", "expired", "reminded", "email_failed"}

func (s *Server) inboxFor(ctx context.Context, u *store.User, waiting bool, limit int) []inboxItem {
	if u == nil {
		return []inboxItem{}
	}
	rows, err := s.store.Inbox(ctx, u.Email, waiting, limit)
	if err != nil {
		s.log.Warn("inbox", "err", err)
		return []inboxItem{}
	}
	return s.viewer(ctx).inbox(rows)
}

type overviewOut struct {
	Counts   map[string]int     `json:"counts"`
	ToSign   []inboxItem        `json:"to_sign"`
	Waiting  []documentRow      `json:"waiting"`
	Drafts   []documentRow      `json:"drafts"`
	Recent   []documentRow      `json:"recent"`
	Activity []store.AuditEvent `json:"activity,omitempty"`
}

func (s *Server) overview(ctx context.Context, cap int, withActivity bool) (*overviewOut, error) {
	uid := actorID(ctx)
	counts, err := s.store.CountByStatus(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := &overviewOut{Counts: map[string]int{}}
	for _, k := range []string{"draft", "pending", "completed", "declined", "expired", "voided", "templates"} {
		out.Counts[k] = counts[k]
	}
	out.ToSign = s.inboxFor(ctx, userFrom(ctx), true, 100)
	out.Counts["to_sign"] = len(out.ToSign)
	if len(out.ToSign) > cap {
		out.ToSign = out.ToSign[:cap]
	}
	v := s.viewer(ctx)
	list := func(statuses []string, order string, from string) ([]documentRow, error) {
		ds, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Statuses: statuses, Order: order, From: from, Limit: cap})
		if err != nil {
			return nil, err
		}
		return v.rows(uid, ds), nil
	}
	if out.Waiting, err = list([]string{"pending"}, "oldest_sent", ""); err != nil {
		return nil, err
	}
	if out.Drafts, err = list([]string{"draft"}, "", ""); err != nil {
		return nil, err
	}
	month := time.Now().AddDate(0, 0, -30).UTC().Format(time.RFC3339)
	if out.Recent, err = list([]string{"completed", "declined", "expired", "voided"}, "completed", month); err != nil {
		return nil, err
	}
	if withActivity {
		if out.Activity, err = s.store.RecentAudit(ctx, uid, "", "", activityActions, 15); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	o, err := s.overview(r.Context(), 20, true)
	if err != nil {
		s.fail(w, err, "overview")
		return
	}
	if o.Activity == nil {
		o.Activity = []store.AuditEvent{}
	}
	writeJSON(w, http.StatusOK, o)
}

// handleSummary is the overview in one small call (Pocket AI, Day).
func (s *Server) handleSummary(w http.ResponseWriter, r *http.Request) {
	o, err := s.overview(r.Context(), 10, false)
	if err != nil {
		s.fail(w, err, "summary")
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) handleInbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"waiting": s.inboxFor(ctx, u, true, 100), "done": s.inboxFor(ctx, u, false, 50)})
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit := queryInt(r, "limit")
	if limit <= 0 {
		limit = 50
	}
	es, err := s.store.RecentAudit(ctx, actorID(ctx), "", "", nil, limit)
	if err != nil {
		s.fail(w, err, "activity")
		return
	}
	writeJSON(w, http.StatusOK, es)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := queryInt(r, "limit")
	if limit <= 0 {
		limit = 20
	}
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"documents": []documentRow{}, "templates": []documentRow{}})
		return
	}
	docs, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Q: q, Limit: limit})
	if err != nil {
		s.fail(w, err, "search")
		return
	}
	tmpls, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Kind: "template", Q: q, Limit: limit})
	if err != nil {
		s.fail(w, err, "search")
		return
	}
	v := s.viewer(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"documents": v.rows(uid, docs), "templates": v.rows(uid, tmpls)})
}

// allDocs is every document of a person (for the day and the numbers).
func (s *Server) allDocs(ctx context.Context, uid int64) ([]store.Document, error) {
	ds, _, err := s.store.ListDocuments(ctx, uid, store.DocFilter{Limit: 500})
	return ds, err
}

func inRange(ts string, from, to time.Time) bool {
	if ts == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return false
	}
	return !t.Before(from) && t.Before(to)
}

func (s *Server) handleDay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	day, err := time.ParseInLocation("2006-01-02", chi.URLParam(r, "date"), time.Local)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "the date is YYYY-MM-DD")
		return
	}
	from, to := day, day.AddDate(0, 0, 1)
	ds, err := s.allDocs(ctx, uid)
	if err != nil {
		s.fail(w, err, "day")
		return
	}
	var sent, completed []store.Document
	for _, d := range ds {
		if inRange(d.SentAt, from, to) {
			sent = append(sent, d)
		}
		if d.Status == "completed" && inRange(d.CompletedAt, from, to) {
			completed = append(completed, d)
		}
	}
	type signedLine struct {
		DocumentID int64  `json:"document_id"`
		Title      string `json:"title"`
		Name       string `json:"name"`
		Action     string `json:"action"`
		At         string `json:"at"`
	}
	signed := []signedLine{}
	es, err := s.store.RecentAudit(ctx, uid, from.UTC().Format(time.RFC3339Nano), to.UTC().Format(time.RFC3339Nano), []string{"signed", "approved", "viewed", "declined"}, 200)
	if err != nil {
		s.fail(w, err, "day")
		return
	}
	for _, e := range es {
		name := e.Actor
		if i := strings.Index(name, " <"); i > 0 {
			name = name[:i]
		}
		signed = append(signed, signedLine{DocumentID: e.DocumentID, Title: e.DocumentTitle, Name: name, Action: e.Action, At: e.At})
	}
	byMe := []inboxItem{}
	for _, it := range s.inboxFor(ctx, userFrom(ctx), false, 200) {
		if inRange(it.DoneAt, from, to) {
			byMe = append(byMe, it)
		}
	}
	v := s.viewer(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"date": day.Format("2006-01-02"), "sent": v.rows(uid, sent), "completed": v.rows(uid, completed),
		"signed": signed, "signed_by_me": byMe})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	months := queryInt(r, "months")
	if months <= 0 || months > 60 {
		months = 12
	}
	ds, err := s.allDocs(ctx, uid)
	if err != nil {
		s.fail(w, err, "stats")
		return
	}
	type month struct {
		Month     string `json:"month"`
		Sent      int    `json:"sent"`
		Completed int    `json:"completed"`
		Declined  int    `json:"declined"`
	}
	now := time.Now()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local).AddDate(0, -(months - 1), 0)
	out := make([]month, months)
	idx := map[string]int{}
	for i := range out {
		m := first.AddDate(0, i, 0).Format("2006-01")
		out[i].Month = m
		idx[m] = i
	}
	monthOf := func(ts string) (int, bool) {
		t, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return 0, false
		}
		i, ok := idx[t.Local().Format("2006-01")]
		return i, ok
	}
	var hours []float64
	ended, completed := 0, 0
	for _, d := range ds {
		if d.SelfSign {
			continue
		}
		if i, ok := monthOf(d.SentAt); ok {
			out[i].Sent++
		}
		switch d.Status {
		case "completed":
			completed++
			ended++
			if i, ok := monthOf(d.CompletedAt); ok {
				out[i].Completed++
			}
			a, e1 := time.Parse(time.RFC3339Nano, d.SentAt)
			b, e2 := time.Parse(time.RFC3339Nano, d.CompletedAt)
			if e1 == nil && e2 == nil && b.After(a) {
				hours = append(hours, b.Sub(a).Hours())
			}
		case "declined":
			ended++
			if i, ok := monthOf(d.CompletedAt); ok {
				out[i].Declined++
			}
		case "expired", "voided":
			ended++
		}
	}
	avg := 0.0
	if len(hours) > 0 {
		sort.Float64s(hours)
		sum := 0.0
		for _, h := range hours {
			sum += h
		}
		avg = float64(int(sum/float64(len(hours))*10+0.5)) / 10
	}
	rate := 0.0
	if ended > 0 {
		rate = float64(int(float64(completed)/float64(ended)*1000+0.5)) / 1000
	}
	writeJSON(w, http.StatusOK, map[string]any{"months": out, "avg_hours_to_complete": avg, "completion_rate": rate})
}

// ---- saved signatures ----

func (s *Server) handleListSignatures(w http.ResponseWriter, r *http.Request) {
	gs, err := s.store.ListSignatures(r.Context(), actorID(r.Context()))
	if err != nil {
		s.fail(w, err, "signatures")
		return
	}
	writeJSON(w, http.StatusOK, gs)
}

func (s *Server) handleCreateSignature(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Kind      string `json:"kind"`
		Method    string `json:"method"`
		Data      string `json:"data"`
		TypedText string `json:"typed_text"`
		Font      string `json:"font"`
		IsDefault bool   `json:"is_default"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Kind != "signature" && in.Kind != "initials" {
		writeErr(w, http.StatusBadRequest, "kind is signature or initials")
		return
	}
	if in.Method != "draw" && in.Method != "type" && in.Method != "upload" {
		in.Method = "draw"
	}
	data, err := s.cleanSignature(strings.TrimSpace(in.Data))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "the signature could not be read: "+err.Error())
		return
	}
	g := &store.SavedSignature{UserID: actorID(ctx), Kind: in.Kind, Method: in.Method, Data: data, TypedText: clip(in.TypedText, 120), Font: clip(in.Font, 60), IsDefault: in.IsDefault}
	if err := s.store.CreateSignature(ctx, g); err != nil {
		s.fail(w, err, "save signature")
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) handleDeleteSignature(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteSignature(r.Context(), actorID(r.Context()), idParam(r, "id")); err != nil {
		s.fail(w, err, "delete signature")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDefaultSignature(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	if err := s.store.SetDefaultSignature(ctx, uid, idParam(r, "id")); err != nil {
		s.fail(w, err, "default signature")
		return
	}
	g, err := s.store.GetSignature(ctx, uid, idParam(r, "id"))
	if err != nil {
		s.fail(w, err, "signature")
		return
	}
	writeJSON(w, http.StatusOK, g)
}
