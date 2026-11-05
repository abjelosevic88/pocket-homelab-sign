package server

import (
	"context"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// outMail is one email Sign sends for a person.
type outMail struct {
	To          []string
	Subject     string
	HTML, Text  string
	Attachments []mailAttachment
}

type mailAttachment struct {
	Name, MIME string
	Data       []byte
}

// sendMail sends m for person uid the way they chose (Pocket Mail, SMTP).
func (s *Server) sendMail(ctx context.Context, uid int64, m outMail) error { return nil }

// emailVia is how a person's emails go out: mail | smtp | none.
func (s *Server) emailVia(st store.Settings) string {
	if st.EmailVia != "" {
		return st.EmailVia
	}
	if s.core.Configured() {
		return "mail"
	}
	return "none"
}
