package server

import (
	"context"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// everyMinute: expiries and reminders that are due.
func (s *Server) everyMinute(ctx context.Context) {
	s.expireDue(ctx, time.Now())
	s.remindDue(ctx, time.Now())
}

// everyHour: PDFs nothing points at any more.
func (s *Server) everyHour(ctx context.Context) {
	s.gcFiles(ctx)
}

func parseStamp(v string) (time.Time, bool) {
	if v == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	return t, err == nil
}

// expireDue ends the pending documents whose deadline passed.
func (s *Server) expireDue(ctx context.Context, now time.Time) int {
	due, err := s.store.ExpiryCandidates(ctx)
	if err != nil {
		s.log.Warn("expiry: reading documents failed", "err", err)
		return 0
	}
	n := 0
	for _, x := range due {
		at, ok := parseStamp(x.ExpiresAt)
		if !ok || at.After(now) {
			continue
		}
		d, err := s.store.GetDocument(ctx, x.UserID, x.DocumentID)
		if err != nil || d.Status != "pending" {
			continue
		}
		if err := s.expireDocument(ctx, d); err != nil {
			s.log.Warn("expiry failed", "document", d.ID, "err", err)
			continue
		}
		n++
	}
	return n
}

// remindDue emails a reminder to everyone whose last email is older than
// their document's "remind every N days".
func (s *Server) remindDue(ctx context.Context, now time.Time) int {
	due, err := s.store.ReminderCandidates(ctx)
	if err != nil {
		s.log.Warn("reminders: reading people failed", "err", err)
		return 0
	}
	byDoc := map[int64][]store.Due{}
	var order []int64
	for _, x := range due {
		last, ok := parseStamp(x.Last)
		if !ok || now.Sub(last) < time.Duration(x.RemindEvery)*24*time.Hour {
			continue
		}
		if _, seen := byDoc[x.DocumentID]; !seen {
			order = append(order, x.DocumentID)
		}
		byDoc[x.DocumentID] = append(byDoc[x.DocumentID], x)
	}
	n := 0
	for _, id := range order {
		xs := byDoc[id]
		d, err := s.store.GetDocument(ctx, xs[0].UserID, id)
		if err != nil || d.Status != "pending" {
			continue
		}
		if s.emailVia(s.settingsOf(ctx, d.UserID)) == "none" {
			continue
		}
		var rs []store.Recipient
		for _, x := range xs {
			if r, err := s.store.GetRecipient(ctx, d.UserID, x.RecipientID); err == nil {
				rs = append(rs, *r)
			}
		}
		if len(rs) == 0 {
			continue
		}
		// remind() counts every reminder, sent or not, so a broken mail
		// setup waits a full round instead of retrying every minute.
		for _, e := range s.remind(ctx, d, rs) {
			if e.Sent {
				n++
			}
		}
	}
	return n
}
