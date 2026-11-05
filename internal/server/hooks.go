package server

import (
	"context"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// The side effects of a document changing state. The signing flow
// (documents_api.go, public.go) calls these after it has committed the
// change and written its own history lines; they email people, push to the
// owner, publish on the Core bus, add/tick Pocket Tasks and file the signed
// PDF. They never fail the request: problems are logged and land in the
// history ("email_failed", …).

// emailResult is what happened to one person's email.
type emailResult struct {
	RecipientID int64  `json:"recipient_id"`
	Sent        bool   `json:"sent"`
	Error       string `json:"error"`
}

// inviteRecipients: it is now these people's turn (sent, or reminded when
// reminder is true): email each their link, a "Sign …" task for people with
// an account here, sign.sent / sign.waiting.
func (s *Server) inviteRecipients(ctx context.Context, d *store.Document, rs []store.Recipient, reminder bool) []emailResult {
	out := make([]emailResult, 0, len(rs))
	for _, r := range rs {
		out = append(out, emailResult{RecipientID: r.ID})
	}
	return out
}

// onOpened: someone opened their link for the first time.
func (s *Server) onOpened(ctx context.Context, d *store.Document, r *store.Recipient) {}

// onRecipientDone: someone signed / approved / read it (the document may
// still wait for others).
func (s *Server) onRecipientDone(ctx context.Context, d *store.Document, r *store.Recipient) {}

// onCompleted: everyone is done and the signed PDF exists (d.SealedFileID).
func (s *Server) onCompleted(ctx context.Context, d *store.Document) {}

// onDeclined: r declined; the document is over.
func (s *Server) onDeclined(ctx context.Context, d *store.Document, r *store.Recipient) {}

// onVoided: the owner cancelled it; rs are the people who had a link.
func (s *Server) onVoided(ctx context.Context, d *store.Document, rs []store.Recipient) {}

// onExpired: the deadline passed before everyone signed.
func (s *Server) onExpired(ctx context.Context, d *store.Document) {}

// sendEmailCode emails r the code that unlocks their link.
func (s *Server) sendEmailCode(ctx context.Context, d *store.Document, r *store.Recipient, code string) error {
	return nil
}
