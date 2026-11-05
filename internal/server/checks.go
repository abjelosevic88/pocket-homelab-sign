package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/ai"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/mailer"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/notify"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/pocket"
)

// handleIntegrationTest checks a connection with the caller's own saved
// settings (or the URL/key typed into the form).
func (s *Server) handleIntegrationTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Which  string `json:"which"`
		URL    string `json:"url"`
		Key    string `json:"key"`
		Format string `json:"format"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	uid := actorID(r.Context())
	st, _ := s.store.GetSettings(r.Context(), uid)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	keyOr := func(saved string) string {
		if strings.Contains(in.Key, "••") || in.Key == "" {
			return saved
		}
		return in.Key
	}
	urlOr := func(saved string) string {
		if strings.TrimSpace(in.URL) == "" {
			return saved
		}
		return strings.TrimRight(strings.TrimSpace(in.URL), "/")
	}
	var msg string
	var err error
	if a, ok := appBySlug(in.Which); ok {
		mode, savedURL, savedTok, _ := connSettings(st, a)
		typed := in.Key != "" && !strings.Contains(in.Key, "••")
		var conn *siblingConn
		if tok := keyOr(savedTok); tok != "" && (typed || s.connMode(mode, savedTok) == modeDirect) {
			base := urlOr(savedURL)
			if base == "" {
				base = s.resolveSibling(ctx, a.slug)
			}
			conn = &siblingConn{client: pocket.New(base, tok, 15*time.Second), via: modeDirect}
		} else {
			conn, err = s.clients(ctx, uid).conn(ctx, a, a.scopes...)
		}
		if err == nil {
			how := "direct connection"
			if conn.via == modeCore {
				how = "through Pocket Core"
			}
			var v string
			if v, err = conn.client.Health(ctx); err == nil {
				msg = fmt.Sprintf("%s %s, %s", a.name, v, how)
				switch a.slug {
				case "documents":
					var ds []pocket.Document
					if ds, err = conn.client.SearchDocuments(ctx, "", 1); err == nil && len(ds) > 0 {
						msg += ", your archive can be read"
					}
				case "contacts":
					_, err = conn.client.SearchContacts(ctx, "a", 1)
				case "files":
					var es []pocket.FileEntry
					if es, err = conn.client.ListFiles(ctx, "", "/"); err == nil {
						msg += fmt.Sprintf(", %d things in your files", len(es))
					}
				case "invoicing":
					var invs []pocket.Invoice
					if invs, err = conn.client.Invoices(ctx, "", 50); err == nil {
						msg += fmt.Sprintf(", %d recent invoices", len(invs))
					}
				case "mail":
					msg += " — use Send a test email under Email to try a real one"
				}
			}
		}
	} else if in.Which == "smtp" {
		cfg := s.smtpConfig(ctx, uid, st)
		if in.URL != "" {
			cfg.Host = strings.TrimSpace(in.URL)
		}
		if in.Key != "" && !strings.Contains(in.Key, "••") {
			cfg.Password = in.Key
		}
		if err = mailer.Check(cfg); err == nil {
			msg = "The mail server answers and the sign-in works"
		}
	} else if in.Which == "openai" {
		c := ai.New(urlOr(st.OpenAIBaseURL), keyOr(st.OpenAIKey), st.OpenAIModel, 20*time.Second)
		var ids []string
		if ids, err = c.Models(ctx); err == nil {
			msg = fmt.Sprintf("The key works (%d models)", len(ids))
		}
	} else if in.Which == "notify" {
		f := in.Format
		if f == "" {
			f = st.NotifyFormat
		}
		n := notify.New(urlOr(st.NotifyURL), f)
		err = n.Send(ctx, notify.Message{Title: "Pocket Sign", Body: "Notifications work. You will hear here when someone signs, declines, or when everyone has signed.", Priority: "info", Tags: []string{"pen"}})
		msg = "Test message sent via " + n.Format
	} else {
		writeErr(w, http.StatusBadRequest, "unknown integration")
		return
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

// handleCheckNow runs the daily reminders for the caller now and says what it sent.
